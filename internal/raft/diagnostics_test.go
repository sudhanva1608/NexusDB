package raft

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticsRetentionAndDetachedMetadata(t *testing.T) {
	n, err := New(testConfig("n1", freeAddress(t), t.TempDir(), nil))
	if err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	n.traceLocked("election.started", "", 0, 0)
	n.traceLocked("election.won", "", 0, 1)
	for i := 1; i <= 300; i++ {
		n.log = append(n.log, LogEntry{Index: uint64(i), Term: 1, Command: Command{Operation: "set", Key: "private-key", Value: []byte("private-value")}})
		n.traceLocked("log.appended", "", uint64(i), 1)
	}
	n.traceLocked("heartbeat", "peer", 300, 0)
	n.traceLocked("heartbeat", "peer", 300, 0)
	n.mu.Unlock()
	d, err := n.Diagnostics("n1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Events) != 256 || d.Events[0].Type != "heartbeat" || d.Events[1].Type != "log.appended" || d.Events[0].Sequence-d.Events[255].Sequence != 255 {
		t.Fatal("bad event retention")
	}
	if len(d.Elections) != 2 || d.Elections[0].Type != "election.won" || len(d.Entries) != 64 || d.Entries[0].Index != 300 || d.Entries[63].Index != 237 {
		t.Fatal("bad election or log window")
	}
	body, err := json.Marshal(d)
	if err != nil || strings.Contains(string(body), "private-") {
		t.Fatal("diagnostics included application data")
	}
	d.Events[0].Type = "changed"
	if n.localDiagnostics().Events[0].Type != "heartbeat" {
		t.Fatal("caller changed live trace")
	}
	if _, err := n.Diagnostics("127.0.0.1:12345"); !errors.Is(err, ErrUnknownMember) {
		t.Fatal(err)
	}
}

func TestPeerRPCFailuresRetainBoundedDetachedEvidence(t *testing.T) {
	n, err := New(testConfig("n1", freeAddress(t), t.TempDir(), map[string]string{"n2": "127.0.0.1:1"}))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		n.recordRPCFailure("n2", "AppendEntries", errors.New(strings.Repeat("x", 1000)))
	}
	d := n.localDiagnostics()
	if len(d.PeerFailures) != 1 || d.PeerFailures[0].Count != 300 || len(d.PeerFailures[0].Error) != 512 {
		t.Fatalf("unbounded or missing errors: %+v", d.PeerFailures)
	}
	d.PeerFailures[0].Error = "changed"
	if n.localDiagnostics().PeerFailures[0].Error == "changed" {
		t.Fatal("diagnostics alias live peer errors")
	}
	// Exercise an actual failed outgoing RPC as well as retention.
	n.requestVote("n2", 1, 0, 0)
	if got := n.localDiagnostics().PeerFailures[0]; got.Count != 301 || got.Method != "RequestVote" {
		t.Fatalf("missing outgoing failure: %+v", got)
	}
}

func TestInspectPeerAndUnavailableMember(t *testing.T) {
	peer, err := New(testConfig("n2", freeAddress(t), t.TempDir(), nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Stop()
	cfg := testConfig("n1", freeAddress(t), t.TempDir(), map[string]string{"n2": peer.Address()})
	cfg.RPCTimeout = time.Second
	observer, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	view, err := observer.Diagnostics("n2")
	if err != nil || view.Status.ID != "n2" {
		t.Fatal(view, err)
	}
	if err := peer.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := observer.Diagnostics("n2"); err == nil {
		t.Fatal("unreachable peer reported a sample")
	}
}

func TestReplicationRoundCommitsTailAfterInstallingSnapshot(t *testing.T) {
	followerConfig := testConfig("follower", freeAddress(t), t.TempDir(), map[string]string{"leader": freeAddress(t)})
	followerConfig.Restore = func([]byte) error { return nil }
	followerConfig.ElectionTimeoutMin = 3 * time.Second
	followerConfig.ElectionTimeoutMax = 4 * time.Second
	follower, err := New(followerConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := follower.Start(); err != nil {
		t.Fatal(err)
	}
	defer follower.Stop()
	config := testConfig("leader", freeAddress(t), t.TempDir(), map[string]string{"follower": follower.Address()})
	config.RPCTimeout = time.Second
	config.Apply = func(Command) error { return nil }
	leader, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	// Supply an already compacted committed prefix, then propose a new
	// tail entry. No background heartbeat is running on the test leader.
	leader.role = Leader
	leader.state = persistentState{CurrentTerm: 2, CommitIndex: 4, LastApplied: 4}
	leader.snap = Snapshot{Index: 4, Term: 1, Data: []byte("state")}
	if err := leader.Propose(Command{Operation: "set", Key: "tail", Value: []byte("v")}); err != nil {
		t.Fatal(err)
	}
	state := follower.localDiagnostics()
	if state.Snapshot != 4 || len(state.Entries) != 1 || state.Entries[0].Index != 5 || leader.Status().CommitIndex != 5 {
		t.Fatalf("incomplete catch-up: %+v", state)
	}
}
