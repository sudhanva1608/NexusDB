package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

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
