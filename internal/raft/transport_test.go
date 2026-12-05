package raft

import (
	"errors"
	"net"
	"net/rpc"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type TransportProbe struct{ calls atomic.Int32 }

func (s *TransportProbe) Echo(ms int, reply *int) error {
	s.calls.Add(1)
	if ms < 0 {
		return errors.New("rejected")
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	*reply = ms
	return nil
}

func probeTransport(t *testing.T) (*peerRPC, *atomic.Int32, *TransportProbe) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := rpc.NewServer()
	probe := &TransportProbe{}
	if err := server.Register(probe); err != nil {
		t.Fatal(err)
	}
	accepted := &atomic.Int32{}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			wg.Add(1)
			go func() { defer wg.Done(); server.ServeCodec(newDeadlineCodec(conn, 200*time.Millisecond)) }()
		}
	}()
	peer := newPeerRPC(listener.Addr().String())
	t.Cleanup(func() { peer.close(); listener.Close(); wg.Wait() })
	return peer, accepted, probe
}

func TestPeerRPCReuseConcurrentAndIdleReconnect(t *testing.T) {
	peer, accepted, _ := probeTransport(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var reply int
			if err := peer.call("TransportProbe.Echo", 1, &reply, 2*time.Second); err != nil || reply != 1 {
				t.Errorf("call: %d %v", reply, err)
			}
		}()
	}
	wg.Wait()
	// Keep the stream active beyond the server's original accept deadline.
	for i := 0; i < 8; i++ {
		var reply int
		if err := peer.call("TransportProbe.Echo", 40, &reply, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted %d connections, want 1", got)
	}
	time.Sleep(300 * time.Millisecond)
	var reply int
	if err := peer.call("TransportProbe.Echo", 0, &reply, time.Second); err == nil {
		t.Fatal("idle-closed connection unexpectedly succeeded")
	}
	if err := peer.call("TransportProbe.Echo", 0, &reply, time.Second); err != nil {
		t.Fatal(err)
	}
	if got := accepted.Load(); got != 2 {
		t.Fatalf("reconnect accepted %d", got)
	}
}

func TestPeerRPCTimeoutNoRetryAndShutdown(t *testing.T) {
	peer, _, probe := probeTransport(t)
	var reply int
	if err := peer.call("TransportProbe.Echo", 150, &reply, 40*time.Millisecond); err == nil {
		t.Fatal("missing timeout")
	}
	if got := probe.calls.Load(); got != 1 {
		t.Fatalf("timed-out request retried: %d", got)
	}
	if err := peer.call("TransportProbe.Echo", 0, &reply, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := peer.call("TransportProbe.Echo", -1, &reply, time.Second); err == nil {
		t.Fatal("missing server error")
	}
	if err := peer.call("TransportProbe.Echo", 0, &reply, time.Second); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { var result int; done <- peer.call("TransportProbe.Echo", 300, &result, time.Minute) }()
	deadline := time.Now().Add(time.Second)
	for probe.calls.Load() < 5 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if probe.calls.Load() != 5 {
		t.Fatal("call never reached server")
	}
	if err := peer.call("TransportProbe.Echo", 0, &reply, 20*time.Millisecond); err == nil {
		t.Fatal("queued call ignored its timeout")
	}
	peer.close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("closed in-flight call succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not interrupt call")
	}
	if err := peer.call("TransportProbe.Echo", 0, &reply, time.Second); err == nil {
		t.Fatal("call after close succeeded")
	}
}
