// nexus-studio serves the static UI and routes API calls to configured nodes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type gateway struct {
	nodes     []*url.URL
	client    *http.Client
	transport http.RoundTripper
}

// Select a target before forwarding the body. Never replay a submitted mutation.
func (g gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	type sample struct {
		node   *url.URL
		term   uint64
		leader bool
	}
	samples := make(chan sample, len(g.nodes))
	for _, node := range g.nodes {
		go func(node *url.URL) {
			result := sample{}
			defer func() { samples <- result }()
			ctx, cancel := context.WithTimeout(r.Context(), 600*time.Millisecond)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, node.String()+"/status", nil)
			if err != nil {
				return
			}
			resp, err := g.client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			var state struct {
				Role  string `json:"raft_role"`
				Term  uint64 `json:"raft_term"`
				Error string `json:"last_error"`
			}
			if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&state) == nil && state.Error == "" {
				result = sample{node: node, term: state.Term, leader: state.Role == "leader"}
			}
		}(node)
	}
	var best sample
	for range g.nodes {
		s := <-samples
		if s.node != nil && (best.node == nil || s.term > best.term || (s.term == best.term && s.leader && !best.leader)) {
			best = s
		}
	}
	reachable := best.node
	if reachable == nil {
		http.Error(w, "no configured node responded", 503)
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(reachable)
	proxy.Transport = g.transport
	proxy.FlushInterval = -1
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	proxy.ServeHTTP(w, r)
}

func main() {
	listen := flag.String("listen", "127.0.0.1:5174", "Studio HTTP address")
	nodes := flag.String("nodes", "http://127.0.0.1:8080", "comma-separated trusted NexusDB HTTP origins")
	dir := flag.String("assets", "frontend/dist", "compiled Studio assets")
	flag.Parse()
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext, ResponseHeaderTimeout: 35 * time.Second, IdleConnTimeout: 60 * time.Second, MaxIdleConns: 64, MaxIdleConnsPerHost: 16, MaxResponseHeaderBytes: 64 << 10}
	g := gateway{transport: transport, client: &http.Client{Timeout: time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, raw := range strings.Split(*nodes, ",") {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme != "http" || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			log.Fatal(fmt.Errorf("invalid node origin %q", raw))
		}
		g.nodes = append(g.nodes, u)
	}
	if len(g.nodes) > 9 {
		log.Fatal("at most nine trusted node origins are supported")
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", g))
	mux.Handle("/", http.FileServer(http.Dir(*dir)))
	server := http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		server.Shutdown(shutdown)
	}()
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-shutdownDone
}
