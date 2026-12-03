package raft

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestMemberLogsWindowAndPeer(t *testing.T) {
	peer, err := New(testConfig("n2", freeAddress(t), t.TempDir(), nil))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 101; j++ {
				peer.RecordRequest("SELECT", time.Second, 400)
			}
		}()
	}
	wg.Wait()
	peer.mu.Lock()
	peer.traceLocked("election.started", "", 1, 0)
	peer.mu.Unlock()
	if err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Stop()
	observer, err := New(testConfig("n1", freeAddress(t), t.TempDir(), map[string]string{"n2": peer.Address()}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := observer.Logs("n2")
	if err != nil || got.Node != "n2" {
		t.Fatal(got.Node, err)
	}
	ids := map[uint64]bool{}
	elections := 0
	for _, e := range got.Events {
		if e.Source == "api" {
			if e.Sequence < 6 || ids[e.Sequence] || e.Level != "error" {
				t.Fatal(e)
			}
			ids[e.Sequence] = true
		} else if e.Type == "election.started" {
			elections++
		}
	}
	if len(ids) != 500 || elections != 1 {
		t.Fatal(len(ids), elections)
	}
	if _, err := observer.Logs("http://example.invalid"); !errors.Is(err, ErrUnknownMember) {
		t.Fatal(err)
	}
	if err := peer.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := observer.Logs("n2"); err == nil {
		t.Fatal("unreachable peer returned logs")
	}
}
