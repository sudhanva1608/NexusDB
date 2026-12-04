package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nexusdb/nexusdb/internal/executor"
	"github.com/nexusdb/nexusdb/internal/raft"
	"github.com/nexusdb/nexusdb/internal/storage"
)

type writeErrorStore struct {
	*storage.Store
	err error
}

func (s writeErrorStore) Set(string, []byte) error { return s.err }
func (s writeErrorStore) ReadBarrier() error       { return s.err }

func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	service := New(executor.New(storage.New()), Options{NodeID: "test-node", ListenAddress: "127.0.0.1:0", DataDir: t.TempDir(), AllowedOrigins: []string{"http://localhost:5173"}})
	server := httptest.NewServer(service.Handler())
	t.Cleanup(server.Close)
	return server
}

func request(t *testing.T, method, url string, body []byte, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func postQuery(t *testing.T, base, query string) *http.Response {
	t.Helper()
	body, _ := json.Marshal(QueryRequest{Query: query})
	return request(t, http.MethodPost, base+"/query", body, map[string]string{"Content-Type": "application/json"})
}

func TestAPIQuerySchemaHistoryAndMetrics(t *testing.T) {
	server := testServer(t)
	if resp := request(t, http.MethodGet, server.URL+"/health", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	if resp := postQuery(t, server.URL, "CREATE TABLE t (id INT PRIMARY KEY, value TEXT)"); resp.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d", resp.StatusCode)
	}
	if resp := postQuery(t, server.URL, "INSERT INTO t VALUES (1, 'one')"); resp.StatusCode != http.StatusOK {
		t.Fatalf("insert status = %d", resp.StatusCode)
	}
	resp := request(t, http.MethodGet, server.URL+"/schema/t", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("describe status = %d", resp.StatusCode)
	}
	var described executor.Result
	if err := json.NewDecoder(resp.Body).Decode(&described); err != nil {
		t.Fatal(err)
	}
	if len(described.Rows) != 2 {
		t.Fatalf("describe returned %d rows", len(described.Rows))
	}
	resp = postQuery(t, server.URL, "SELECT * FROM t")
	var result executor.Result
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("query rows = %d", len(result.Rows))
	}
	resp = request(t, http.MethodGet, server.URL+"/history", nil, nil)
	var history struct {
		Queries []QueryRecord `json:"queries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&history); err != nil {
		t.Fatal(err)
	}
	if len(history.Queries) != 3 {
		t.Fatalf("history entries = %d, want 3", len(history.Queries))
	}
	resp = request(t, http.MethodGet, server.URL+"/events", nil, nil)
	var events struct {
		Events []Event `json:"events"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		t.Fatal(err)
	}
	if len(events.Events) != 3 {
		t.Fatalf("events = %d, want 3", len(events.Events))
	}
	resp = request(t, http.MethodGet, server.URL+"/metrics", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d", resp.StatusCode)
	}
}

func TestNativeRejectsForeignBrowserMutation(t *testing.T) {
	server := testServer(t)
	body := []byte(`{"operation":"SET","key":"csrf","value":"x"}`)
	response := request(t, "POST", server.URL+"/kv", body, map[string]string{"Origin": "http://untrusted.invalid", "Content-Type": "text/plain"})
	if response.StatusCode != http.StatusForbidden {
		t.Fatal(response.Status)
	}
	resp := request(t, "POST", server.URL+"/kv", []byte(`{"operation":"EXISTS","key":"csrf"}`), nil)
	var result executor.Result
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Rows[0][0] != false {
		t.Fatalf("foreign mutation applied: %v", result)
	}
}

func TestAPIRejectsMalformedQueriesMethodsAndLargeBodies(t *testing.T) {
	server := testServer(t)
	if resp := postQuery(t, server.URL, "SELECT * FROM missing"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid query status = %d", resp.StatusCode)
	}
	if resp := request(t, http.MethodGet, server.URL+"/query", nil, nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("method status = %d", resp.StatusCode)
	}
	if resp := request(t, http.MethodPost, server.URL+"/query", []byte(`{"query":"SELECT * FROM t","extra":true}`), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d", resp.StatusCode)
	}
	large := []byte(`{"query":"` + strings.Repeat("x", maxQueryBytes) + `"}`)
	if resp := request(t, http.MethodPost, server.URL+"/query", large, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("large body status = %d", resp.StatusCode)
	}
}

