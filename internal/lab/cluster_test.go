package lab

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSupervisedClusterExperiments(t *testing.T) {
	dir := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	binary := filepath.Join(dir, "nexusdb"+suffix)
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"+suffix), "build", "-o", binary, "../../cmd/nexusdb")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, raw)
	}
	c, err := New(binary, dir, 3, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer func() {
		if !t.Failed() {
			return
		}
		diagnostic, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		state, _ := json.Marshal(c.State(diagnostic))
		t.Logf("failed trial state: %s", state)
		for id, member := range c.members {
			contents, err := os.ReadFile(filepath.Join(member.dir, "process.log"))
			t.Logf("%s process log (%v): %s", id, err, contents)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ready, err := c.await(ctx, func(s State) bool { return s.leader() != "" })
	if err != nil {
		t.Fatal(err)
	}
	leader := ready.leader()
	var follower string
	for _, m := range ready.Members {
		if m.ID != leader {
			follower = m.ID
			break
		}
	}
	if err := c.Apply(Action{Kind: "latency", Node: follower, Delay: 20}); err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(Action{Kind: "disconnect", Node: follower}); err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Members []struct {
			ID     string
			Online bool
		}
	}
	if err := c.request(ctx, leader, http.MethodGet, "/cluster", nil, &sample); err != nil {
		t.Fatal(err)
	}
	for _, m := range sample.Members {
		if m.ID == follower && m.Online {
			t.Fatal("disconnected follower still reachable")
		}
	}
	if err := c.Apply(Action{Kind: "restore-network"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"leader-crash", "leader-partition"} {
		r, err := c.Scenario(ctx, name)
		if err != nil || !r.MarkerVerified || r.InitialLeader == r.ServingLeader {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
	}
	r, err := c.Benchmark(ctx, Workload{Clients: 2, Operations: 20, ReadPercent: 50, PayloadBytes: 32, Seconds: 30, Kind: "mixed"})
	if err != nil || r.Completed != 20 || r.Failures != 0 || r.Reads.Count+r.Writes.Count != 20 || r.After == nil {
		t.Fatalf("benchmark: %+v %v", r, err)
	}
	r, err = c.Benchmark(ctx, Workload{Clients: 2, Operations: 40, ReadPercent: 50, PayloadBytes: 32, Seconds: 20, Kind: "failure-recovery"})
	if err != nil || r.Recovery == nil || !r.Recovery.MarkerVerified || r.Completed != 40 || r.ReplacementSuccesses == 0 {
		t.Fatalf("failure workload did not exercise the replacement leader: %+v %v", r, err)
	}
	if err := c.Apply(Action{Kind: "partition", Group: []string{"n1", "bogus"}}); err == nil {
		t.Fatal("unknown target accepted")
	}
}
