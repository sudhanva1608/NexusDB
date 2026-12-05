package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nexusdb/nexusdb/internal/lab"
)

func TestFilteredMatrixCounts(t *testing.T) {
	for nodes, want := range map[int]int{0: 84, 1: 24, 3: 30, 5: 30} {
		sizes, err := clusterSizes(nodes)
		if err != nil || expectedTrials(sizes, 3) != want {
			t.Fatalf("nodes=%d: sizes=%v err=%v", nodes, sizes, err)
		}
		if nodes != 0 && (len(sizes) != 1 || sizes[0] != nodes) {
			t.Fatalf("filter selected other clusters: %v", sizes)
		}
	}
	for _, nodes := range []int{-1, 2, 4, 6} {
		if _, err := clusterSizes(nodes); err == nil {
			t.Fatalf("unsupported size %d accepted", nodes)
		}
	}
}

func TestExecuteCapturesEvidenceBeforeShutdown(t *testing.T) {
	if testing.Short() {
		t.Skip("real process diagnostics")
	}
	dir := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	binary := filepath.Join(dir, "nexusdb"+suffix)
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"+suffix), "build", "-o", binary, "../nexusdb")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	report, evidence, err := execute(ctx, binary, dir, 1, 0, 2, 5, lab.Workload{Kind: "mixed", Clients: 1, ReadPercent: 50})
	if err != nil || report.Completed != 2 || report.Failures != 0 {
		t.Fatalf("workload: %+v %v", report, err)
	}
	if evidence.At.IsZero() || evidence.Error != "" || len(evidence.Members) != 1 || evidence.Members[0].View == nil || evidence.Members[0].View.Status.ID != "n1" {
		t.Fatalf("missing live diagnostic: %+v", evidence)
	}
	// An expired workload context must not suppress the post-trial sample.
	expired, stop := context.WithCancel(context.Background())
	stop()
	_, evidence, err = execute(expired, binary, dir, 1, 0, 2, 5, lab.Workload{Kind: "mixed", Clients: 1, ReadPercent: 50})
	if err == nil || evidence.Error != err.Error() || evidence.At.IsZero() || len(evidence.Members) != 1 {
		t.Fatalf("missing failed-trial evidence: %+v %v", evidence, err)
	}
	if strings.Contains(evidence.Members[0].Error, "context canceled") {
		t.Fatalf("diagnostics reused expired workload context: %+v", evidence)
	}
	path := filepath.Join(dir, "failed-diagnostics.json")
	if err := save(path, evidence); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reopened trialEvidence
	if err := json.Unmarshal(data, &reopened); err != nil || reopened.Error != evidence.Error || len(reopened.Members) != 1 {
		t.Fatalf("evidence did not survive reopening: %+v %v", reopened, err)
	}
	if err := save(path, trialEvidence{}); err == nil {
		t.Fatal("existing evidence overwritten")
	}
}

func TestCheckpointPreservesInterruptedRunAndReplacesProgress(t *testing.T) {
	directory := t.TempDir()
	record := manifest{Status: "running", Expected: 84, NodeSHA256: "binary-hash", Active: "r1-n3-s0-mixed"}
	if err := checkpoint(directory, record); err != nil {
		t.Fatal(err)
	}
	// Only the last durable checkpoint is available after abrupt termination.
	read := func() manifest {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(directory, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		var saved manifest
		if err := json.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	if saved := read(); saved.Active != record.Active || saved.Finished != nil || saved.Status != "running" || saved.NodeSHA256 != record.NodeSHA256 || saved.Expected != 84 {
		t.Fatalf("interrupted run lost provenance: %+v", saved)
	}
	record.Active = ""
	record.Errors = []string{"r1-n3-s0-mixed: setup failed"}
	if err := checkpoint(directory, record); err != nil {
		t.Fatal(err)
	}
	if saved := read(); saved.Active != "" || len(saved.Errors) != 1 {
		t.Fatalf("outcome not persisted: %+v", saved)
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 1 {
		t.Fatalf("temporary files remain: %v %v", files, err)
	}
}

func TestCheckpointReportsReplacementFailure(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "manifest.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkpoint(directory, manifest{Status: "running"}); err == nil {
		t.Fatal("replacement failure hidden")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("existing target changed: %v", err)
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 1 {
		t.Fatalf("temporary files remain: %v %v", files, err)
	}
}
