package lab

import (
	"context"
	"sort"
	"sync"

	"github.com/nexusdb/nexusdb/internal/raft"
)

type MemberDiagnostic struct {
	ID    string            `json:"id"`
	View  *raft.Diagnostics `json:"view,omitempty"`
	Error string            `json:"error,omitempty"`
}

// Diagnostics captures each process directly, including retained peer RPC
// errors, before a failed trial is shut down. Calls share the caller's deadline.
func (c *Cluster) Diagnostics(ctx context.Context) []MemberDiagnostic {
	rows := make([]MemberDiagnostic, 0, len(c.members))
	for id := range c.members {
		rows = append(rows, MemberDiagnostic{ID: id})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	var wg sync.WaitGroup
	for i := range rows {
		wg.Add(1)
		go func(row *MemberDiagnostic) {
			defer wg.Done()
			var d raft.Diagnostics
			if err := c.request(ctx, row.ID, "GET", "/raft", nil, &d); err != nil {
				row.Error = err.Error()
			} else {
				row.View = &d
			}
		}(&rows[i])
	}
	wg.Wait()
	return rows
}
