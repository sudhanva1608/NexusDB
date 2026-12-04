// Package api exposes the local query engine and operational state over HTTP.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexusdb/nexusdb/internal/executor"
	"github.com/nexusdb/nexusdb/internal/metrics"
	"github.com/nexusdb/nexusdb/internal/raft"
)

const maxQueryBytes = 1 << 20
const historyLimit = 500

type Options struct {
	Logs             func(string) (raft.MemberLogs, error)
	RecordRequest    func(string, time.Duration, int)
	LocalMeasurement func(int) metrics.Report
	Meter            *metrics.Meter
	Performance      func(int) raft.Performance
	Diagnostics      func(string) (raft.Diagnostics, error)
	Cluster          func() raft.ClusterView
	NodeID           string
	ListenAddress    string
	DataDir          string
	AllowedOrigins   []string
	Consensus        func() ConsensusStatus
}

type ConsensusStatus struct {
	LastError    string `json:"last_error,omitempty"`
	Role         string `json:"raft_role"`
	Term         uint64 `json:"raft_term"`
	VotedFor     string `json:"raft_voted_for,omitempty"`
	LeaderID     string `json:"raft_leader_id,omitempty"`
	PeerCount    int    `json:"raft_peer_count"`
	CommitIndex  uint64 `json:"raft_commit_index"`
	LastLogIndex uint64 `json:"raft_last_log_index"`
	LastApplied  uint64 `json:"raft_last_applied"`
}

type Server struct {
	streams       chan struct{}
	engine        *executor.Executor
	options       Options
	mux           sync.RWMutex
	history       []QueryRecord
	events        []Event
	queries       atomic.Uint64
	errors        atomic.Uint64
	durationNanos atomic.Uint64
}

type QueryRequest struct {
	Query string `json:"query"`
}

type QueryRecord struct {
	At           time.Time     `json:"at"`
	Query        string        `json:"query"`
	Duration     time.Duration `json:"duration_ns"`
	RowsAffected int           `json:"rows_affected"`
	Error        string        `json:"error,omitempty"`
}

type Event struct {
	At      time.Time `json:"at"`
	Type    string    `json:"type"`
	Message string    `json:"message"`
}

type Status struct {
	LastError        string `json:"last_error,omitempty"`
	NodeID           string `json:"node_id"`
	State            string `json:"state"`
	ListenAddress    string `json:"listen_address"`
	DataDir          string `json:"data_dir"`
	Consensus        string `json:"consensus"`
	RaftRole         string `json:"raft_role,omitempty"`
	RaftTerm         uint64 `json:"raft_term,omitempty"`
	RaftVotedFor     string `json:"raft_voted_for,omitempty"`
	RaftLeaderID     string `json:"raft_leader_id,omitempty"`
	RaftPeerCount    int    `json:"raft_peer_count,omitempty"`
	RaftCommitIndex  uint64 `json:"raft_commit_index"`
	RaftLastLogIndex uint64 `json:"raft_last_log_index"`
	RaftLastApplied  uint64 `json:"raft_last_applied"`
}

func New(engine *executor.Executor, options Options) *Server {
	if options.NodeID == "" {
		options.NodeID = "node1"
	}
	if options.ListenAddress == "" {
		options.ListenAddress = "127.0.0.1:8080"
	}
	return &Server{engine: engine, options: options, streams: make(chan struct{}, 8), history: make([]QueryRecord, 0), events: make([]Event, 0)}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.health)
	mux.HandleFunc("/ready", s.ready)
	mux.HandleFunc("/query", s.query)
	mux.HandleFunc("/kv", s.native)
	mux.HandleFunc("/records", s.records)
	mux.HandleFunc("/schema", s.schema)
	mux.HandleFunc("/schema/", s.schema)
	mux.HandleFunc("/status", s.status)
	mux.HandleFunc("/cluster", s.cluster)
	mux.HandleFunc("/raft", s.raftDiagnostics)
	mux.HandleFunc("/cluster/stream", s.clusterStream)
	mux.HandleFunc("/logs", s.memberLogs)
	mux.HandleFunc("/history", s.queryHistory)
	mux.HandleFunc("/events", s.eventLog)
	mux.HandleFunc("/metrics", s.metrics)
	mux.HandleFunc("/performance", s.performance)
	return s.cors(mux)
}

func (s *Server) cluster(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if s.options.Cluster == nil {
		writeError(w, http.StatusServiceUnavailable, "cluster inspection unavailable")
		return
	}
	writeJSON(w, http.StatusOK, s.options.Cluster())
}

