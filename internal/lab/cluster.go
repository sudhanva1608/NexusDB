package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type member struct {
	id, http, rpc, dir string
	peers              []string
	process            *exec.Cmd
	done               chan struct{}
	parent             io.WriteCloser
	isolated           bool
	slow               time.Duration
}

func (m *member) running() bool {
	if m.done == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

type pair struct{ from, to string }
type Cluster struct {
	mu            sync.Mutex
	binary, dir   string
	members       map[string]*member
	links         map[pair]*link
	split         map[string]bool
	client        *http.Client
	snapshotEvery int
	closed        bool
}

func New(binary, base string, size, snapshotEvery int) (*Cluster, error) {
	if size != 1 && size != 3 && size != 5 {
		return nil, errors.New("cluster size must be 1, 3 or 5")
	}
	if snapshotEvery < 0 || snapshotEvery > 65536 {
		return nil, errors.New("snapshot interval outside 0–65536")
	}
	if info, err := os.Stat(binary); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("NexusDB executable unavailable")
	}
	dir, err := os.MkdirTemp(base, "trial-")
	if err != nil {
		return nil, err
	}
	c := &Cluster{binary: binary, dir: dir, members: make(map[string]*member), links: make(map[pair]*link), client: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, snapshotEvery: snapshotEvery}
	// Hold distinct endpoints until all peer listeners have bound their ports.
	reservations := map[string][]net.Listener{}
	defer func() {
		for _, rs := range reservations {
			for _, r := range rs {
				r.Close()
			}
		}
	}()
	for i := 1; i <= size; i++ {
		id := fmt.Sprintf("n%d", i)
		for j := 0; j < 2; j++ {
			ln, e := net.Listen("tcp4", "127.0.0.1:0")
			if e != nil {
				c.Close()
				return nil, e
			}
			reservations[id] = append(reservations[id], ln)
		}
		c.members[id] = &member{id: id, http: reservations[id][0].Addr().String(), rpc: reservations[id][1].Addr().String(), dir: filepath.Join(dir, id)}
	}
	for id, m := range c.members {
		for other, target := range c.members {
			if id == other {
				continue
			}
			l, e := newLink(target.rpc)
			if e != nil {
				c.Close()
				return nil, e
			}
			c.links[pair{id, other}] = l
			m.peers = append(m.peers, other+"="+l.Addr().String())
		}
		sort.Strings(m.peers)
	}
	for id, m := range c.members {
		for _, r := range reservations[id] {
			r.Close()
		}
		delete(reservations, id)
		if err := c.start(m); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *Cluster) start(m *member) error {
	if m.running() {
		return errors.New("node is already running")
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(m.dir, "process.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(c.binary, "-id", m.id, "-listen", m.http, "-raft-listen", m.rpc, "-peers", strings.Join(m.peers, ","), "-data-dir", m.dir, "-parent-watch", "-snapshot-every", fmt.Sprint(c.snapshotEvery))
	cmd.Stdout, cmd.Stderr = log, log
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		pipe.Close()
		return err
	}
	done := make(chan struct{})
	m.process, m.done, m.parent = cmd, done, pipe
	go func() { cmd.Wait(); pipe.Close(); close(done) }()
	return nil
}
func stop(m *member) error {
	if !m.running() {
		return errors.New("node is already stopped")
	}
	if err := m.process.Process.Kill(); err != nil {
		return err
	}
	<-m.done
	return nil
}
func (c *Cluster) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	for _, m := range c.members {
		if m.running() {
			m.parent.Close()
		}
	}
	for _, m := range c.members {
		if !m.running() {
			continue
		}
		select {
		case <-m.done:
		case <-time.After(3 * time.Second):
			stop(m)
		}
	}
	for _, l := range c.links {
		l.shutdown()
	}
	c.client.CloseIdleConnections()
}

type Status struct {
	ID       string `json:"id"`
	Running  bool   `json:"running"`
	Isolated bool   `json:"isolated"`
	Delay    int    `json:"delay_ms"`
	Group    int    `json:"group"`
	Role     string `json:"role,omitempty"`
	Term     uint64 `json:"term,omitempty"`
	Commit   uint64 `json:"commit_index"`
	Applied  uint64 `json:"applied_index"`
}
type State struct {
	Members []Status  `json:"members"`
	At      time.Time `json:"at"`
}

func (c *Cluster) State(ctx context.Context) State {
	c.mu.Lock()
	rows := make([]Status, 0, len(c.members))
	for _, m := range c.members {
		entry := Status{ID: m.id, Running: m.running(), Isolated: m.isolated, Delay: int(m.slow.Milliseconds())}
		if c.split[m.id] {
			entry.Group = 1
		}
		rows = append(rows, entry)
	}
	c.mu.Unlock()
	var wg sync.WaitGroup
	for i := range rows {
		if !rows[i].Running {
			continue
		}
		wg.Add(1)
		go func(s *Status) {
			defer wg.Done()
			var status struct {
				ID      string `json:"node_id"`
				Role    string `json:"raft_role"`
				Term    uint64 `json:"raft_term"`
				Commit  uint64 `json:"raft_commit_index"`
				Applied uint64 `json:"raft_last_applied"`
			}
			if c.request(ctx, s.ID, http.MethodGet, "/status", nil, &status) == nil && status.ID == s.ID {
				s.Role, s.Term, s.Commit, s.Applied = status.Role, status.Term, status.Commit, status.Applied
			}
		}(&rows[i])
	}
	wg.Wait()
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return State{Members: rows, At: time.Now().UTC()}
}

type responseError struct {
	statusCode int
	message    string
}

func (e *responseError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.statusCode, e.message)
}

