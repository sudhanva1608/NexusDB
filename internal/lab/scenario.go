package lab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

func token() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type kvResult struct {
	Rows [][]any `json:"rows"`
}

func (c *Cluster) kv(ctx context.Context, node, operation, key, value string) (kvResult, error) {
	body := map[string]string{"operation": operation, "key": key}
	if operation == "SET" {
		body["value"] = value
	}
	raw, err := json.Marshal(body)
	var result kvResult
	if err == nil {
		err = c.request(ctx, node, http.MethodPost, "/kv", bytes.NewReader(raw), &result)
	}
	return result, err
}
func (c *Cluster) await(ctx context.Context, predicate func(State) bool) (State, error) {
	for {
		s := c.State(ctx)
		if predicate(s) {
			return s, nil
		}
		select {
		case <-ctx.Done():
			return s, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type Scenario struct {
	Name            string    `json:"name"`
	InitialLeader   string    `json:"initial_leader"`
	ServingLeader   string    `json:"serving_leader"`
	FaultAt         time.Time `json:"fault_at"`
	AvailableMS     int64     `json:"available_ms"`
	CatchupMS       int64     `json:"catchup_ms"`
	MarkerVerified  bool      `json:"marker_verified"`
	MinorityOutcome string    `json:"minority_outcome,omitempty"`
	Final           State     `json:"final"`
}

func (c *Cluster) Scenario(ctx context.Context, name string) (report Scenario, err error) {
	if name != "leader-crash" && name != "leader-partition" {
		return report, errors.New("unknown scenario")
	}
	initial := c.State(ctx)
	leader := initial.leader()
	if len(initial.Members) < 3 || leader == "" {
		return report, errors.New("scenario requires an elected leader and at least three members")
	}
	for _, m := range initial.Members {
		if m.Role == "" || m.Isolated || m.Delay != 0 || m.Group != 0 {
			return report, errors.New("scenario requires a healthy connected cluster")
		}
	}
	id, err := token()
	if err != nil {
		return report, err
	}
	key := "lab/scenario/" + id
	if _, err = c.kv(ctx, leader, "SET", key, id); err != nil {
		return report, err
	}
	report.Name, report.InitialLeader, report.FaultAt = name, leader, time.Now().UTC()
	fault, restore := Action{Kind: "stop", Node: leader}, Action{Kind: "restart", Node: leader}
	if name == "leader-partition" {
		fault = Action{Kind: "partition", Group: []string{leader}}
		restore = Action{Kind: "restore-network"}
	}
	if err = c.Apply(fault); err != nil {
		return report, err
	}
	restored := false
	defer func() {
		if !restored {
			if e := c.Apply(restore); e != nil {
				err = errors.Join(err, e)
			}
		}
	}()
	if name == "leader-partition" {
		_, e := c.kv(ctx, leader, "SET", key+"/minority", "pending")
		if e == nil {
			return report, errors.New("isolated leader acknowledged a write")
		}
		report.MinorityOutcome = e.Error()
	}
	var serving string
	_, err = c.await(ctx, func(s State) bool {
		node := s.leader()
		if node == "" || node == leader {
			return false
		}
		row, e := c.kv(ctx, node, "GET", key, "")
		if e != nil || len(row.Rows) != 1 || len(row.Rows[0]) != 2 || row.Rows[0][1] != id {
			return false
		}
		serving = node
		return true
	})
	if err != nil {
		return report, fmt.Errorf("majority recovery: %w", err)
	}
	report.ServingLeader, report.MarkerVerified, report.AvailableMS = serving, true, time.Since(report.FaultAt).Milliseconds()
	// This write commits on the surviving majority while the fault still holds.
	if _, err = c.kv(ctx, serving, "SET", key+"/majority", id); err != nil {
		return report, err
	}
	target := uint64(0)
	for _, m := range c.State(ctx).Members {
		if m.ID == serving {
			target = m.Applied
		}
	}
	if target == 0 {
		return report, errors.New("majority commit index unavailable")
	}
	begin := time.Now()
	if err = c.Apply(restore); err != nil {
		return report, err
	}
	restored = true
	report.Final, err = c.await(ctx, func(s State) bool {
		if s.leader() == "" {
			return false
		}
		for _, m := range s.Members {
			if m.Applied < target {
				return false
			}
		}
		return true
	})
	report.CatchupMS = time.Since(begin).Milliseconds()
	if err != nil {
		return report, fmt.Errorf("catch-up: %w", err)
	}
	return report, nil
}