func (s *Server) memberLogs(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if s.options.Logs == nil {
		writeError(w, http.StatusServiceUnavailable, "member logs unavailable")
		return
	}
	view, err := s.options.Logs(r.URL.Query().Get("node"))
	if errors.Is(err, raft.ErrUnknownMember) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) raftDiagnostics(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if s.options.Diagnostics == nil {
		writeError(w, http.StatusServiceUnavailable, "Raft inspection unavailable")
		return
	}
	view, err := s.options.Diagnostics(r.URL.Query().Get("node"))
	if errors.Is(err, raft.ErrUnknownMember) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) HTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.options.ListenAddress,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) query(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodPost) {
		return
	}
	var request QueryRequest
	if !decodeBody(w, r, &request) {
		return
	}
	request.Query = strings.TrimSpace(request.Query)
	if request.Query == "" {
		writeError(w, http.StatusBadRequest, "query must not be empty")
		return
	}
	started := time.Now()
	result, err := s.engine.Execute(request.Query)
	s.recordResponse(w, request.Query, operationName(request.Query), true, started, result, err)
}

func decodeBody(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxQueryBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid query request: %v", err))
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request body must contain one JSON object")
		return false
	}
	return true
}

func (s *Server) native(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodPost) {
		return
	}
	var request executor.NativeRequest
	if !decodeBody(w, r, &request) {
		return
	}
	started := time.Now()
	result, err := s.engine.ExecuteNative(request)
	s.recordResponse(w, "KV "+strings.ToUpper(request.Operation)+" "+request.Key, strings.ToUpper(request.Operation), false, started, result, err)
}

