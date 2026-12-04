package raft_test

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexusdb/nexusdb/internal/executor"
)

type registerOperation struct {
	start, end int64
	write      bool
	value      string
}

// Exhaustively find a legal single-register ordering respecting real-time
// precedence. Small histories keep the independent model bounded.
func registerHistoryValid(history []registerOperation, initial string) bool {
	var search func(uint64, string) bool
	search = func(done uint64, value string) bool {
		if done == (uint64(1)<<len(history))-1 {
			return true
		}
		for i, op := range history {
			if done&(1<<i) != 0 {
				continue
			}
			eligible := true
			for j, prior := range history {
				if done&(1<<j) == 0 && prior.end < op.start {
					eligible = false
					break
				}
			}
			if !eligible || (!op.write && op.value != value) {
				continue
			}
			next := value
			if op.write {
				next = op.value
			}
			if search(done|(1<<i), next) {
				return true
			}
		}
		return false
	}
	return search(0, initial)
}

func TestRegisterHistoryModelRejectsStaleRead(t *testing.T) {
	if registerHistoryValid([]registerOperation{{start: 1, end: 2, write: true, value: "new"}, {start: 3, end: 4, value: "old"}}, "old") {
		t.Fatal("model accepted stale read")
	}
	if !registerHistoryValid([]registerOperation{{start: 1, end: 4, write: true, value: "new"}, {start: 2, end: 3, value: "old"}}, "old") {
		t.Fatal("model rejected legal overlapping read")
	}
}

func TestConcurrentRegisterHistoryAcrossLeaderRestart(t *testing.T) {
	addresses := freeRaftAddresses(t, "n1", "n2", "n3")
	root := t.TempDir()
	nodes := map[string]testNode{}
	for id, address := range addresses {
		item := makeTestNode(t, id, address, filepath.Join(root, id), peersFor(id, addresses))
		nodes[id] = item
		if err := item.node.Start(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, item := range nodes {
			item.node.Stop()
			item.store.Close()
		}
	})
	for epoch := 0; epoch < 2; epoch++ {
		leader := waitForLeader(t, nodes, 5*time.Second)
		item := nodes[leader.Status().ID]
		engine := executor.New(mustReplicatedStore(t, item.store, leader))
		initial := "initial"
		if _, err := engine.ExecuteNative(executor.NativeRequest{Operation: "SET", Key: "history", Value: &initial}); err != nil {
			t.Fatal(err)
		}
		history := make([]registerOperation, 12)
		var clock atomic.Int64
		var wg sync.WaitGroup
		for client := 0; client < 3; client++ {
			wg.Add(1)
			go func(client int) {
				defer wg.Done()
				for step := 0; step < 4; step++ {
					i := client*4 + step
					op := registerOperation{write: step%2 == 0, start: clock.Add(1)}
					req := executor.NativeRequest{Operation: "GET", Key: "history"}
					if op.write {
						op.value = fmt.Sprintf("%d/%d/%d", epoch, client, step)
						req.Operation = "SET"
						req.Value = &op.value
					}
					result, err := engine.ExecuteNative(req)
					op.end = clock.Add(1)
					if err != nil {
						t.Errorf("operation: %v", err)
						return
					}
					if !op.write {
						if len(result.Rows) != 1 {
							t.Errorf("missing register: %+v", result)
							return
						}
						op.value = result.Rows[0][1].(string)
					}
					history[i] = op
				}
			}(client)
		}
		wg.Wait()
		if t.Failed() {
			return
		}
		if !registerHistoryValid(history, initial) {
			t.Fatalf("nonlinearizable history: %+v", history)
		}
		last, err := engine.ExecuteNative(executor.NativeRequest{Operation: "GET", Key: "history"})
		if err != nil {
			t.Fatal(err)
		}
		if epoch == 0 {
			id := leader.Status().ID
			leader.Stop()
			item.store.Close()
			delete(nodes, id)
			replacement := waitForLeader(t, nodes, 5*time.Second)
			next := nodes[replacement.Status().ID]
			got, err := executor.New(mustReplicatedStore(t, next.store, replacement)).ExecuteNative(executor.NativeRequest{Operation: "GET", Key: "history"})
			if err != nil || fmt.Sprint(got.Rows) != fmt.Sprint(last.Rows) {
				t.Fatalf("acknowledged register lost: %+v %v", got, err)
			}
			reopened := makeTestNode(t, id, addresses[id], filepath.Join(root, id), peersFor(id, addresses))
			nodes[id] = reopened
			if err := reopened.node.Start(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
