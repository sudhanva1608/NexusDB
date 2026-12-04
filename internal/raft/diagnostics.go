package raft

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrUnknownMember = errors.New("unknown Raft member")

type TraceEvent struct {
	Sequence uint64        `json:"sequence"`
	At       time.Time     `json:"at"`
	Type     string        `json:"type"`
	Term     uint64        `json:"term"`
	Role     Role          `json:"role"`
	Peer     string        `json:"peer,omitempty"`
	Index    uint64        `json:"index"`
	Count    int           `json:"count,omitempty"`
	Duration time.Duration `json:"duration_ns,omitempty"`
}

type traceRing struct {
	items []TraceEvent
	next  int
}

func (r *traceRing) add(event TraceEvent, limit int) {
	if len(r.items) < limit {
		r.items = append(r.items, event)
		return
	}
	r.items[r.next] = event
	r.next = (r.next + 1) % limit
}

func (r *traceRing) recent() []TraceEvent {
	result := make([]TraceEvent, 0, len(r.items))
	for i := len(r.items) - 1; i >= 0; i-- {
		result = append(result, r.items[(i+r.next)%len(r.items)])
	}
	return result
}

type traceHistory struct {
	sequence            uint64
	events, elections   traceRing
	heartbeat, campaign time.Time
}

func (n *Node) traceLocked(kind, peer string, index uint64, count int) {
	now := time.Now()
	if kind == "heartbeat" {
		if now.Sub(n.trace.heartbeat) < time.Second {
			return
		}
		n.trace.heartbeat = now
	}
	n.trace.sequence++
	event := TraceEvent{Sequence: n.trace.sequence, At: now.UTC(), Type: kind, Peer: peer, Index: index, Count: count, Term: n.state.CurrentTerm, Role: n.role}
	if kind == "election.started" {
		n.trace.campaign = now
	}
	if kind == "election.won" && !n.trace.campaign.IsZero() {
		event.Duration = now.Sub(n.trace.campaign)
	}
	if strings.HasPrefix(kind, "election.") || kind == "state.follower" {
		n.trace.elections.add(event, 32)
	}
	n.trace.events.add(event, 256)
}

type LogMetadata struct {
	Index      uint64 `json:"index"`
	Term       uint64 `json:"term"`
	Operation  string `json:"operation"`
	ValueBytes int    `json:"value_bytes"`
}

type Diagnostics struct {
	Status       Status        `json:"status"`
	Members      []string      `json:"members"`
	Snapshot     uint64        `json:"snapshot_index"`
	Entries      []LogMetadata `json:"entries"`
	Events       []TraceEvent  `json:"events"`
	Elections    []TraceEvent  `json:"elections"`
	PeerFailures []RPCFailure  `json:"peer_failures"`
}

// One retained record per configured peer: bounded independently of log volume.
// These are historical transport/server errors, not a current health verdict.
type RPCFailure struct {
	Peer   string    `json:"peer"`
	Method string    `json:"method"`
	At     time.Time `json:"at"`
	Count  uint64    `json:"count"`
	Error  string    `json:"error"`
}

func (n *Node) recordRPCFailure(peer, method string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopped {
		return
	}
	if n.peerFailures == nil {
		n.peerFailures = make(map[string]RPCFailure)
	}
	message := err.Error()
	if len(message) > 512 {
		message = message[:512]
	}
	n.peerFailures[peer] = RPCFailure{Peer: peer, Method: method, At: time.Now().UTC(), Count: n.peerFailures[peer].Count + 1, Error: message}
}

func (n *Node) localDiagnostics() Diagnostics {
	n.mu.Lock()
	defer n.mu.Unlock()
	members := append(n.sortedPeerIDsLocked(), n.cfg.ID)
	sort.Strings(members)
	d := Diagnostics{Status: n.statusLocked(), Members: members, Snapshot: n.snap.Index, Events: n.trace.events.recent(), Elections: n.trace.elections.recent(), Entries: []LogMetadata{}}
	for _, peer := range n.sortedPeerIDsLocked() {
		if failure, ok := n.peerFailures[peer]; ok {
			d.PeerFailures = append(d.PeerFailures, failure)
		}
	}
	for i := len(n.log) - 1; i >= max(0, len(n.log)-64); i-- {
		entry := n.log[i]
		d.Entries = append(d.Entries, LogMetadata{Index: entry.Index, Term: entry.Term, Operation: entry.Command.Operation, ValueBytes: len(entry.Command.Value)})
	}
	return d
}

func (r *rpcService) Diagnostics(_ struct{}, reply *Diagnostics) error {
	*reply = r.node.localDiagnostics()
	return nil
}

func (n *Node) Diagnostics(id string) (Diagnostics, error) {
	if id == "" || id == n.cfg.ID {
		return n.localDiagnostics(), nil
	}
	address, ok := n.cfg.Peers[id]
	if !ok {
		return Diagnostics{}, ErrUnknownMember
	}
	var view Diagnostics
	if err := rpcCall(address, "Raft.Diagnostics", struct{}{}, &view, n.cfg.RPCTimeout); err != nil {
		return Diagnostics{}, fmt.Errorf("member %q unavailable: %w", id, err)
	}
	if view.Status.ID != id {
		return Diagnostics{}, fmt.Errorf("member %q returned unexpected identity", id)
	}
	return view, nil
}
