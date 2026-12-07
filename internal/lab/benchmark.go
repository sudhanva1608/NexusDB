package lab

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexusdb/nexusdb/internal/raft"
)

type Workload struct {
	Clients      int    `json:"clients"`
	Operations   int    `json:"operations"`
	ReadPercent  int    `json:"read_percent"`
	PayloadBytes int    `json:"payload_bytes"`
	Seconds      int    `json:"seconds"`
	Kind         string `json:"kind"`
}
type Distribution struct {
	Count  int     `json:"count"`
	MeanMS float64 `json:"mean_ms"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	P99    float64 `json:"p99_ms"`
}
type Benchmark struct {
	ID                   string            `json:"id"`
	At                   time.Time         `json:"at"`
	Workload             Workload          `json:"workload"`
	ClusterSize          int               `json:"cluster_size"`
	SnapshotEvery        int               `json:"snapshot_every"`
	Elapsed              float64           `json:"elapsed_seconds"`
	Completed            int               `json:"completed"`
	Failures             int               `json:"failures"`
	FailureCounts        map[string]int    `json:"failure_counts,omitempty"`
	ReplacementSuccesses int               `json:"replacement_leader_successes"`
	SuccessRate          float64           `json:"successful_ops_per_second"`
	Reads                Distribution      `json:"read_latency"`
	Writes               Distribution      `json:"write_latency"`
	Latency              Distribution      `json:"latency"`
	LastError            string            `json:"last_error,omitempty"`
	Recovery             *Scenario         `json:"recovery,omitempty"`
	Before               *raft.Performance `json:"before,omitempty"`
	After                *raft.Performance `json:"after,omitempty"`
}

func benchmarkFailureKind(err error) string {
	var response *responseError
	var network net.Error
	var request *url.Error
	switch {
	case errors.As(err, &response):
		return fmt.Sprintf("http_%d", response.statusCode)
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &request):
		return "transport"
	default:
		return "other"
	}
}

func distribution(values []float64) Distribution {
	if len(values) == 0 {
		return Distribution{}
	}
	sort.Float64s(values)
	var sum float64
	for _, v := range values {
		sum += v
	}
	q := func(p float64) float64 { return values[int(math.Ceil(p*float64(len(values))))-1] }
	return Distribution{Count: len(values), MeanMS: sum / float64(len(values)), P50: q(.5), P95: q(.95), P99: q(.99)}
}
func (c *Cluster) capture(ctx context.Context, leader string) *raft.Performance {
	var p raft.Performance
	if c.request(ctx, leader, "GET", "/performance?seconds=60", nil, &p) != nil {
		return nil
	}
	return &p
}
func (w Workload) validate() error {
	if w.Clients < 1 || w.Clients > 32 || w.Operations < 1 || w.Operations > 5000 || w.ReadPercent < 0 || w.ReadPercent > 100 || w.PayloadBytes < 1 || w.PayloadBytes > 4096 || w.Seconds < 1 || w.Seconds > 120 {
		return errors.New("clients 1–32, operations 1–5000, reads 0–100%, payload 1–4096 bytes and time 1–120 s required")
	}
	switch w.Kind {
	case "read-heavy", "write-heavy", "mixed", "concurrent", "failure-recovery":
	default:
		return errors.New("unknown workload")
	}
	if w.Kind == "read-heavy" && w.ReadPercent < 50 || w.Kind == "write-heavy" && w.ReadPercent > 50 {
		return errors.New("read percentage conflicts with workload")
	}
	return nil
}
func (c *Cluster) Benchmark(ctx context.Context, w Workload) (Benchmark, error) {
	var report Benchmark
	if err := w.validate(); err != nil {
		return report, err
	}
	if w.Kind == "failure-recovery" && len(c.members) < 3 {
		return report, errors.New("failure recovery requires at least three nodes")
	}
	id, err := token()
	if err != nil {
		return report, err
	}
	state := c.State(ctx)
	target := state.leader()
	if target == "" {
		return report, errors.New("leader unavailable")
	}
	prefix := "lab/bench/" + id + "/"
	payload := strings.Repeat("v", w.PayloadBytes)
	keys := min(32, w.Operations)
	for i := 0; i < keys; i++ {
		if _, err := c.kv(ctx, target, "SET", fmt.Sprintf("%s%d", prefix, i), payload); err != nil {
			return report, fmt.Errorf("seed workload: %w", err)
		}
	}
	report = Benchmark{ID: id, At: time.Now().UTC(), ClusterSize: len(c.members), SnapshotEvery: c.snapshotEvery, Workload: w, Before: c.capture(ctx, target)}
	var leader atomic.Value
	leader.Store(target)
	var next atomic.Int64
	type observation struct {
		read        bool
		ms          float64
		err         error
		replacement bool
	}
	entries := make([]observation, w.Operations)
	var wg sync.WaitGroup
	begin := time.Now()
	deadline := begin.Add(time.Duration(w.Seconds) * time.Second)
	var submitted atomic.Int64
	// The deadline limits new submissions. In-flight requests retain their HTTP timeout.
	var faultWG sync.WaitGroup
	var recovery Scenario
	var recoveryErr error
	var faultOnce sync.Once
	for j := 0; j < w.Clients; j++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) && ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= w.Operations {
					return
				}
				submitted.Add(1)
				if w.Kind == "failure-recovery" && i >= min(w.Operations/2, 10) {
					faultOnce.Do(func() {
						faultWG.Add(1)
						go func() {
							defer faultWG.Done()
							faultCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
							defer cancel()
							recovery, recoveryErr = c.Scenario(faultCtx, "leader-crash")
						}()
					})
				}
				read := (i*37)%100 < w.ReadPercent
				key := fmt.Sprintf("%s%d", prefix, i%keys)
				op := "SET"
				if read {
					op = "GET"
				}
				start := time.Now()
				serving := leader.Load().(string)
				result, e := c.kv(ctx, serving, op, key, payload)
				if e == nil && read && (len(result.Rows) != 1 || len(result.Rows[0]) != 2 || result.Rows[0][1] != payload) {
					e = errors.New("read verification failed")
				}
				entries[i] = observation{read: read, ms: float64(time.Since(start)) / float64(time.Millisecond), err: e, replacement: serving != target}
				if e != nil {
					discovery, cancel := context.WithDeadline(ctx, deadline)
					state, discoveryErr := c.await(discovery, func(state State) bool { return state.leader() != "" })
					cancel()
					if discoveryErr != nil {
						return
					}
					if node := state.leader(); node != "" {
						leader.Store(node)
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(30 * time.Millisecond):
					}
				}
			}
		}()
	}
	wg.Wait()
	report.Elapsed = time.Since(begin).Seconds()
	faultWG.Wait()
	if w.Kind == "failure-recovery" {
		if recoveryErr != nil {
			return report, fmt.Errorf("failure scenario: %w", recoveryErr)
		}
		if recovery.Name == "" {
			return report, errors.New("deadline expired before failure injection")
		}
		report.Recovery = &recovery
	}
	report.Completed = int(submitted.Load())
	var reads, writes, all []float64
	for _, e := range entries[:report.Completed] {
		if e.err != nil {
			report.Failures++
			if report.FailureCounts == nil {
				report.FailureCounts = make(map[string]int)
			}
			report.FailureCounts[benchmarkFailureKind(e.err)]++
			report.LastError = e.err.Error()
			continue
		}
		all = append(all, e.ms)
		if e.replacement {
			report.ReplacementSuccesses++
		}
		if e.read {
			reads = append(reads, e.ms)
		} else {
			writes = append(writes, e.ms)
		}
	}
	report.Reads, report.Writes, report.Latency = distribution(reads), distribution(writes), distribution(all)
	report.SuccessRate = float64(len(all)) / report.Elapsed
	report.After = c.capture(ctx, c.State(ctx).leader())
	return report, ctx.Err()
}
