package raft

import (
	"fmt"
	"sort"

	"time"
)

type LogEvent struct {
	Sequence uint64        `json:"sequence"`
	At       time.Time     `json:"at"`
	Type     string        `json:"type"`
	Level    string        `json:"level"`
	Source   string        `json:"source"`
	Message  string        `json:"message"`
	Peer     string        `json:"peer,omitempty"`
	Role     Role          `json:"role,omitempty"`
	Term     uint64        `json:"term,omitempty"`
	Index    uint64        `json:"index,omitempty"`
	Duration time.Duration `json:"duration_ns,omitempty"`
}

type MemberLogs struct {
	Node    string     `json:"node"`
	At      time.Time  `json:"at"`
	Members []string   `json:"members"`
	Events  []LogEvent `json:"events"`
}

// Retain operation names and outcome codes. SQL text and values are omitted.
func (n *Node) RecordRequest(operation string, duration time.Duration, code int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requestSequence++
	level, kind := "info", "request.completed"
	if code >= 400 {
		level, kind = "error", "request.error"
	}
	event := LogEvent{Sequence: n.requestSequence, At: time.Now().UTC(), Source: "api", Level: level, Type: kind, Message: fmt.Sprintf("%s · HTTP %d", operation, code), Duration: duration}
	const limit = 500
	if len(n.requestEvents) < limit {
		n.requestEvents = append(n.requestEvents, event)
		return
	}
	n.requestEvents[(event.Sequence-1)%limit] = event
}

func (n *Node) localLogs() MemberLogs {
	n.mu.Lock()
	ids := append(n.sortedPeerIDsLocked(), n.cfg.ID)
	events := append([]LogEvent{}, n.requestEvents...)
	protocol := n.trace.events.recent()
	elections := n.trace.elections.recent()
	n.mu.Unlock()

	seen := make(map[uint64]bool, len(protocol))
	for _, e := range append(protocol, elections...) {
		if seen[e.Sequence] {
			continue
		}
		seen[e.Sequence] = true
		level := "info"
		if e.Type == "storage.failed" {
			level = "error"
		}
		if e.Type == "log.retry" || e.Type == "log.reconciled" || e.Type == "election.started" {
			level = "warn"
		}
		events = append(events, LogEvent{At: e.At, Sequence: e.Sequence, Type: e.Type, Source: "raft", Level: level, Peer: e.Peer, Role: e.Role, Term: e.Term, Index: e.Index, Duration: e.Duration, Message: fmt.Sprintf("%s · term %d · index %d", e.Role, e.Term, e.Index)})
	}
	sort.Strings(ids)
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.After(events[j].At) })
	return MemberLogs{Node: n.cfg.ID, At: time.Now().UTC(), Members: ids, Events: events}
}

func (r *rpcService) Logs(_ struct{}, reply *MemberLogs) error {
	*reply = r.node.localLogs()
	return nil
}

func (n *Node) Logs(id string) (MemberLogs, error) {
	if id == "" || id == n.cfg.ID {
		return n.localLogs(), nil
	}
	address, ok := n.cfg.Peers[id]
	if !ok {
		return MemberLogs{}, ErrUnknownMember
	}
	var view MemberLogs
	if err := rpcCall(address, "Raft.Logs", struct{}{}, &view, n.cfg.RPCTimeout); err != nil {
		return MemberLogs{}, fmt.Errorf("member %q unavailable: %w", id, err)
	}
	if view.Node != id {
		return MemberLogs{}, fmt.Errorf("member %q returned unexpected identity", id)
	}
	return view, nil
}
