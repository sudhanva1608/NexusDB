package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nexusdb/nexusdb/internal/api"
	"github.com/nexusdb/nexusdb/internal/executor"
	"github.com/nexusdb/nexusdb/internal/storage"
)

func TestClientQueryAndTableOutput(t *testing.T) {
	service := api.New(executor.New(storage.New()), api.Options{})
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	c := &client{baseURL: server.URL, http: &http.Client{Timeout: time.Second}}
	if _, err := c.query("CREATE TABLE cli (id INT PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.query("INSERT INTO cli VALUES (1, 'Ada')"); err != nil {
		t.Fatal(err)
	}
	result, err := c.query("SELECT id, name FROM cli")
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	printResult(&output, result)
	if !strings.Contains(output.String(), "Ada") || !strings.Contains(output.String(), "id") || !strings.Contains(output.String(), "1 rows") {
		t.Fatalf("table output = %q", output.String())
	}
}

func TestHealthCheckValidatesHTTPAndPayload(t *testing.T) {
	for _, tc := range []struct {
		kind, body string
		code       int
		wantError  bool
	}{
		{"health", `{"status":"ok"}`, 200, false},
		{"ready", `{"status":"ready"}`, 200, false},
		{"ready", `{"status":"ok"}`, 200, true},
		{"ready", `{"status":"ready"}`, 503, true},
		{"health", `<html>login</html>`, 200, true},
		{"invalid", `{}`, 200, true},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.code); w.Write([]byte(tc.body)) }))
		c := &client{baseURL: s.URL, http: s.Client()}
		err := c.check(tc.kind)
		s.Close()
		if (err != nil) != tc.wantError {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}
