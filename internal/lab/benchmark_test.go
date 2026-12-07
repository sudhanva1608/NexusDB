package lab

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type benchmarkTransport func(*http.Request) (*http.Response, error)

func (f benchmarkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestBenchmarkCountsRequestFailures(t *testing.T) {
	reads := 0
	client := &http.Client{Transport: benchmarkTransport(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, `{}`
		switch req.URL.Path {
		case "/status":
			body = `{"node_id":"n1","raft_role":"leader","raft_term":1}`
		case "/kv":
			var command struct{ Operation string }
			defer req.Body.Close()
			if err := json.NewDecoder(req.Body).Decode(&command); err != nil {
				return nil, err
			}
			if command.Operation == "GET" {
				reads++
				if reads == 3 {
					return nil, context.DeadlineExceeded
				}
				status, body = http.StatusServiceUnavailable, `{"error":"quorum unavailable"}`
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	cluster := &Cluster{
		members: map[string]*member{"n1": {id: "n1", http: "127.0.0.1:1", done: make(chan struct{})}},
		client:  client,
	}
	report, err := cluster.Benchmark(context.Background(), Workload{
		Kind: "read-heavy", Clients: 1, Operations: 3, ReadPercent: 100, PayloadBytes: 1, Seconds: 5,
	})
	if err != nil || report.Completed != 3 || report.Failures != 3 {
		t.Fatalf("benchmark = %+v, %v", report, err)
	}
	if len(report.FailureCounts) != 2 || report.FailureCounts["http_503"] != 2 || report.FailureCounts["timeout"] != 1 {
		t.Fatalf("failure counts = %v", report.FailureCounts)
	}
	if !strings.Contains(report.LastError, context.DeadlineExceeded.Error()) {
		t.Fatalf("last error = %q", report.LastError)
	}
}
