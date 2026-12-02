package raft_test

import (
	"errors"
	"fmt"
	"net"
	"net/rpc"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nexusdb/nexusdb/internal/executor"
	"github.com/nexusdb/nexusdb/internal/raft"
	"github.com/nexusdb/nexusdb/internal/storage"
)

type testNode struct {
	node  *raft.Node
	store *storage.PersistentStore
}

func makeTestNode(t *testing.T, id, address, dir string, peers map[string]string) testNode {
	t.Helper()
	store, err := storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(command raft.Command) error {
		switch command.Operation {
		case "set":
			return store.Set(command.Key, command.Value)
		case "delete":
			_, err := store.Delete(command.Key)
			return err
		case "noop":
			return nil
		default:
			return fmt.Errorf("unknown command %q", command.Operation)
		}
	}
	node, err := raft.New(raft.Config{ID: id, ListenAddress: address, DataDir: dir, Peers: peers, ElectionTimeoutMin: 450 * time.Millisecond, ElectionTimeoutMax: 700 * time.Millisecond, HeartbeatInterval: 70 * time.Millisecond, RPCTimeout: 250 * time.Millisecond, SnapshotEvery: 4, Snapshot: store.Snapshot, Restore: store.Restore, Apply: apply})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	return testNode{node: node, store: store}
}

func freeRaftAddresses(t *testing.T, ids ...string) map[string]string {
	t.Helper()
	listeners := make([]net.Listener, 0, len(ids))
	addresses := make(map[string]string, len(ids))
	for _, id := range ids {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, listener)
		addresses[id] = listener.Addr().String()
	}
	for _, listener := range listeners {
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return addresses
}

func TestQuorumCommitCatchupPersistenceAndConcurrentCommands(t *testing.T) {
	addresses := freeRaftAddresses(t, "n1", "n2", "n3")
	root := t.TempDir()
	nodes := make(map[string]testNode)
	for _, id := range []string{"n1", "n2", "n3"} {
		peers := make(map[string]string)
		for peer, address := range addresses {
			if peer != id {
				peers[peer] = address
			}
		}
		nodes[id] = makeTestNode(t, id, addresses[id], filepath.Join(root, id), peers)
	}
	for _, item := range nodes {
		if err := item.node.Start(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, item := range nodes {
			_ = item.node.Stop()
			_ = item.store.Close()
		}
	})
	leader := waitForLeader(t, nodes, 4*time.Second)
	follower := anyFollower(nodes, leader)
	if err := follower.Propose(raft.Command{Operation: "set", Key: "not-leader", Value: []byte("x")}); !errors.Is(err, raft.ErrNotLeader) {
		t.Fatalf("follower proposal error = %v; want ErrNotLeader", err)
	}

	const concurrent = 8
	var wg sync.WaitGroup
	errs := make(chan error, concurrent)
	replicated := mustReplicatedStore(t, nodes[leader.Status().ID].store, leader)
	for i := 0; i < concurrent; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ddl := fmt.Sprintf("CREATE TABLE t%d (id INT PRIMARY KEY)", i)
			if i == 0 {
				ddl = "CREATE TABLE t0 (id INT PRIMARY KEY, value TEXT)"
			}
			_, err := executor.New(replicated).Execute(ddl)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent replicated DDL: %v", err)
		}
	}
	engine := executor.New(replicated)
	for _, sql := range []string{
		"INSERT INTO t0 VALUES (1, 'before')",
		"UPDATE t0 SET value = 'after' WHERE id = 1",
		"INSERT INTO t1 VALUES (2)",
		"DELETE FROM t1 WHERE id = 2",
	} {
		if _, err := engine.Execute(sql); err != nil {
			t.Fatalf("replicated SQL %q: %v", sql, err)
		}
	}
	result, err := engine.Execute("SELECT value FROM t0 WHERE id = 1")
	if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != "after" {
		t.Fatalf("replicated update result = %#v, %v", result, err)
	}
	followerNode := nodes[follower.Status().ID]
	followerEngine := executor.New(mustReplicatedStore(t, followerNode.store, followerNode.node))
	if _, err := followerEngine.Execute("SELECT value FROM t0 WHERE id = 1"); !errors.Is(err, raft.ErrNotLeader) {
		t.Fatalf("follower read error = %v; want ErrNotLeader", err)
	}
	beforeBarrier := leader.Status().CommitIndex
	if err := leader.ReadBarrier(); err != nil {
		t.Fatalf("ReadBarrier() = %v", err)
	}
	if status := leader.Status(); status.CommitIndex <= beforeBarrier || status.LastApplied != status.CommitIndex {
		t.Fatalf("read barrier did not commit and apply a current-term marker: %#v", status)
	}
	waitFor(t, 4*time.Second, func() bool {
		for _, item := range nodes {
			if item.node.Status().CommitIndex < concurrent*2+9 {
				return false
			}
			if _, exists, err := item.store.Get("__nexus/schema/t0"); err != nil || !exists {
				return false
			}
		}
		return true
	})

	for _, item := range nodes {
		if err := item.store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate a process restart from each node's durable Raft log and state
	// machine WAL. All schema entries must remain queryable after recovery.
	for id, item := range nodes {
		if err := item.node.Stop(); err != nil {
			t.Fatal(err)
		}
		store, err := storage.OpenPersistent(filepath.Join(root, id))
		if err != nil {
			t.Fatal(err)
		}
		apply := func(command raft.Command) error {
			switch command.Operation {
			case "set":
				return store.Set(command.Key, command.Value)
			case "delete":
				_, err := store.Delete(command.Key)
				return err
			case "noop":
				return nil
			default:
				return fmt.Errorf("unknown command %q", command.Operation)
			}
		}
		node, err := raft.New(raft.Config{ID: id, ListenAddress: addresses[id], DataDir: filepath.Join(root, id), Peers: peersFor(id, addresses), Restore: store.Restore, Apply: apply})
		if err != nil {
			t.Fatal(err)
		}
		if err := node.Start(); err != nil {
			t.Fatal(err)
		}
		result, err := executor.New(store).Execute("SHOW TABLES")
		if err != nil || len(result.Rows) != concurrent {
			t.Fatalf("recovered tables on %s = %d rows, err=%v; want %d", id, len(result.Rows), err, concurrent)
		}
		result, err = executor.New(store).Execute("SELECT value FROM t0 WHERE id = 1")
		if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != "after" {
			t.Fatalf("recovered row on %s = %#v, err=%v", id, result, err)
		}
		_ = node.Stop()
		_ = store.Close()
	}
}

