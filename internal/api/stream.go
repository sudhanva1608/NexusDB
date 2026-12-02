package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// clusterStream emits complete samples so reconnecting clients can resume
// without reconstructing missed transitions.
func (s *Server) clusterStream(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if s.options.Cluster == nil {
		writeError(w, 503, "cluster inspection unavailable")
		return
	}
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		writeError(w, 429, "cluster stream limit reached")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ctrl := http.NewResponseController(w)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		data, err := json.Marshal(s.options.Cluster())
		if err != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(w, "event: cluster\ndata: %s\n\n", data); err != nil {
			return
		}
		if err := ctrl.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
