// nexus-controller supervises private, loopback-only experiment clusters.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nexusdb/nexusdb/internal/lab"
)

type controller struct {
	binary, base, host string
	mu                 sync.RWMutex
	cluster            *lab.Cluster
	history            []entry
	latest             any
	busy               chan struct{}
}
type entry struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Node  string    `json:"node,omitempty"`
	Error string    `json:"error,omitempty"`
}
type command struct {
	lab.Action
	Confirm       bool         `json:"confirm"`
	Size          int          `json:"size,omitempty"`
	SnapshotEvery *int         `json:"snapshot_every,omitempty"`
	Name          string       `json:"name,omitempty"`
	Workload      lab.Workload `json:"workload,omitempty"`
}

func reply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(value)
}
func reject(w http.ResponseWriter, code int, message string) {
	reply(w, code, map[string]string{"error": message})
}
func allowed(origin string) bool {
	for _, port := range []string{"5173", "5174", "5175"} {
		if origin == "http://127.0.0.1:"+port || origin == "http://localhost:"+port {
			return true
		}
	}
	return false
}
func (s *controller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != s.host {
		reject(w, 403, "unrecognized controller host")
		return
	}
	origin := r.Header.Get("Origin")
	if origin != "" {
		if !allowed(origin) {
			reject(w, 403, "unrecognized Studio origin")
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	if r.Method == "OPTIONS" {
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Nexus-Lab")
		w.WriteHeader(204)
		return
	}
	s.mu.RLock()
	cluster := s.cluster
	s.mu.RUnlock()
	switch r.URL.Path {
	case "/state":
		if r.Method != "GET" {
			reject(w, 405, "GET required")
			return
		}
		s.mu.RLock()
		events := append([]entry{}, s.history...)
		latest := s.latest
		s.mu.RUnlock()
		var state *lab.State
		if cluster != nil {
			view := cluster.State(r.Context())
			state = &view
		}
		reply(w, 200, map[string]any{"cluster": state, "history": events, "latest": latest, "busy": len(s.busy) > 0})
		return
	case "/action":
	default:
		reject(w, 404, "unknown route")
		return
	}
	if r.Method != "POST" {
		reject(w, 405, "POST required")
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" || r.Header.Get("X-Nexus-Lab") != "1" {
		reject(w, 415, "JSON and the lab request header are required")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	var cmd command
	if dec.Decode(&cmd) != nil || dec.Decode(&struct{}{}) != io.EOF {
		reject(w, 400, "invalid action document")
		return
	}
	if !cmd.Confirm {
		reject(w, 400, "confirm this lab action")
		return
	}
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		reject(w, 409, "another lab action is running")
		return
	}
	s.mu.RLock()
	cluster = s.cluster
	s.mu.RUnlock()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	result, err := s.apply(ctx, cluster, cmd)
	event := entry{At: time.Now().UTC(), Kind: cmd.Kind, Node: cmd.Node}
	if err != nil {
		event.Error = err.Error()
	}
	s.mu.Lock()
	s.history = append(s.history, event)
	if len(s.history) > 80 {
		s.history = s.history[len(s.history)-80:]
	}
	s.mu.Unlock()
	if err != nil {
		reject(w, 400, err.Error())
		return
	}
	reply(w, 200, result)
}
func (s *controller) apply(ctx context.Context, c *lab.Cluster, cmd command) (any, error) {
	if cmd.Kind == "start" {
		if c != nil {
			return nil, errors.New("close the current trial before starting another")
		}
		threshold := 128
		if cmd.SnapshotEvery != nil {
			threshold = *cmd.SnapshotEvery
		}
		next, err := lab.New(s.binary, s.base, cmd.Size, threshold)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.cluster = next
		s.latest = nil
		s.mu.Unlock()
		return map[string]bool{"started": true}, nil
	}
	if c == nil {
		return nil, errors.New("start an isolated cluster first")
	}
	var result any
	var err error
	switch cmd.Kind {
	case "close":
		c.Close()
		s.mu.Lock()
		s.cluster = nil
		s.mu.Unlock()
	case "scenario":
		result, err = c.Scenario(ctx, cmd.Name)
	case "benchmark":
		result, err = c.Benchmark(ctx, cmd.Workload)
	default:
		err = c.Apply(cmd.Action)
	}
	if err != nil {
		return nil, err
	}
	if result != nil {
		encoded, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return nil, err
		}
		out, err := os.CreateTemp(s.base, cmd.Kind+"-*.json")
		if err != nil {
			return nil, err
		}
		_, writeErr := out.Write(encoded)
		closeErr := out.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.latest = result
		s.mu.Unlock()
	}
	if result == nil {
		result = map[string]bool{"applied": true}
	}
	return result, nil
}
func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	name := "nexusdb"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := flag.String("node", filepath.Join(filepath.Dir(exe), name), "NexusDB executable for supervised nodes")
	dir := flag.String("trials", "./data/lab", "private trial data and saved reports")
	listen := flag.String("listen", "127.0.0.1:5180", "IPv4 loopback address")
	flag.Parse()
	host, _, err := net.SplitHostPort(*listen)
	if err != nil || host != "127.0.0.1" {
		log.Fatal("controller requires 127.0.0.1")
	}
	if err := os.MkdirAll(*dir, 0700); err != nil {
		log.Fatal(err)
	}
	absolute, err := filepath.Abs(*binary)
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", *listen)
	if err != nil {
		log.Fatal(err)
	}
	c := &controller{binary: absolute, base: *dir, host: ln.Addr().String(), busy: make(chan struct{}, 1)}
	server := &http.Server{Handler: c, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 4 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server.BaseContext = func(net.Listener) context.Context { return ctx }
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		server.Shutdown(shutdown)
	}()
	fmt.Println("Local NexusDB laboratory at http://" + ln.Addr().String())
	if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Print(strings.TrimSpace(err.Error()))
	}
	c.busy <- struct{}{}
	if c.cluster != nil {
		c.cluster.Close()
	}
}
