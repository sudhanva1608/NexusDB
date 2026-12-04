package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGatewayChoosesNewerTermAndNeverReplaysMutation(t *testing.T) {
	var oldCalls, newCalls atomic.Int32
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			fmt.Fprint(w, `{"raft_role":"leader","raft_term":1}`)
			return
		}
		oldCalls.Add(1)
	}))
	defer old.Close()
	newer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			fmt.Fprint(w, `{"raft_role":"leader","raft_term":2}`)
			return
		}
		newCalls.Add(1)
		http.Error(w, "uncertain commit", 503)
	}))
	defer newer.Close()
	a, _ := url.Parse(old.URL)
	b, _ := url.Parse(newer.URL)
	g := gateway{nodes: []*url.URL{a, b}, client: old.Client()}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "/query", strings.NewReader(`{"query":"INSERT INTO t VALUES (1)"}`)))
	if w.Code != 503 || oldCalls.Load() != 0 || newCalls.Load() != 1 {
		t.Fatalf("code=%d old=%d new=%d", w.Code, oldCalls.Load(), newCalls.Load())
	}
}

func TestGatewayExcludesFaultedNode(t *testing.T) {
	var calls atomic.Int32
	n := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			fmt.Fprint(w, `{"raft_role":"leader","raft_term":9,"last_error":"restart required"}`)
			return
		}
		calls.Add(1)
	}))
	defer n.Close()
	u, _ := url.Parse(n.URL)
	w := httptest.NewRecorder()
	(gateway{nodes: []*url.URL{u}, client: n.Client()}).ServeHTTP(w, httptest.NewRequest("POST", "/query", strings.NewReader("{}")))
	if w.Code != 503 || calls.Load() != 0 {
		t.Fatalf("faulted node selected: HTTP %d", w.Code)
	}
}
