// Package lab runs isolated local NexusDB processes for repeatable experiments.
package lab

import (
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
			go l.forward(src)
		default:
			src.Close()
		}
		l.mu.Unlock()
	}
}
func (l *link) forward(src net.Conn) {
	defer l.wg.Done()
	defer func() { src.Close(); l.mu.Lock(); delete(l.active, src); l.mu.Unlock(); <-l.slots }()
	dst, err := net.DialTimeout("tcp4", l.target, time.Second)
	if err != nil {
		return
	}
	defer dst.Close()
	l.mu.Lock()
	if l.blocked {
		l.mu.Unlock()
		return
	}
	l.active[dst] = struct{}{}
	l.mu.Unlock()
	defer func() { l.mu.Lock(); delete(l.active, dst); l.mu.Unlock() }()
	drained := make(chan struct{})
	go func() { l.copyStream(dst, src, true); dst.Close(); close(drained) }()
	l.copyStream(src, dst, false)
	src.Close()
	<-drained
}

// Delay each client-to-server chunk, including traffic on reused connections.
// This is a TCP stream fault injector, not a packet- or RPC-level simulator.
func (l *link) copyStream(dst, src net.Conn, delayed bool) {
	buffer := make([]byte, 32*1024)
	for {
		src.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := src.Read(buffer)
		if n > 0 {
			l.mu.Lock()
			delay := l.delay
			l.mu.Unlock()
			if delayed && delay > 0 {
				select {
				case <-time.After(delay):
				case <-l.done:
					return
				}
			}
			dst.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, writeErr := dst.Write(buffer[:n]); writeErr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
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
