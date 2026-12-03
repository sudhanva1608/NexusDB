package metrics

import (
	"errors"
	"os"
	"path/filepath"
	runtimemetrics "runtime/metrics"
	"sync"
	"time"
)

type Report struct {
	Node       string    `json:"node"`
	At         time.Time `json:"at"`
	Window     Window    `json:"window"`
	HeapBytes  uint64    `json:"heap_bytes"`
	DiskBytes  *int64    `json:"disk_bytes"`
	CPU        *float64  `json:"cpu_percent"`
	Keys       int       `json:"keys"`
	RecoveryMS float64   `json:"startup_recovery_ms"`
	ElectionMS *float64  `json:"last_election_ms"`
}

type Sampler struct {
	Meter     *Meter
	Node, Dir string
	Keys      func() int
	Recovery  time.Duration
	mu        sync.Mutex
	prevAt    time.Time
	prevCPU   time.Duration
	hasCPU    bool
	cpu       *float64
}

func NewSampler(node, dir string, keys func() int, start time.Time) *Sampler {
	cpu, ok := processCPU()
	return &Sampler{Meter: New(start), Node: node, Dir: dir, Keys: keys, prevAt: time.Now(), prevCPU: cpu, hasCPU: ok}
}

func databaseBytes(dir string) *int64 {
	var size int64
	for _, name := range []string{"nexus.wal", "raft.log", "raft.state", "raft.snapshot"} {
		file, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !file.Mode().IsRegular() {
			return nil
		}
		size += file.Size()
	}
	return &size
}

func (s *Sampler) Sample(seconds int) Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if delta := now.Sub(s.prevAt); delta >= time.Second {
		cpu, ok := processCPU()
		s.cpu = nil
		if ok && s.hasCPU && cpu >= s.prevCPU {
			v := 100 * float64(cpu-s.prevCPU) / float64(delta)
			s.cpu = &v
		}
		s.prevAt, s.prevCPU, s.hasCPU = now, cpu, ok
	}
	samples := []runtimemetrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	runtimemetrics.Read(samples)
	return Report{Node: s.Node, At: now.UTC(), Window: s.Meter.Window(now, seconds), CPU: s.cpu, HeapBytes: samples[0].Value.Uint64(), DiskBytes: databaseBytes(s.Dir), Keys: s.Keys(), RecoveryMS: float64(s.Recovery) / float64(time.Millisecond)}
}
