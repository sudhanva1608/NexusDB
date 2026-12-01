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

func TestParsePeers(t *testing.T) {
	peers, err := parsePeers("n2=127.0.0.1:9082, n3=[::1]:9083")
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 2 || peers["n2"] != "127.0.0.1:9082" || peers["n3"] != "[::1]:9083" {
		t.Fatalf("peers = %#v", peers)
	}
	for _, raw := range []string{"n2", "n2=127.0.0.1:1,n2=127.0.0.1:2", "n2=bad-address"} {
		if _, err := parsePeers(raw); err == nil {
			t.Errorf("parsePeers(%q) succeeded", raw)
		}
	}
}
