package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalControllerBoundary(t *testing.T) {
	c := controller{host: "127.0.0.1:5180", busy: make(chan struct{}, 1)}
	for _, s := range []struct {
		host, origin, header, body string
		want                       int
	}{
		{"rebound.invalid", "", "1", `{"kind":"close","confirm":true}`, 403},
		{c.host, "http://untrusted.invalid", "1", `{"kind":"close","confirm":true}`, 403},
		{c.host, "http://127.0.0.1:5174", "", `{"kind":"close","confirm":true}`, 415},
		{c.host, "", "1", `{"kind":"close"}`, 400},
		{c.host, "", "1", `{"kind":"start","confirm":true,"size":7}`, 400},
		{c.host, "", "1", `{"kind":"start","confirm":true,"size":3,"path":"unknown"}`, 400},
		{c.host, "", "1", `{"kind":"start","confirm":true}{}`, 400},
	} {
		r := httptest.NewRequest("POST", "http://"+s.host+"/action", strings.NewReader(s.body))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("X-Nexus-Lab", s.header)
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		c.ServeHTTP(out, r)
		if out.Code != s.want {
			t.Fatalf("%+v returned %d", s, out.Code)
		}
	}
}

func TestControllerRequestLimitsAndSerialization(t *testing.T) {
	c := controller{host: "127.0.0.1:5180", busy: make(chan struct{}, 1)}
	for _, check := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/action", "", 405},
		{http.MethodPost, "/state", "", 405},
		{http.MethodPost, "/unknown", "", 404},
		{http.MethodPost, "/action", `{"kind":"` + strings.Repeat("x", 8192) + `","confirm":true}`, 400},
		{http.MethodPost, "/action", `{"kind":"benchmark","confirm":true}`, 400},
	} {
		request := httptest.NewRequest(check.method, "http://"+c.host+check.path, strings.NewReader(check.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Nexus-Lab", "1")
		response := httptest.NewRecorder()
		c.ServeHTTP(response, request)
		if response.Code != check.want {
			t.Fatalf("%s %s: %d", check.method, check.path, response.Code)
		}
	}
	c.busy <- struct{}{}
	request := httptest.NewRequest(http.MethodPost, "http://"+c.host+"/action", strings.NewReader(`{"kind":"close","confirm":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Nexus-Lab", "1")
	response := httptest.NewRecorder()
	c.ServeHTTP(response, request)
	if response.Code != 409 {
		t.Fatalf("overlapping action: %d", response.Code)
	}
}
