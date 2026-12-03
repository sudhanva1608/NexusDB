package raft

import (
	"net"
	"testing"
	"time"
)

func awaitConnections(t *testing.T, node *Node, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		node.connectionMu.Lock()
		count := len(node.connections)
		node.connectionMu.Unlock()
		if count == want { return }
		time.Sleep(5*time.Millisecond)
	}
	t.Fatal("connection count did not converge")
}

func TestStopClosesIdleRPCConnections(t *testing.T) {
	config := testConfig("n1", "127.0.0.1:0", t.TempDir(), nil)
	config.InboundRPCTimeout = time.Minute
	node, err := New(config)
	if err != nil { t.Fatal(err) }
	if err := node.Start(); err != nil { t.Fatal(err) }
	defer node.Stop()
	connection, err := net.Dial("tcp", node.Address())
	if err != nil { t.Fatal(err) }
	defer connection.Close()
	awaitConnections(t, node, 1)
	stopped := make(chan error, 1)
	go func() { stopped <- node.Stop() }()
	select {
	case err := <-stopped:
		if err != nil { t.Fatal(err) }
	case <-time.After(time.Second):
		connection.Close()
		t.Fatal("idle peer prevented shutdown")
	}
	awaitConnections(t, node, 0)
}

func TestInboundConnectionBudgetAndDeadline(t *testing.T) {
	config := testConfig("n1", "127.0.0.1:0", t.TempDir(), nil)
	config.MaxRPCConnections = 1
	config.InboundRPCTimeout = 250*time.Millisecond
	node, err := New(config)
	if err != nil { t.Fatal(err) }
	if err := node.Start(); err != nil { t.Fatal(err) }
	defer node.Stop()
	first, err := net.Dial("tcp", node.Address())
	if err != nil { t.Fatal(err) }
	defer first.Close()
	awaitConnections(t, node, 1)
	second, err := net.Dial("tcp", node.Address())
	if err != nil { t.Fatal(err) }
	defer second.Close()
	second.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 1)
	if _, err := second.Read(buffer); err == nil {
		t.Fatal("excess connection remained open")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("excess connection was not rejected promptly")
	}
	first.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := first.Read(buffer); err == nil {
		t.Fatal("idle connection remained open")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("inbound deadline did not close connection")
	}
	awaitConnections(t, node, 0)
}
