// Package metrics measures completed requests at the node that handled them.
package metrics

import (
	"math"
	"sort"
	"sync"
	"time"
)

const Width = 5 * time.Second
const retention = int(15*time.Minute/Width) + 1

// Upper bounds in microseconds. The final bucket uses the observed maximum.
var bounds = [...]int64{10, 25, 50, 100, 250, 500, 1000, 2000, 4000, 8000, 16000, 32000, 64000, 128000, 256000, 512000, 1000000, 2000000, 4000000, 8000000, 16000000, 32000000}

type Counts struct {
	Requests uint64 `json:"requests"`
	SQL      uint64 `json:"sql"`
	Reads    uint64 `json:"reads"`
	Writes   uint64 `json:"writes"`
	Errors   uint64 `json:"errors"`
}

type bucket struct {
	Counts
	slot                int64
	readTime, writeTime time.Duration
	latencies           [len(bounds) + 1]uint64
	maxUS               int64
}

type Meter struct {
	mu      sync.Mutex
	start   time.Time
	buckets [retention]bucket
}

func New(start time.Time) *Meter { return &Meter{start: start} }

func (m *Meter) Observe(now time.Time, operation string, sql bool, duration time.Duration, failed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	slot := now.UnixNano() / int64(Width)
	b := &m.buckets[slot%int64(retention)]
	if b.slot > slot {
		return // A delayed observation must not evict a newer bucket.
	}
	if b.slot != slot {
		*b = bucket{slot: slot}
	}
	b.Requests++
	if sql {
		b.SQL++
	}
	if failed {
		b.Errors++
	}
	switch operation {
	case "SELECT", "SHOW", "DESCRIBE", "GET", "EXISTS", "KEYS", "LIST":
		b.Reads++
		b.readTime += duration
	case "CREATE", "DROP", "INSERT", "UPDATE", "DELETE", "SET":
		b.Writes++
		b.writeTime += duration
	}
	us := (duration.Nanoseconds() + 999) / 1000
	i := sort.Search(len(bounds), func(i int) bool { return bounds[i] >= us })
	b.latencies[i]++
	b.maxUS = max(b.maxUS, us)
}

type Point struct {
	At      time.Time `json:"at"`
	Seconds float64   `json:"seconds"`
	Counts
}
type Window struct {
	Counts
	Seconds float64  `json:"observed_seconds"`
	Points  []Point  `json:"points"`
	ReadMS  *float64 `json:"mean_read_ms"`
	WriteMS *float64 `json:"mean_write_ms"`
	P50     *float64 `json:"p50_ms"`
	P95     *float64 `json:"p95_ms"`
	P99     *float64 `json:"p99_ms"`
}

// Include the current partial UTC bucket and the preceding N-1 buckets.
// Restrict the denominator to the part of the window the process observed.
func (m *Meter) Window(now time.Time, seconds int) Window {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := max(1, min(retention-1, seconds/int(Width/time.Second)))
	last := now.UnixNano() / int64(Width)
	first := max(last-int64(n)+1, m.start.UnixNano()/int64(Width))
	w := Window{Points: make([]Point, 0, n)}
	var reads, writes time.Duration
	var hist [len(bounds) + 1]uint64
	var maxUS int64
	for slot := first; slot <= last; slot++ {
		at := time.Unix(0, slot*int64(Width)).UTC()
		start, end := at, at.Add(Width)
		if start.Before(m.start) {
			start = m.start
		}
		if end.After(now) {
			end = now
		}
		point := Point{At: at, Seconds: max(0, end.Sub(start).Seconds())}
		b := &m.buckets[slot%int64(retention)]
		if b.slot == slot {
			point.Counts = b.Counts
			w.Requests += b.Requests
			w.SQL += b.SQL
			w.Reads += b.Reads
			w.Writes += b.Writes
			w.Errors += b.Errors
			reads += b.readTime
			writes += b.writeTime
			maxUS = max(maxUS, b.maxUS)
			for i, count := range b.latencies {
				hist[i] += count
			}
		}
		w.Points = append(w.Points, point)
		w.Seconds += point.Seconds
	}
	mean := func(total time.Duration, count uint64) *float64 {
		if count == 0 {
			return nil
		}
		value := float64(total) / float64(time.Millisecond) / float64(count)
		return &value
	}
	w.ReadMS = mean(reads, w.Reads)
	w.WriteMS = mean(writes, w.Writes)
	quantile := func(q float64) *float64 {
		if w.Requests == 0 {
			return nil
		}
		rank := uint64(math.Ceil(float64(w.Requests) * q))
		var seen uint64
		for i, count := range hist {
			seen += count
			if seen >= rank {
				upper := maxUS
				if i < len(bounds) {
					upper = min(upper, bounds[i])
				}
				value := float64(upper) / 1000
				return &value
			}
		}
		return nil
	}
	w.P50 = quantile(.5)
	w.P95 = quantile(.95)
	w.P99 = quantile(.99)
	return w
}