func (s *Server) records(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodPost) {
		return
	}
	var req executor.RecordRequest
	if !decodeBody(w, r, &req) {
		return
	}
	start := time.Now()
	page, err := s.engine.Records(req)
	s.observe(strings.ToUpper(req.Operation), false, time.Since(start), err)
	if err != nil {
		writeError(w, queryErrorStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) observe(operation string, sql bool, duration time.Duration, err error) {
	if m := s.options.Meter; m != nil {
		m.Observe(time.Now(), operation, sql, duration, err != nil)
	}
	if record := s.options.RecordRequest; record != nil {
		code := http.StatusOK
		if err != nil {
			code = queryErrorStatus(err)
		}
		switch operation {
		case "SELECT", "SHOW", "DESCRIBE", "GET", "EXISTS", "KEYS", "LIST", "CREATE", "DROP", "INSERT", "UPDATE", "DELETE", "SET":
		default:
			operation = "UNKNOWN"
		}
		record(operation, duration, code)
	}
}

func (s *Server) recordResponse(w http.ResponseWriter, label, operation string, sql bool, started time.Time, result executor.Result, err error) {
	duration := time.Since(started)
	s.observe(operation, sql, duration, err)
	s.queries.Add(1)
	s.durationNanos.Add(uint64(duration))
	record := QueryRecord{At: time.Now().UTC(), Query: label, Duration: duration, RowsAffected: result.RowsAffected}
	if err != nil {
		s.errors.Add(1)
		record.Error = err.Error()
		s.appendHistory(record, Event{At: record.At, Type: "query.error", Message: err.Error()})
		writeError(w, queryErrorStatus(err), err.Error())
		return
	}
	s.appendHistory(record, Event{At: record.At, Type: "query.completed", Message: fmt.Sprintf("query completed in %s", duration)})
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) schema(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	var query string
	path := strings.TrimPrefix(r.URL.Path, "/schema")
	if path == "" || path == "/" {
		query = "SHOW TABLES"
	} else {
		query = "DESCRIBE " + strings.TrimPrefix(path, "/")
	}
	result, err := s.engine.Execute(query)
	if err != nil {
		writeError(w, queryErrorStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func queryErrorStatus(err error) int {
	if errors.Is(err, raft.ErrNotLeader) || errors.Is(err, executor.ErrRecordChanged) {
		return http.StatusConflict
	}
	if errors.Is(err, raft.ErrNoQuorum) || errors.Is(err, raft.ErrStorageFault) {
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	status := Status{NodeID: s.options.NodeID, State: "running", ListenAddress: s.options.ListenAddress, DataDir: s.options.DataDir, Consensus: "Raft not configured"}
	if s.options.Consensus != nil {
		consensus := s.options.Consensus()
		status.LastError = consensus.LastError
		status.Consensus = "Raft " + consensus.Role
		status.RaftRole = consensus.Role
		status.RaftTerm = consensus.Term
		status.RaftVotedFor = consensus.VotedFor
		status.RaftLeaderID = consensus.LeaderID
		status.RaftPeerCount = consensus.PeerCount
		status.RaftCommitIndex = consensus.CommitIndex
		status.RaftLastLogIndex = consensus.LastLogIndex
		status.RaftLastApplied = consensus.LastApplied
	}
	writeJSON(w, http.StatusOK, status)
}

// Local participation readiness. This does not assert quorum availability;
// SQL and native reads still require a majority-confirmed read barrier.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if s.options.Consensus != nil {
		state := s.options.Consensus()
		if state.LastError != "" || state.LeaderID == "" || (state.Role != "leader" && state.Role != "follower") {
			writeError(w, http.StatusServiceUnavailable, "node has not joined a leader or has a local fault")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) queryHistory(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	s.mux.RLock()
	history := append([]QueryRecord(nil), s.history...)
	s.mux.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"queries": history})
}

func (s *Server) eventLog(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	s.mux.RLock()
	events := append([]Event(nil), s.events...)
	s.mux.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	queries := s.queries.Load()
	failures := s.errors.Load()
	duration := float64(s.durationNanos.Load()) / float64(time.Second)
	_, _ = fmt.Fprintf(w, "# HELP nexusdb_queries_total Total query requests.\n# TYPE nexusdb_queries_total counter\nnexusdb_queries_total %d\n", queries)
	_, _ = fmt.Fprintf(w, "# HELP nexusdb_query_errors_total Query requests that returned an error.\n# TYPE nexusdb_query_errors_total counter\nnexusdb_query_errors_total %d\n", failures)
	_, _ = fmt.Fprintf(w, "# HELP nexusdb_query_duration_seconds_sum Cumulative query execution duration.\n# TYPE nexusdb_query_duration_seconds_sum counter\nnexusdb_query_duration_seconds_sum %g\n", duration)
	if sample := s.options.LocalMeasurement; sample != nil {
		report := sample(60)
		gauge := func(name string, value any) {
			fmt.Fprintf(w, "# TYPE nexusdb_%s gauge\nnexusdb_%s %v\n", name, name, value)
		}
		gauge("heap_bytes", report.HeapBytes)
		gauge("stored_keys", report.Keys)
		gauge("startup_recovery_seconds", report.RecoveryMS/1000)
		if report.DiskBytes != nil {
			gauge("database_file_bytes", *report.DiskBytes)
		}
		if report.CPU != nil {
			gauge("process_cpu_percent", *report.CPU)
		}
		for _, latency := range []struct {
			name string
			ms   *float64
		}{
			{"p50", report.Window.P50}, {"p95", report.Window.P95}, {"p99", report.Window.P99},
		} {
			if latency.ms != nil {
				gauge("request_latency_"+latency.name+"_upper_seconds", *latency.ms/1000)
			}
		}
	}

}

func operationName(query string) string {
	query = strings.TrimSpace(query)
	for strings.HasPrefix(query, "--") {
		_, query, _ = strings.Cut(query, "\n")
		query = strings.TrimSpace(query)
	}
	end := strings.IndexFunc(query, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') })
	if end >= 0 {
		query = query[:end]
	}
	return strings.ToUpper(query)
}

func (s *Server) performance(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if s.options.Performance == nil {
		writeError(w, 503, "cluster measurements unavailable")
		return
	}
	seconds := 60
	if raw := r.URL.Query().Get("seconds"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || (parsed != 60 && parsed != 300 && parsed != 900) {
			writeError(w, 400, "seconds must be 60, 300 or 900")
			return
		}
		seconds = parsed
	}
	writeJSON(w, 200, s.options.Performance(seconds))
}

func (s *Server) appendHistory(record QueryRecord, event Event) {
	s.mux.Lock()
	defer s.mux.Unlock()
	s.history = append(s.history, record)
	if len(s.history) > historyLimit {
		s.history = s.history[len(s.history)-historyLimit:]
	}
	s.events = append(s.events, event)
	if len(s.events) > historyLimit {
		s.events = s.events[len(s.events)-historyLimit:]
	}
}

func (s *Server) cors(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(s.options.AllowedOrigins))
	for _, origin := range s.options.AllowedOrigins {
		allowed[origin] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		if _, ok := allowed[origin]; origin != "" && r.Method == http.MethodPost && !ok && origin != scheme+r.Host {
			writeError(w, http.StatusForbidden, "origin not allowed")
			return
		}
		if _, ok := allowed[origin]; ok && origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			if origin == "" {
				http.Error(w, "origin required", http.StatusForbidden)
				return
			}
			if _, ok := allowed[origin]; !ok {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func method(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.Method == want {
		return true
	}
	w.Header().Set("Allow", want)
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	return false
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