func (c *Cluster) request(ctx context.Context, id, method, path string, body io.Reader, out any) error {
	m := c.members[id]
	if m == nil {
		return errors.New("unknown member")
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+m.http+path, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		return &responseError{statusCode: resp.StatusCode, message: e.Error}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}
func (s State) leader() string {
	var highest uint64
	for _, m := range s.Members {
		if m.Term > highest {
			highest = m.Term
		}
	}
	id := ""
	for _, m := range s.Members {
		if m.Term == highest && m.Role == "leader" {
			if id != "" {
				return ""
			}
			id = m.ID
		}
	}
	return id
}

type Action struct {
	Kind  string   `json:"kind"`
	Node  string   `json:"node,omitempty"`
	Delay int      `json:"delay_ms,omitempty"`
	Group []string `json:"group,omitempty"`
}

func (c *Cluster) Apply(a Action) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("cluster closed")
	}
	m := c.members[a.Node]
	switch a.Kind {
	case "restore-network":
		c.split = nil
		for _, m := range c.members {
			m.isolated = false
			m.slow = 0
		}
	case "partition":
		group := map[string]bool{}
		for _, id := range a.Group {
			if c.members[id] == nil || group[id] {
				return errors.New("invalid partition members")
			}
			group[id] = true
		}
		if len(group) == 0 || len(group) == len(c.members) {
			return errors.New("partition needs two nonempty groups")
		}
		c.split = group
	case "stop", "restart", "disconnect", "reconnect", "latency":
		if m == nil {
			return errors.New("select a configured lab member")
		}
		switch a.Kind {
		case "stop":
			return stop(m)
		case "restart":
			if m.running() {
				if err := stop(m); err != nil {
					return err
				}
			}
			return c.start(m)
		case "disconnect":
			m.isolated = true
		case "reconnect":
			m.isolated = false
		case "latency":
			if a.Delay < 0 || a.Delay > 2000 {
				return errors.New("delay must be 0–2000 ms")
			}
			m.slow = time.Duration(a.Delay) * time.Millisecond
		}
	default:
		return errors.New("unknown lab action")
	}
	for edge, l := range c.links {
		from, to := c.members[edge.from], c.members[edge.to]
		l.configure(from.isolated || to.isolated || c.split[from.id] != c.split[to.id], max(from.slow, to.slow))
	}
	return nil
}
