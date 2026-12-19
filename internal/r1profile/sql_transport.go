package r1profile

import (
	"context"
	"net"
	"sync"
	"time"
)

// lib/pq cancellation opens a second connection and waits for the server's
// response. Context cancellation alone cannot drain a blackholed server. Bound
// socket stalls, including that cancellation connection, using the existing
// primary-connect budget. An I/O error never proves a SQL write rolled back.
const primaryIOBudget = 5 * time.Second

type primaryDialer struct {
	ioBudget time.Duration
}

func (d primaryDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}
func (d primaryDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return d.DialContext(ctx, network, address)
}
func (d primaryDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: primaryIOBudget}
	c, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	budget := d.ioBudget
	if budget <= 0 {
		budget = primaryIOBudget
	}
	return &primaryConn{Conn: c, budget: budget}, nil
}

type primaryConn struct {
	net.Conn
	mu                          sync.Mutex
	budget                      time.Duration
	readDeadline, writeDeadline time.Time
}

func (c *primaryConn) deadline(explicit time.Time) time.Time {
	d := time.Now().Add(c.budget)
	if !explicit.IsZero() && explicit.Before(d) {
		return explicit
	}
	return d
}
func (c *primaryConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	err := c.Conn.SetReadDeadline(c.deadline(c.readDeadline))
	c.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}
func (c *primaryConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	err := c.Conn.SetWriteDeadline(c.deadline(c.writeDeadline))
	c.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}
func (c *primaryConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readDeadline, c.writeDeadline = t, t
	return c.Conn.SetDeadline(t)
}
func (c *primaryConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readDeadline = t
	return c.Conn.SetReadDeadline(t)
}
func (c *primaryConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeDeadline = t
	return c.Conn.SetWriteDeadline(t)
}
