package raft

import (
	"bufio"
	"context"
	"encoding/gob"
	"net"
	"net/rpc"
	"sync"
	"time"
)

// A single serialized consensus connection per peer bounds sockets and prevents
// one call's deadline from affecting another. Calls are never retried here:
// after an error, a request may already have been processed by the remote node.
type peerRPC struct {
	address string
	gate    chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	conn    net.Conn
	client  *rpc.Client
}

func newPeerRPC(address string) *peerRPC {
	ctx, cancel := context.WithCancel(context.Background())
	return &peerRPC{address: address, gate: make(chan struct{}, 1), ctx: ctx, cancel: cancel}
}

func (p *peerRPC) close() {
	p.cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.discardLocked()
}

func (p *peerRPC) discardLocked() {
	if p.client != nil {
		p.client.Close()
	}
	p.client, p.conn = nil, nil
}

func (p *peerRPC) call(method string, args, reply any, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(p.ctx, timeout)
	defer cancel()
	select {
	case p.gate <- struct{}{}:
		defer func() { <-p.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	client, conn := p.client, p.conn
	p.mu.Unlock()
	if client == nil {
		var err error
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", p.address)
		if err != nil {
			return err
		}
		p.mu.Lock()
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			conn.Close()
			return err
		}
		client = rpc.NewClient(conn)
		p.client, p.conn = client, conn
		p.mu.Unlock()
	}
	deadline, _ := ctx.Deadline()
	err := conn.SetDeadline(deadline)
	if err == nil {
		err = client.Call(method, args, reply)
	}
	// Clearing the deadline keeps the client's background response reader alive
	// while idle. Any failure discards the stream before the next independent call.
	if err == nil {
		err = conn.SetDeadline(time.Time{})
	}
	if err != nil {
		p.mu.Lock()
		p.discardLocked()
		p.mu.Unlock()
	}
	return err
}

// Gob-compatible with net/rpc. Refresh only at request boundaries so a slow
// partial request cannot extend its read budget by dripping additional bytes.
// Read and write deadlines are separate because net/rpc pipelines responses.
type deadlineCodec struct {
	conn    net.Conn
	decoder *gob.Decoder
	encoder *gob.Encoder
	writer  *bufio.Writer
	timeout time.Duration
}

func newDeadlineCodec(conn net.Conn, timeout time.Duration) *deadlineCodec {
	w := bufio.NewWriter(conn)
	return &deadlineCodec{conn: conn, decoder: gob.NewDecoder(conn), encoder: gob.NewEncoder(w), writer: w, timeout: timeout}
}

func (c *deadlineCodec) ReadRequestHeader(r *rpc.Request) error {
	if err := c.conn.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
		return err
	}
	return c.decoder.Decode(r)
}
func (c *deadlineCodec) ReadRequestBody(body any) error { return c.decoder.Decode(body) }
func (c *deadlineCodec) WriteResponse(r *rpc.Response, body any) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return err
	}
	if err := c.encoder.Encode(r); err != nil {
		c.conn.Close()
		return err
	}
	if err := c.encoder.Encode(body); err != nil {
		c.conn.Close()
		return err
	}
	if err := c.writer.Flush(); err != nil {
		c.conn.Close()
		return err
	}
	return nil
}
func (c *deadlineCodec) Close() error { return c.conn.Close() }
