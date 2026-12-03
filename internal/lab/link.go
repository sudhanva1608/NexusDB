// Package lab runs isolated local NexusDB processes for repeatable experiments.
package lab

import (
	"io"
	"net"
	"sync"
	"time"
)

// Each directed peer address points to a dedicated loopback TCP listener.
// A cut closes in-flight calls and drops new connections until restored.
type link struct {
	net.Listener
	target  string
	mu      sync.Mutex
	blocked bool
	delay   time.Duration
	active  map[net.Conn]struct{}
	slots   chan struct{}
	done    chan struct{}
	wg      sync.WaitGroup
}

func newLink(target string) (*link, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	l := &link{Listener: ln, target: target, active: make(map[net.Conn]struct{}), slots: make(chan struct{}, 32), done: make(chan struct{})}
	l.wg.Add(1)
	go l.accept()
	return l, nil
}
func (l *link) accept() {
	defer l.wg.Done()
	for {
		src, err := l.Accept()
		if err != nil {
			return
		}
		l.mu.Lock()
		if l.blocked {
			l.mu.Unlock()
			src.Close()
			continue
		}
		select {
		case l.slots <- struct{}{}:
			l.active[src] = struct{}{}
			l.wg.Add(1)
			go l.forward(src, l.delay)
		default:
			src.Close()
		}
		l.mu.Unlock()
	}
}
func (l *link) forward(src net.Conn, delay time.Duration) {
	defer l.wg.Done()
	defer func() { src.Close(); l.mu.Lock(); delete(l.active, src); l.mu.Unlock(); <-l.slots }()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-l.done:
			return
		}
	}
	dst, err := net.DialTimeout("tcp4", l.target, time.Second)
	if err != nil {
		return
	}
	defer dst.Close()
	// A node creates one connection per RPC. Bound delayed and half-closed calls.
	deadline := time.Now().Add(10 * time.Second)
	src.SetDeadline(deadline)
	dst.SetDeadline(deadline)
	drained := make(chan struct{})
	go func() { io.Copy(dst, src); dst.(*net.TCPConn).CloseWrite(); close(drained) }()
	io.Copy(src, dst)
	src.Close()
	<-drained
}
func (l *link) configure(blocked bool, delay time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.blocked, l.delay = blocked, delay
	if blocked {
		for conn := range l.active {
			conn.Close()
		}
	}
}
func (l *link) shutdown() {
	l.Listener.Close()
	close(l.done)
	l.configure(true, 0)
	l.wg.Wait()
}
