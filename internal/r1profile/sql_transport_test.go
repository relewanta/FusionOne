package r1profile

import (
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPrimaryTransportBoundsBlackholedReadAndWrite(t *testing.T) {
	for _, write := range []bool{false, true} {
		a, b := net.Pipe()
		c := &primaryConn{Conn: a, budget: 20 * time.Millisecond}
		result := make(chan error, 1)
		go func() {
			var err error
			if write {
				_, err = c.Write([]byte("x"))
			} else {
				_, err = c.Read(make([]byte, 1))
			}
			result <- err
		}()
		select {
		case err := <-result:
			var timeout net.Error
			require.ErrorAs(t, err, &timeout)
			require.True(t, timeout.Timeout())
		case <-time.After(time.Second):
			t.Error("transport did not bound a stalled socket")
		}
		a.Close()
		b.Close()
	}
}

func TestPrimaryTransportPreservesAndClearsExplicitDeadlines(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &primaryConn{Conn: a, budget: time.Second}
	require.NoError(t, c.SetDeadline(time.Unix(1, 0)))
	_, err := c.Read(make([]byte, 1))
	require.Error(t, err)
	_, err = c.Write([]byte("x"))
	require.Error(t, err)
	require.NoError(t, c.SetDeadline(time.Time{}))
	go func() { _, _ = b.Write([]byte("x")) }()
	buf := make([]byte, 1)
	_, err = c.Read(buf)
	require.NoError(t, err)
	require.Equal(t, []byte("x"), buf)
}
