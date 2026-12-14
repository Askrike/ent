package server

import (
	"net"
	"sync"
	"sync/atomic"
)

type streamCounts struct {
	mu       sync.Mutex
	blocking map[string]int
}

func (c *streamCounts) change(sandboxID string, delta int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blocking == nil {
		c.blocking = map[string]int{}
	}
	c.blocking[sandboxID] += delta
	if c.blocking[sandboxID] <= 0 {
		delete(c.blocking, sandboxID)
	}
}

func (c *streamCounts) open(sandboxID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.blocking[sandboxID]
}

type countedConn struct {
	net.Conn
	sandboxID string
	counts    *streamCounts
	released  atomic.Bool
}

func (c *streamCounts) track(sandboxID string, conn net.Conn) *countedConn {
	c.change(sandboxID, 1)
	return &countedConn{Conn: conn, sandboxID: sandboxID, counts: c}
}

func (c *countedConn) release() {
	if c.released.CompareAndSwap(false, true) {
		c.counts.change(c.sandboxID, -1)
	}
}

func (c *countedConn) Close() error {
	c.release()
	return c.Conn.Close()
}

func markReattachable(conn net.Conn) {
	switch c := conn.(type) {
	case *countedConn:
		c.release()
	case interface{ Unwrap() net.Conn }:
		markReattachable(c.Unwrap())
	}
}

func (h *Hub) OpenStreams(sandboxID string) int {
	return h.streams.open(sandboxID)
}
