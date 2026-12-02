// nexus-studio serves the static UI and routes API calls to configured nodes.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

type gateway struct {
	nodes  []*url.URL
	client *http.Client
}

// Select a target before forwarding the body. Never replay a submitted mutation.
func (g gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var reachable *url.URL
	for _, node := range g.nodes {
		ctx, cancel := context.WithTimeout(r.Context(), 400*time.Millisecond)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, node.String()+"/status", nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := g.client.Do(req)
		leader := false
		if err == nil {
			var state struct {
				Role string `json:"raft_role"`
			}
			if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&state) == nil {
				reachable = node
				leader = state.Role == "leader"
			}
			resp.Body.Close()
		}
		cancel()
		if leader {
			break
		}
	}
	if reachable == nil {
		http.Error(w, "no configured node responded", 503)
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(reachable)
	proxy.FlushInterval = -1
	proxy.ServeHTTP(w, r)
}

func main() {
	listen := flag.String("listen", "127.0.0.1:5174", "Studio HTTP address")
	nodes := flag.String("nodes", "http://127.0.0.1:8080", "comma-separated trusted NexusDB HTTP origins")
	dir := flag.String("assets", "frontend/dist", "compiled Studio assets")
	flag.Parse()
	g := gateway{client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, raw := range strings.Split(*nodes, ",") {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme != "http" || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			log.Fatal(fmt.Errorf("invalid node origin %q", raw))
		}
		g.nodes = append(g.nodes, u)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", g))
	mux.Handle("/", http.FileServer(http.Dir(*dir)))
	server := http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(server.ListenAndServe())
}
