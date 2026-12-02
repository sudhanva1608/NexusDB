package executor

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Native keys share the durable state machine with SQL but have their own
// prefix. Even a key named "__nexus/schema/t" cannot address SQL metadata.
const nativePrefix = "__nexus/kv/"

type NativeRequest struct {
	Operation string  `json:"operation"`
	Key       string  `json:"key"`
	Value     *string `json:"value,omitempty"`
	After     string  `json:"after,omitempty"`
	Limit     int     `json:"limit,omitempty"`
}

func (e *Executor) ExecuteNative(req NativeRequest) (Result, error) {
	op := strings.ToUpper(req.Operation)
	if len(req.Key) > 1024 || len(req.After) > 1024 || (req.Key == "" && op != "KEYS") {
		return Result{}, errors.New("key must be 1–1024 bytes, or an empty KEYS prefix")
	}
	if (op == "SET") != (req.Value != nil) || (req.Value != nil && len(*req.Value) > 256<<10) {
		return Result{}, errors.New("only SET accepts a value, a required string of at most 256 KiB")
	}
	if req.Limit < 0 || req.Limit > 1000 || (op != "KEYS" && (req.Limit != 0 || req.After != "")) {
		return Result{}, errors.New("after and limit are for KEYS only; maximum limit is 1000")
	}
	return withStatement(e, func(view *Executor) (Result, error) {
		key := nativePrefix + req.Key
		switch op {
		case "SET":
			if err := view.store.Set(key, []byte(*req.Value)); err != nil {
				return Result{}, err
			}
			return Result{RowsAffected: 1}, nil
		case "DELETE":
			found, err := view.store.Delete(key)
			if err != nil || !found {
				return Result{}, err
			}
			return Result{RowsAffected: 1}, nil
		case "GET", "EXISTS":
			value, found, err := view.store.Get(key)
			if err != nil {
				return Result{}, err
			}
			if op == "EXISTS" {
				return Result{Columns: []string{"exists"}, Rows: [][]any{{found}}}, nil
			}
			result := Result{Columns: []string{"key", "value"}, Rows: [][]any{}}
			if found {
				result.Rows = append(result.Rows, []any{req.Key, string(value)})
			}
			return result, nil
		case "KEYS":
			keys := view.store.Keys(key)
			start := sort.Search(len(keys), func(i int) bool { return keys[i] > nativePrefix+req.After })
			limit := req.Limit
			if limit == 0 {
				limit = 100
			}
			result := Result{Columns: []string{"key"}, Rows: [][]any{}}
			for _, k := range keys[start:min(start+limit, len(keys))] {
				result.Rows = append(result.Rows, []any{strings.TrimPrefix(k, nativePrefix)})
			}
			return result, nil
		default:
			return Result{}, fmt.Errorf("unknown native operation %q", req.Operation)
		}
	})
}
