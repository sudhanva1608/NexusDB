package raft

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/nexusdb/nexusdb/internal/metrics"
)

type Measurement struct {
	Status    Status         `json:"status"`
	Resources metrics.Report `json:"resources"`
	Recent    []TraceEvent   `json:"recent"`
}
type MeasuredMember struct {
	ID     string       `json:"id"`
	Sample *Measurement `json:"sample"`
}
type Performance struct {
	At       time.Time        `json:"at"`
	Observer string           `json:"observer"`
	Majority int              `json:"majority"`
	Members  []MeasuredMember `json:"members"`
}

func (n *Node) measurement(seconds int) (Measurement, error) {
	if n.cfg.Performance == nil {
		return Measurement{}, errors.New("metrics sampler unavailable")
	}
	if seconds != 60 && seconds != 300 && seconds != 900 {
		return Measurement{}, errors.New("unsupported metrics window")
	}
	// Sampling disk, CPU and memory must never hold the consensus lock.
	resources := n.cfg.Performance(seconds)
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, e := range n.trace.elections.recent() {
		if e.Type == "election.won" {
			ms := float64(e.Duration) / float64(time.Millisecond)
			resources.ElectionMS = &ms
			break
		}
	}
	recent := make([]TraceEvent, 0, 6)
	for _, e := range n.trace.events.recent() {
		if e.Type == "heartbeat" {
			continue
		}
		recent = append(recent, e)
		if len(recent) == cap(recent) {
			break
		}
	}
	return Measurement{Status: n.statusLocked(), Resources: resources, Recent: recent}, nil
}

func (r *rpcService) Measure(seconds int, reply *[]byte) error {
	view, err := r.node.measurement(seconds)
	if err != nil {
		return err
	}
	// JSON preserves the distinction between a zero gauge and an absent gauge.
	*reply, err = json.Marshal(view)
	return err
}

func (n *Node) Performance(seconds int) Performance {
	members := []MeasuredMember{{ID: n.cfg.ID}}
	if view, err := n.measurement(seconds); err == nil {
		members[0].Sample = &view
	}
	for id := range n.cfg.Peers {
		members = append(members, MeasuredMember{ID: id})
	}
	var wg sync.WaitGroup
	for i := 1; i < len(members); i++ {
		wg.Add(1)
		go func(member *MeasuredMember) {
			defer wg.Done()
			var raw []byte
			var view Measurement
			if rpcCall(n.cfg.Peers[member.ID], "Raft.Measure", seconds, &raw, n.cfg.RPCTimeout) == nil && json.Unmarshal(raw, &view) == nil && view.Status.ID == member.ID {
				member.Sample = &view
			}
		}(&members[i])
	}
	wg.Wait()
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
	return Performance{At: time.Now().UTC(), Observer: n.cfg.ID, Majority: len(members)/2 + 1, Members: members}
}
