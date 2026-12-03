package api

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nexusdb/nexusdb/internal/executor"
	"github.com/nexusdb/nexusdb/internal/metrics"
	"github.com/nexusdb/nexusdb/internal/raft"
	"github.com/nexusdb/nexusdb/internal/storage"
)

func TestPerformanceMeasuresWorkload(t *testing.T) {
	store := storage.New()
	sampler := metrics.NewSampler("test", t.TempDir(), store.Len, time.Now())
	selected := make(chan int, 1)
	server := httptest.NewServer(New(executor.New(store), Options{Meter: sampler.Meter, LocalMeasurement: sampler.Sample, Performance: func(s int) raft.Performance { selected <- s; return raft.Performance{} }}).Handler())
	defer server.Close()
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "/schema", "", 200}, {"GET", "/performance?seconds=3", "", 400}, {"POST", "/performance", "", 405}, {"GET", "/performance?seconds=900", "", 200},
		{"POST", "/query", `{"query":"-- comment\nSHOW TABLES"}`, 200},
		{"POST", "/kv", `{"operation":"SET","key":"a","value":"1"}`, 200},
		{"POST", "/records", `{"operation":"list","table":"missing"}`, 400},
	} {
		r := request(t, tc.method, server.URL+tc.path, []byte(tc.body), map[string]string{"Content-Type": "application/json"})
		if r.StatusCode != tc.code {
			t.Fatalf("%s %s: %d", tc.method, tc.path, r.StatusCode)
		}
	}
	if <-selected != 900 {
		t.Fatal("wrong window")
	}
	r := request(t, "GET", server.URL+"/metrics", nil, nil)
	raw, err := io.ReadAll(r.Body)
	if err != nil || !strings.Contains(string(raw), "nexusdb_stored_keys 1\n") || !strings.Contains(string(raw), "nexusdb_request_latency_p95_upper_seconds ") {
		t.Fatalf("scrape: %s %v", raw, err)
	}
	want := metrics.Counts{Requests: 3, SQL: 1, Reads: 2, Writes: 1, Errors: 1}
	if got := sampler.Sample(60).Window.Counts; got != want {
		t.Fatalf("counts %+v, want %+v", got, want)
	}
}
