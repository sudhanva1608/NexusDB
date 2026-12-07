package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFiveNodeReleaseWorkload(t *testing.T) {
	if testing.Short() {
		t.Skip("five-process release validation")
	}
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
	for _, interval := range []int{0, 128} {
		t.Run(fmt.Sprint(interval), func(t *testing.T) {
			c, err := New(binary, dir, 5, interval)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			defer func() {
				if t.Failed() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					raw := releaseDiagnostics(c, ctx)
					t.Logf("member diagnostics: %s", raw)
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
			defer cancel()
			if err := c.WaitReady(ctx); err != nil {
				t.Fatal(err)
			}
			// Correctness/recovery gate, not a throughput target. Allow slower
			// instrumented and container-overlay filesystems to finish the budget.
			r, err := c.Benchmark(ctx, Workload{Kind: "concurrent", Clients: 4, Operations: 200, ReadPercent: 50, PayloadBytes: 64, Seconds: 120})
			if err != nil || r.Completed != 200 || r.Failures != 0 {
				t.Fatalf("workload: completed=%d failures=%d failure_counts=%v last=%s err=%v", r.Completed, r.Failures, r.FailureCounts, r.LastError, err)
			}
			raw := releaseDiagnostics(c, ctx)
			t.Logf("post-workload diagnostics: %s", raw)
			run, err := c.Scenario(ctx, "leader-crash")
			if err != nil || !run.MarkerVerified || run.InitialLeader == run.ServingLeader {
				t.Fatalf("recovery: %+v %v", run, err)
			}
		})
	}
}

func releaseDiagnostics(c *Cluster, ctx context.Context) []byte {
	rows := c.Diagnostics(ctx)
	for _, row := range rows {
		if row.View != nil {
			row.View.Events, row.View.Elections, row.View.Entries = nil, nil, nil
		}
	}
	raw, _ := json.Marshal(rows)
	return raw
}