func TestAPIConcurrentQueries(t *testing.T) {
	server := testServer(t)
	if resp := postQuery(t, server.URL, "CREATE TABLE concurrent (id INT PRIMARY KEY, value TEXT)"); resp.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d", resp.StatusCode)
	}
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp := postQuery(t, server.URL, fmt.Sprintf("INSERT INTO concurrent VALUES (%d, 'v')", i))
			if resp.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("insert %d returned HTTP %d", i, resp.StatusCode)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	resp := postQuery(t, server.URL, "SELECT COUNT(*) FROM concurrent")
	var result executor.Result
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || result.Rows[0][0] != float64(n) {
		t.Fatalf("count response = %#v, status %d", result, resp.StatusCode)
	}
}

func TestCORSAllowlist(t *testing.T) {
	server := testServer(t)
	allowed := request(t, http.MethodGet, server.URL+"/health", nil, map[string]string{"Origin": "http://localhost:5173"})
	if allowed.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("allowed origin header = %q", allowed.Header.Get("Access-Control-Allow-Origin"))
	}
	denied := request(t, http.MethodOptions, server.URL+"/query", nil, map[string]string{"Origin": "https://untrusted.example"})
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("untrusted preflight status = %d", denied.StatusCode)
	}
}

func TestReadinessAndStatusExposeLocalConsensusFault(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state ConsensusStatus
		want  int
	}{
		{"electing", ConsensusStatus{Role: "candidate"}, 503},
		{"unknown leader", ConsensusStatus{Role: "follower"}, 503},
		{"leader", ConsensusStatus{Role: "leader", LeaderID: "n1"}, 200},
		{"follower", ConsensusStatus{Role: "follower", LeaderID: "n2"}, 200},
		{"faulted", ConsensusStatus{Role: "follower", LastError: "storage failure; restart required"}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(executor.New(storage.New()), Options{Consensus: func() ConsensusStatus { return tc.state }})
			ready := httptest.NewRecorder()
			s.Handler().ServeHTTP(ready, httptest.NewRequest("GET", "/ready", nil))
			if ready.Code != tc.want {
				t.Fatalf("ready=%d want=%d", ready.Code, tc.want)
			}
			status := httptest.NewRecorder()
			s.Handler().ServeHTTP(status, httptest.NewRequest("GET", "/status", nil))
			var got Status
			if err := json.Unmarshal(status.Body.Bytes(), &got); err != nil || got.LastError != tc.state.LastError {
				t.Fatalf("status fault=%q err=%v", got.LastError, err)
			}
		})
	}
}

func TestStatusUsesLiveConsensusProvider(t *testing.T) {
	service := New(executor.New(storage.New()), Options{NodeID: "n1", Consensus: func() ConsensusStatus {
		return ConsensusStatus{Role: "leader", Term: 9, VotedFor: "n1", LeaderID: "n1", PeerCount: 2, CommitIndex: 17, LastLogIndex: 18, LastApplied: 16}
	}})
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	resp := request(t, http.MethodGet, server.URL+"/status", nil, nil)
	var status Status
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if status.RaftRole != "leader" || status.RaftTerm != 9 || status.RaftLeaderID != "n1" || status.RaftPeerCount != 2 || status.RaftCommitIndex != 17 || status.RaftLastLogIndex != 18 || status.RaftLastApplied != 16 {
		t.Fatalf("status = %#v", status)
	}
}

func TestQueryMapsConsensusWriteErrorsToRetryableStatuses(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want int
	}{
		{name: "not leader", err: raft.ErrNotLeader, want: http.StatusConflict},
		{name: "no quorum", err: raft.ErrNoQuorum, want: http.StatusServiceUnavailable},
		{name: "storage fault", err: fmt.Errorf("apply: %w", raft.ErrStorageFault), want: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := executor.New(writeErrorStore{Store: storage.New(), err: test.err})
			server := httptest.NewServer(New(engine, Options{}).Handler())
			defer server.Close()
			resp := postQuery(t, server.URL, "CREATE TABLE t (id INT PRIMARY KEY)")
			if resp.StatusCode != test.want {
				t.Fatalf("query status = %d, want %d", resp.StatusCode, test.want)
			}
		})
	}
}

func TestReadEndpointsMapConsensusBarrierErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want int
	}{
		{name: "not leader", err: raft.ErrNotLeader, want: http.StatusConflict},
		{name: "no quorum", err: raft.ErrNoQuorum, want: http.StatusServiceUnavailable},
		{name: "storage fault", err: fmt.Errorf("apply: %w", raft.ErrStorageFault), want: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := executor.New(writeErrorStore{Store: storage.New(), err: test.err})
			server := httptest.NewServer(New(engine, Options{}).Handler())
			defer server.Close()
			resp := request(t, http.MethodGet, server.URL+"/schema", nil, nil)
			if resp.StatusCode != test.want {
				t.Fatalf("schema status = %d, want %d", resp.StatusCode, test.want)
			}
		})
	}
}
