package raft

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func faultTestNode(t *testing.T, peers bool) *Node {
	t.Helper()
	cfg := testConfig("n1", "127.0.0.1:0", t.TempDir(), nil)
	if peers {
		cfg.Peers = map[string]string{"n2": "127.0.0.1:1", "n3": "127.0.0.1:2"}
	}
	cfg.Apply = func(Command) error { return nil }
	if err := saveState(cfg.DataDir, persistentState{CurrentTerm: 2}); err != nil {
		t.Fatal(err)
	}
	n, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A directory at the temporary file path reliably fails publication on both
// Unix and Windows, including when tests run with elevated permissions.
func blockPublication(t *testing.T, dir, name string) func() {
	t.Helper()
	path := filepath.Join(dir, name+".tmp")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func assertFaultLatched(t *testing.T, n *Node) {
	t.Helper()
	before := n.Status()
	if before.Role != Follower || before.LeaderID != "" || !strings.Contains(before.LastError, ErrStorageFault.Error()) || n.LeaderTerm() != 0 {
		t.Fatalf("faulted status = %+v", before)
	}
	state, err := loadState(n.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := loadLog(n.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := n.Propose(Command{Operation: "set", Key: "blocked"}); !errors.Is(err, ErrStorageFault) {
				t.Errorf("proposal after fault = %v", err)
			}
			if err := n.ReadBarrier(); !errors.Is(err, ErrStorageFault) {
				t.Errorf("read after fault = %v", err)
			}
			vote, err := n.requestVoteHandler(RequestVoteRequest{Term: before.Term + 1, CandidateID: "n2"})
			if vote.VoteGranted || !errors.Is(err, ErrStorageFault) {
				t.Errorf("vote after fault = %+v, %v", vote, err)
			}
			appendReply, err := n.appendEntriesHandler(AppendEntriesRequest{Term: before.Term + 1, LeaderID: "n2"})
			if appendReply.Success || !errors.Is(err, ErrStorageFault) {
				t.Errorf("append after fault = %+v, %v", appendReply, err)
			}
			n.startElection()
		}()
	}
	wg.Wait()
	if after := n.Status(); after != before {
		t.Fatalf("faulted node changed state: before=%+v after=%+v", before, after)
	}
	if err := n.Start(); !errors.Is(err, ErrStorageFault) {
		t.Fatalf("Start reused faulted instance: %v", err)
	}
	afterState, err := loadState(n.cfg.DataDir)
	if err != nil || afterState != state {
		t.Fatalf("faulted node wrote state: %+v, %v", afterState, err)
	}
	afterLog, err := loadLog(n.cfg.DataDir)
	if err != nil || !reflect.DeepEqual(afterLog, entries) {
		t.Fatalf("faulted node wrote log: %+v, %v", afterLog, err)
	}
	var failures int
	for _, event := range n.localLogs().Events {
		if event.Type == "storage.failed" && event.Level == "error" {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("storage failure events = %d, want one", failures)
	}
}

func TestPersistenceFailuresRequireReopen(t *testing.T) {
	for _, scenario := range []string{"election", "vote", "higher-term-vote", "higher-term-append", "follower-log", "follower-commit", "leader-log", "leader-commit"} {
		t.Run(scenario, func(t *testing.T) {
			n := faultTestNode(t, !strings.HasPrefix(scenario, "leader-"))
			name := "raft.state"
			if strings.HasSuffix(scenario, "-log") {
				name = logFileName
			}
			unblock := blockPublication(t, n.cfg.DataDir, name)
			var err error
			switch scenario {
			case "election":
				n.startElection()
				err = n.diskFault
			case "vote", "higher-term-vote":
				term := uint64(2)
				if scenario == "higher-term-vote" {
					term++
				}
				var reply RequestVoteResponse
				reply, err = n.requestVoteHandler(RequestVoteRequest{Term: term, CandidateID: "n2"})
				if reply.VoteGranted {
					t.Fatal("acknowledged failed vote")
				}
			case "higher-term-append":
				var reply AppendEntriesResponse
				reply, err = n.appendEntriesHandler(AppendEntriesRequest{Term: 3, LeaderID: "n2"})
				if reply.Success {
					t.Fatal("acknowledged failed term write")
				}
			case "follower-log", "follower-commit":
				var reply AppendEntriesResponse
				reply, err = n.appendEntriesHandler(AppendEntriesRequest{Term: 2, LeaderID: "n2", LeaderCommit: 1, Entries: []LogEntry{{Index: 1, Term: 2, Command: Command{Operation: "set", Key: "k"}}}})
				if reply.Success {
					t.Fatal("acknowledged failed append")
				}
			default:
				n.role, n.leaderID = Leader, n.cfg.ID
				err = n.Propose(Command{Operation: "set", Key: "k"})
			}
			if !errors.Is(err, ErrStorageFault) {
				t.Fatalf("failure = %v", err)
			}
			unblock()
			assertFaultLatched(t, n)
			reopened, err := New(n.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if status := reopened.Status(); status.Term != 2 || status.VotedFor != "" || status.CommitIndex != 0 || status.LastApplied != 0 || status.LastError != "" {
				t.Fatalf("recovered state = %+v", status)
			}
			if len(n.cfg.Peers) > 0 {
				last, term := reopened.lastLogLocked()
				reply, err := reopened.requestVoteHandler(RequestVoteRequest{Term: 3, CandidateID: "n3", LastLogIndex: last, LastLogTerm: term})
				if err != nil || !reply.VoteGranted {
					t.Fatalf("vote after reopen = %+v, %v", reply, err)
				}
			} else {
				reopened.startElection()
				if err := reopened.Propose(Command{Operation: "set", Key: "after-reopen"}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestApplyAndAppliedCheckpointFailureReplayOnReopen(t *testing.T) {
	for _, phase := range []string{"apply", "applied-checkpoint"} {
		t.Run(phase, func(t *testing.T) {
			n := faultTestNode(t, false)
			n.role, n.leaderID = Leader, n.cfg.ID
			var calls int
			var unblock func()
			valuePath := filepath.Join(n.cfg.DataDir, "applied-value")
			n.cfg.Apply = func(c Command) error {
				calls++
				// Model an idempotent durable Set which can fail after writing.
				if err := os.WriteFile(valuePath, c.Value, 0600); err != nil {
					return err
				}
				if calls == 1 {
					if phase == "apply" {
						return errors.New("injected apply failure after write")
					}
					unblock = blockPublication(t, n.cfg.DataDir, "raft.state")
				}
				return nil
			}
			if err := n.Propose(Command{Operation: "set", Key: "k", Value: []byte("committed")}); !errors.Is(err, ErrStorageFault) {
				t.Fatalf("proposal = %v", err)
			}
			if unblock != nil {
				unblock()
			}
			assertFaultLatched(t, n)
			if calls != 1 {
				t.Fatalf("faulted instance reapplied %d times", calls)
			}
			durable, err := loadState(n.cfg.DataDir)
			if err != nil || durable.CommitIndex != 1 || durable.LastApplied != 0 {
				t.Fatalf("replay checkpoint = %+v, %v", durable, err)
			}
			reopened, err := New(n.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := reopened.Start(); err != nil {
				t.Fatal(err)
			}
			defer reopened.Stop()
			value, err := os.ReadFile(valuePath)
			if err != nil || string(value) != "committed" || calls != 2 || reopened.Status().LastApplied != 1 {
				t.Fatalf("replay: value=%q calls=%d err=%v", value, calls, err)
			}
		})
	}
}

func TestSnapshotFailuresRequireReopen(t *testing.T) {
	for _, phase := range []string{"capture", "snapshot-file", "trim-log", "restore", "state"} {
		t.Run(phase, func(t *testing.T) {
			n := faultTestNode(t, false)
			n.role, n.leaderID = Leader, n.cfg.ID
			n.cfg.SnapshotEvery = 1
			var unblock func()
			n.cfg.Snapshot = func() ([]byte, error) {
				switch phase {
				case "capture":
					return nil, errors.New("injected capture failure")
				case "snapshot-file":
					unblock = blockPublication(t, n.cfg.DataDir, snapshotFile)
				case "trim-log":
					unblock = blockPublication(t, n.cfg.DataDir, logFileName)
				case "state":
					unblock = blockPublication(t, n.cfg.DataDir, "raft.state")
				}
				return []byte("committed snapshot"), nil
			}
			n.cfg.Restore = func([]byte) error {
				if phase == "restore" {
					return errors.New("injected restore failure")
				}
				return nil
			}
			if err := n.Propose(Command{Operation: "set", Key: "k"}); !errors.Is(err, ErrStorageFault) {
				t.Fatalf("snapshot error = %v", err)
			}
			if unblock != nil {
				unblock()
			}
			assertFaultLatched(t, n)
			n.cfg.SnapshotEvery = 0
			n.cfg.Restore = func([]byte) error { return nil }
			reopened, err := New(n.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if s := reopened.Status(); s.CommitIndex != 1 || s.LastApplied != 1 {
				t.Fatalf("lost committed snapshot prefix: %+v", s)
			}
			reopened.startElection()
			if err := reopened.Propose(Command{Operation: "set", Key: "after-reopen"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
