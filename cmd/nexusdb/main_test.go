package main

import "testing"

func TestLoopbackAddress(t *testing.T) {
	for _, address := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		if !loopbackAddress(address) {
			t.Errorf("loopbackAddress(%q) = false", address)
		}
	}
	for _, address := range []string{"0.0.0.0:8080", "192.168.1.5:8080", "bad-address"} {
		if loopbackAddress(address) {
			t.Errorf("loopbackAddress(%q) = true", address)
		}
	}
}

func TestSplitOrigins(t *testing.T) {
	got := splitOrigins(" http://localhost:5173,https://studio.example ,, ")
	if len(got) != 2 || got[0] != "http://localhost:5173" || got[1] != "https://studio.example" {
		t.Fatalf("splitOrigins = %#v", got)
	}
}
