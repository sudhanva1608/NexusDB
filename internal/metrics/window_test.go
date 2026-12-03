package metrics

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestWindowClassificationAndRetention(t *testing.T) {
	start := time.Unix(101, 0)
	meter := New(start)
	now := start.Add(6 * time.Second)
	meter.Observe(start, "SHOW", true, time.Millisecond, false)
	meter.Observe(now, "SET", false, 34*time.Second, true)
	meter.Observe(now, "INVALID", true, 2*time.Millisecond, true)
	w := meter.Window(now, 60)
	if w.Counts != (Counts{Requests: 3, SQL: 2, Reads: 1, Writes: 1, Errors: 2}) || w.Seconds != 6 || len(w.Points) != 2 || w.Points[0].Seconds != 4 || w.Points[1].Requests != 2 {
		t.Fatalf("window = %+v", w)
	}
	if *w.P50 != 2 || *w.P95 != 34000 || *w.P99 != 34000 || *w.ReadMS != 1 || *w.WriteMS != 34000 {
		t.Fatal("wrong distribution")
	}
	if w := meter.Window(now.Add(time.Minute), 60); w.Requests != 0 || w.P50 != nil || w.ReadMS != nil {
		t.Fatal(w)
	}
	if w := meter.Window(now.Add(time.Minute), 300); w.Requests != 3 {
		t.Fatal(w)
	}
	newer := now.Add(time.Duration(retention) * Width)
	meter.Observe(newer, "GET", false, time.Microsecond, false)
	meter.Observe(now, "SET", false, time.Millisecond, true)
	if w := meter.Window(newer, 900); w.Requests != 1 || w.Reads != 1 {
		t.Fatal(w)
	}
}

func TestConcurrentSamples(t *testing.T) {
	now := time.Now()
	m := New(now)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				m.Observe(now, "GET", false, time.Microsecond, false)
				m.Window(now, 60)
			}
		}()
	}
	wg.Wait()
	if w := m.Window(now, 60); w.Requests != 1200 || w.Reads != 1200 {
		t.Fatal(w)
	}
}

func TestResourceSample(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"nexus.wal", "raft.log", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewSampler("n1", dir, func() int { return 12 }, time.Now())
	s.Recovery = 1250 * time.Microsecond
	r := s.Sample(60)
	if r.DiskBytes == nil || *r.DiskBytes != 6 || r.Keys != 12 || r.RecoveryMS != 1.25 || r.HeapBytes == 0 {
		t.Fatal(r)
	}
	if err := os.Mkdir(filepath.Join(dir, "raft.state"), 0700); err != nil {
		t.Fatal(err)
	}
	if r := s.Sample(60); r.DiskBytes != nil {
		t.Fatal("invalid file reported as available")
	}
}
