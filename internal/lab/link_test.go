package lab

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestLinkDelayPartitionAndRestore(t *testing.T) {
	target, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		for {
			connection, err := target.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				connection.SetDeadline(time.Now().Add(2 * time.Second))
				io.Copy(connection, connection)
			}()
		}
	}()
	proxy, err := newLink(target.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.shutdown()
	probe := func() error {
		connection, err := net.DialTimeout("tcp4", proxy.Addr().String(), time.Second)
		if err != nil {
			return err
		}
		defer connection.Close()
		connection.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := connection.Write([]byte("probe")); err != nil {
			return err
		}
		response := make([]byte, 5)
		_, err = io.ReadFull(connection, response)
		if err == nil && string(response) != "probe" {
			t.Fatalf("changed payload: %q", response)
		}
		return err
	}
	proxy.configure(false, 80*time.Millisecond)
	begin := time.Now()
	if err := probe(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(begin); elapsed < 80*time.Millisecond {
		t.Fatalf("configured delay not applied: %s", elapsed)
	}
	proxy.configure(true, 0)
	if err := probe(); err == nil {
		t.Fatal("partition forwarded a request")
	}
	proxy.configure(false, 0)
	if err := probe(); err != nil {
		t.Fatalf("restored link: %v", err)
	}
	// Reuse an established stream: delay and partition must affect later traffic.
	connection, err := net.DialTimeout("tcp4", proxy.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	exchange := func() error {
		connection.SetDeadline(time.Now().Add(time.Second))
		if _, err := connection.Write([]byte("x")); err != nil {
			return err
		}
		var response [1]byte
		_, err := io.ReadFull(connection, response[:])
		return err
	}
	if err := exchange(); err != nil {
		t.Fatal(err)
	}
	proxy.configure(false, 80*time.Millisecond)
	for i := 0; i < 2; i++ {
		begin := time.Now()
		if err := exchange(); err != nil {
			t.Fatal(err)
		}
		if time.Since(begin) < 80*time.Millisecond {
			t.Fatal("reused stream bypassed delay")
		}
	}
	proxy.configure(true, 0)
	if err := exchange(); err == nil {
		t.Fatal("partition preserved established stream")
	}
	proxy.configure(false, 0)
	if err := probe(); err != nil {
		t.Fatalf("restore after reused stream: %v", err)
	}
}