func TestMissingQuorumDoesNotApplyUntilCatchupRestoresMajority(t *testing.T) {
	addresses := freeRaftAddresses(t, "n1", "n2", "n3")
	root := t.TempDir()
	nodes := make(map[string]testNode)
	for _, id := range []string{"n1", "n2", "n3"} {
		nodes[id] = makeTestNode(t, id, addresses[id], filepath.Join(root, id), peersFor(id, addresses))
		if err := nodes[id].node.Start(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, item := range nodes {
			_ = item.node.Stop()
			_ = item.store.Close()
		}
	})
	leader := waitForLeader(t, nodes, 4*time.Second)
	for _, item := range nodes {
		if item.node == leader {
			continue
		}
		if err := item.node.Stop(); err != nil {
			t.Fatal(err)
		}
		if err := item.store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := leader.Propose(raft.Command{Operation: "set", Key: "quorum-key", Value: []byte("value")}); !errors.Is(err, raft.ErrNoQuorum) {
		t.Fatalf("proposal without majority = %v; want ErrNoQuorum", err)
	}
	if _, exists, _ := nodes[leader.Status().ID].store.Get("quorum-key"); exists {
		t.Fatal("uncommitted proposal was applied on the leader")
	}
	if nodes[leader.Status().ID].node.Status().CommitIndex != 0 {
		t.Fatal("commit index advanced without a majority")
	}
	if err := leader.ReadBarrier(); !errors.Is(err, raft.ErrNoQuorum) {
		t.Fatalf("ReadBarrier without majority = %v; want ErrNoQuorum", err)
	}
	engine := executor.New(mustReplicatedStore(t, nodes[leader.Status().ID].store, leader))
	if _, err := engine.Records(executor.RecordRequest{Table: "t", Operation: "insert"}); !errors.Is(err, raft.ErrNoQuorum) {
		t.Fatalf("record editor without quorum: %v", err)
	}
	value := "requires a majority"
	for _, req := range []executor.NativeRequest{
		{Operation: "SET", Key: "minority", Value: &value},
		{Operation: "GET", Key: "minority"},
	} {
		if _, err := engine.ExecuteNative(req); !errors.Is(err, raft.ErrNoQuorum) {
			t.Fatalf("native %s without quorum: %v", req.Operation, err)
		}
	}

	for id, item := range nodes {
		if item.node == leader {
			continue
		}
		restarted := makeTestNode(t, id, addresses[id], filepath.Join(root, id), peersFor(id, addresses))
		nodes[id] = restarted
		if err := restarted.node.Start(); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, 4*time.Second, func() bool {
		if nodes[leader.Status().ID].node.Status().CommitIndex == 0 {
			return false
		}
		for _, item := range nodes {
			if _, exists, _ := item.store.Get("quorum-key"); !exists {
				return false
			}
		}
		return true
	})
	if err := leader.ReadBarrier(); err != nil {
		t.Fatalf("ReadBarrier after catch-up = %v", err)
	}
}

func mustReplicatedStore(t *testing.T, store *storage.PersistentStore, proposer *raft.Node) *storage.ReplicatedStore {
	t.Helper()
	replicated, err := storage.NewReplicated(store, proposer)
	if err != nil {
		t.Fatal(err)
	}
	return replicated
}

func peersFor(id string, addresses map[string]string) map[string]string {
	peers := make(map[string]string, len(addresses)-1)
	for peer, address := range addresses {
		if peer != id {
			peers[peer] = address
		}
	}
	return peers
}

func waitForLeader(t *testing.T, nodes map[string]testNode, timeout time.Duration) *raft.Node {
	t.Helper()
	var leader *raft.Node
	waitFor(t, timeout, func() bool {
		count := 0
		for _, item := range nodes {
			if item.node.Status().Role == raft.Leader {
				leader = item.node
				count++
			}
		}
		return count == 1
	})
	return leader
}

func anyFollower(nodes map[string]testNode, leader *raft.Node) *raft.Node {
	for _, item := range nodes {
		if item.node != leader {
			return item.node
		}
	}
	return nil
}

func TestOfflineFollowerInstallsSnapshotAndSuffix(t *testing.T) {
	addresses := freeRaftAddresses(t, "n1", "n2", "n3")
	root := t.TempDir()
	nodes := map[string]testNode{}
	t.Cleanup(func() {
		for _, item := range nodes {
			_ = item.node.Stop()
			_ = item.store.Close()
		}
	})
	start := func(id string) testNode {
		item := makeTestNode(t, id, addresses[id], filepath.Join(root, id), peersFor(id, addresses))
		nodes[id] = item
		if err := item.node.Start(); err != nil {
			t.Fatal(err)
		}
		return item
	}
	start("n1")
	start("n2")
	leader := waitForLeader(t, nodes, 5*time.Second)
	for i := 0; i < 11; i++ {
		if err := leader.Propose(raft.Command{Operation: "set", Key: "value", Value: []byte{byte(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	late := start("n3")
	waitFor(t, 5*time.Second, func() bool {
		v, ok, _ := late.store.Get("value")
		return late.node.Status().LastApplied == 11 && ok && len(v) == 1 && v[0] == 10
	})
	if _, err := os.Stat(filepath.Join(root, "n3", "raft.snapshot")); err != nil {
		t.Fatal(err)
	}
	if err := late.node.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := late.store.Close(); err != nil {
		t.Fatal(err)
	}
	late = start("n3")
	v, ok, err := late.store.Get("value")
	if err != nil || !ok || len(v) != 1 || v[0] != 10 || late.node.Status().LastApplied != 11 {
		t.Fatalf("restart: %v, %v, %v", v, ok, err)
	}
}

func TestStatementRejectsFormerTermAfterReelection(t *testing.T) {
	addresses := freeRaftAddresses(t, "a", "b")
	nodes := map[string]testNode{}
	for id, address := range addresses {
		item := makeTestNode(t, id, address, t.TempDir(), peersFor(id, addresses))
		nodes[id] = item
		defer item.store.Close()
		if err := item.node.Start(); err != nil {
			t.Fatal(err)
		}
		defer item.node.Stop()
	}
	leader := waitForLeader(t, nodes, 4*time.Second)
	item := nodes[leader.Status().ID]
	store := mustReplicatedStore(t, item.store, item.node)
	view, finish, err := store.BeginStatement()
	if err != nil {
		t.Fatal(err)
	}
	term := item.node.LeaderTerm()
	client, err := rpc.Dial("tcp", item.node.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var reply raft.AppendEntriesResponse
	if err := client.Call("Raft.AppendEntries", raft.AppendEntriesRequest{Term: term + 1, LeaderID: anyFollower(nodes, leader).Status().ID}, &reply); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 4*time.Second, func() bool { return nodes["a"].node.LeaderTerm() > term || nodes["b"].node.LeaderTerm() > term })
	newLeader := waitForLeader(t, nodes, 4*time.Second)
	if err := newLeader.ProposeInTerm(term, raft.Command{Operation: "noop"}); !errors.Is(err, raft.ErrNotLeader) {
		t.Fatalf("accepted expired term: %v", err)
	}
	if err := finish(); !errors.Is(err, raft.ErrNotLeader) {
		t.Fatalf("stale read finish: %v", err)
	}
	if err := view.Set("stale", []byte("wrong")); !errors.Is(err, raft.ErrNotLeader) {
		t.Fatalf("stale write: %v", err)
	}
	if _, found, err := store.Get("stale"); err != nil || found {
		t.Fatalf("stale write applied: %v, %v", found, err)
	}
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
