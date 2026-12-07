package raft

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testConfig(id, address, dir string, peers map[string]string) Config {
	return Config{ID: id, ListenAddress: address, DataDir: dir, Peers: peers, ElectionTimeoutMin: 120 * time.Millisecond, ElectionTimeoutMax: 220 * time.Millisecond, HeartbeatInterval: 25 * time.Millisecond, RPCTimeout: 100 * time.Millisecond}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

func TestRequestVotePersistsOneVotePerTerm(t *testing.T) {
	dir := t.TempDir()
	node, err := New(testConfig("n1", freeAddress(t), dir, map[string]string{"n2": freeAddress(t)}))
	if err != nil {
		t.Fatal(err)
	}
	first, err := node.requestVoteHandler(RequestVoteRequest{Term: 4, CandidateID: "n2"})
	if err != nil || !first.VoteGranted || first.Term != 4 {
		t.Fatalf("first vote = %#v, %v", first, err)
	}
	second, err := node.requestVoteHandler(RequestVoteRequest{Term: 4, CandidateID: "n3"})
	if err != nil || second.VoteGranted {
		t.Fatalf("second vote = %#v, %v; want denied", second, err)
	}
	stale, err := node.requestVoteHandler(RequestVoteRequest{Term: 3, CandidateID: "n2"})
	if err != nil || stale.VoteGranted || stale.Term != 4 {
		t.Fatalf("stale vote = %#v, %v", stale, err)
	}
	reopened, err := New(testConfig("n1", freeAddress(t), dir, map[string]string{"n2": "127.0.0.1:1"}))
	if err != nil {
		t.Fatal(err)
	}
	status := reopened.Status()
	if status.Term != 4 || status.VotedFor != "n2" {
		t.Fatalf("recovered status = %#v", status)
	}
}

func TestVoteRejectsUnknownCandidateAndAppendStepsDown(t *testing.T) {
	node, err := New(testConfig("n1", freeAddress(t), t.TempDir(), map[string]string{"n2": freeAddress(t)}))
	if err != nil {
		t.Fatal(err)
	}
	vote, err := node.requestVoteHandler(RequestVoteRequest{Term: 2, CandidateID: "intruder"})
	if err != nil || vote.VoteGranted {
		t.Fatalf("unknown candidate vote = %#v, %v", vote, err)
	}
	append, err := node.appendEntriesHandler(AppendEntriesRequest{Term: 5, LeaderID: "n2"})
	if err != nil || !append.Success || append.Term != 5 {
		t.Fatalf("AppendEntries = %#v, %v", append, err)
	}
	status := node.Status()
	if status.Role != Follower || status.Term != 5 || status.LeaderID != "n2" {
		t.Fatalf("stepdown status = %#v", status)
	}
}

func TestRequestVoteRejectsCandidateWithStaleLog(t *testing.T) {
	dir := t.TempDir()
	if err := saveLog(dir, []LogEntry{{Index: 1, Term: 3, Command: Command{Operation: "set", Key: "k", Value: []byte("v")}}}); err != nil {
		t.Fatal(err)
	}
	node, err := New(testConfig("n1", freeAddress(t), dir, map[string]string{"n2": freeAddress(t)}))
	if err != nil {
		t.Fatal(err)
	}
	response, err := node.requestVoteHandler(RequestVoteRequest{Term: 4, CandidateID: "n2", LastLogIndex: 0, LastLogTerm: 0})
	if err != nil || response.VoteGranted {
		t.Fatalf("stale candidate vote = %#v, %v; want denial", response, err)
	}
	if status := node.Status(); status.Term != 4 || status.VotedFor != "" {
		t.Fatalf("stale candidate changed state unexpectedly: %#v", status)
	}
}

func TestAppendEntriesRepairsConflictingUncommittedSuffix(t *testing.T) {
	dir := t.TempDir()
	initial := []LogEntry{
		{Index: 1, Term: 1, Command: Command{Operation: "set", Key: "a", Value: []byte("one")}},
		{Index: 2, Term: 1, Command: Command{Operation: "set", Key: "b", Value: []byte("old")}},
	}
	if err := saveLog(dir, initial); err != nil {
		t.Fatal(err)
	}
	node, err := New(testConfig("n1", freeAddress(t), dir, map[string]string{"n2": freeAddress(t)}))
	if err != nil {
		t.Fatal(err)
	}
	response, err := node.appendEntriesHandler(AppendEntriesRequest{
		Term: 2, LeaderID: "n2", PrevLogIndex: 1, PrevLogTerm: 1,
		Entries: []LogEntry{{Index: 2, Term: 2, Command: Command{Operation: "set", Key: "b", Value: []byte("new")}}},
	})
	if err != nil || !response.Success || response.MatchIndex != 2 {
		t.Fatalf("AppendEntries repair = %#v, %v", response, err)
	}
	if len(node.log) != 2 || node.log[1].Term != 2 || string(node.log[1].Command.Value) != "new" {
		t.Fatalf("repaired log = %#v", node.log)
	}
	var observed bool
	for _, event := range node.localDiagnostics().Events {
		if event.Type == "log.reconciled" && event.Index == 2 && event.Peer == "n2" {
			observed = true
		}
	}
	if !observed {
		t.Fatal("durable suffix repair missing from protocol trace")
	}
	recovered, err := loadLog(dir)
	if err != nil || len(recovered) != 2 || recovered[1].Term != 2 || string(recovered[1].Command.Value) != "new" {
		t.Fatalf("persisted repaired log = %#v, %v", recovered, err)
	}
}

func TestElectionTimeoutHonorsPendingHeartbeat(t *testing.T) {
	n := faultTestNode(t, true)
	reply, err := n.appendEntriesHandler(AppendEntriesRequest{Term: 2, LeaderID: "n2"})
	if err != nil || !reply.Success {
		t.Fatalf("heartbeat = %+v, %v", reply, err)
	}

	// Simulate the timer case being selected while the reset is also pending.
	n.startElection()
	if status := n.Status(); status.Term != 2 || status.Role != Follower || status.LeaderID != "n2" {
		t.Fatalf("stale timeout changed leadership: %+v", status)
	}
	state, err := loadState(n.cfg.DataDir)
	if err != nil || state.CurrentTerm != 2 || state.VotedFor != "" {
		t.Fatalf("stale timeout changed durable vote: %+v, %v", state, err)
	}
}

func TestSingleNodeElectsItselfAndPersistsTerm(t *testing.T) {
	dir := t.TempDir()
	address := freeAddress(t)
	node, err := New(testConfig("solo", address, dir, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool { return node.Status().Role == Leader })
	status := node.Status()
	if status.Term == 0 || status.VotedFor != "solo" {
		t.Fatalf("leader status = %#v", status)
	}
	time.Sleep(660 * time.Millisecond)
	if stable := node.Status(); stable.Role != Leader || stable.Term != status.Term {
		t.Fatalf("leader changed election state during heartbeats: initial=%#v current=%#v", status, stable)
	}
	if err := node.Stop(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(testConfig("solo", address, dir, nil))
	if err != nil {
		t.Fatal(err)
	}
	recovered := restarted.Status()
	if recovered.Term != status.Term || recovered.VotedFor != "solo" || recovered.Role != Follower {
		t.Fatalf("restarted state = %#v, prior = %#v", recovered, status)
	}
}

func TestThreeNodeElectionAndLeaderFailover(t *testing.T) {
	addresses := map[string]string{"n1": freeAddress(t), "n2": freeAddress(t), "n3": freeAddress(t)}
	root := t.TempDir()
	nodes := make(map[string]*Node, 3)
	for _, id := range []string{"n1", "n2", "n3"} {
		peers := make(map[string]string)
		for peer, address := range addresses {
			if peer != id {
				peers[peer] = address
			}
		}
		node, err := New(testConfig(id, addresses[id], filepath.Join(root, id), peers))
		if err != nil {
			t.Fatal(err)
		}
		nodes[id] = node
	}
	for _, node := range nodes {
		if err := node.Start(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, node := range nodes {
			_ = node.Stop()
		}
	})
	leader := awaitLeader(t, nodes, 3*time.Second)
	oldTerm := leader.Status().Term
	if err := leader.Stop(); err != nil {
		t.Fatal(err)
	}
	delete(nodes, leader.Status().ID)
	newLeader := awaitLeader(t, nodes, 3*time.Second)
	if newLeader.Status().Term <= oldTerm {
		t.Fatalf("new term %d did not advance past old term %d", newLeader.Status().Term, oldTerm)
	}
}

func TestCorruptPersistentStateFailsOpen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "raft.state"), []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(testConfig("n1", freeAddress(t), dir, nil)); err == nil {
		t.Fatal("New accepted corrupt persistent state")
	}
}

func TestTermOverflowDoesNotWrap(t *testing.T) {
	dir := t.TempDir()
	if err := saveState(dir, persistentState{CurrentTerm: ^uint64(0)}); err != nil {
		t.Fatal(err)
	}
	node, err := New(testConfig("solo", freeAddress(t), dir, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	defer node.Stop()
	waitFor(t, time.Second, func() bool { return node.Status().LastError != "" })
	if status := node.Status(); status.Term != ^uint64(0) || status.Role != Follower {
		t.Fatalf("overflow status = %#v", status)
	}
}

func TestNewRejectsInvalidPeerAndChangedMembership(t *testing.T) {
	if _, err := New(testConfig("n1", "127.0.0.1:1", t.TempDir(), map[string]string{"n2": "bad-address"})); err == nil {
		t.Fatal("New accepted invalid peer address")
	}
	dir := t.TempDir()
	if err := saveState(dir, persistentState{CurrentTerm: 3, VotedFor: "removed-node"}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(testConfig("n1", "127.0.0.1:1", dir, map[string]string{"n2": "127.0.0.1:2"})); err == nil {
		t.Fatal("New accepted persisted vote outside configured membership")
	}
}

func TestPersistentStateIsJSON(t *testing.T) {
	state := persistentState{CurrentTerm: 7, VotedFor: "n2"}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var decoded persistentState
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded != state {
		t.Fatalf("state roundtrip = %#v, %v", decoded, err)
	}
}

func awaitLeader(t *testing.T, nodes map[string]*Node, timeout time.Duration) *Node {
	t.Helper()
	var leader *Node
	waitFor(t, timeout, func() bool {
		count := 0
		for _, node := range nodes {
			if node.Status().Role == Leader {
				leader = node
				count++
			}
		}
		return count == 1
	})
	return leader
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true before timeout")
}
