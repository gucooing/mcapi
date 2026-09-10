package server

import (
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gucooing/gateapi/apps/proxy/execution"
)

type countedConn struct {
	net.Conn
	closes  atomic.Int32
	onClose func()
}

func (c *countedConn) Close() error {
	c.closes.Add(1)
	if c.onClose != nil {
		c.onClose()
	}
	return c.Conn.Close()
}

func TestConnectionsRemovalIsIdempotentAndCloseDoesNotHoldLock(t *testing.T) {
	connections := NewConnections()
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	conn := &countedConn{Conn: local}
	remove, err := connections.Register(conn)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 16 {
		group.Go(remove)
	}
	group.Wait()
	if err := connections.Close(); err != nil {
		t.Fatal(err)
	}
	if conn.closes.Load() != 0 {
		t.Fatal("removed connection was closed")
	}
	if _, err := connections.Register(conn); !errors.Is(err, execution.ErrStopping) {
		t.Fatalf("Register after Close: %v", err)
	}

	connections = NewConnections()
	remove, err = connections.Register(conn)
	if err != nil {
		t.Fatal(err)
	}
	conn.onClose = remove
	closed := make(chan error, 1)
	go func() { closed <- connections.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close held registry lock while closing transport")
	}
	if err := connections.Close(); err != nil {
		t.Fatal(err)
	}
	remove()
	if conn.closes.Load() != 1 {
		t.Fatal("transport closed more than once")
	}
}

func TestConnectionsCloseUnblocksTransportIO(t *testing.T) {
	connections := NewConnections()
	local, peer := net.Pipe()
	defer peer.Close()
	defer local.Close()
	remove, err := connections.Register(local)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	completed := make(chan error, 2)
	go func() { _, err := local.Read(make([]byte, 1)); completed <- err }()
	go func() { _, err := local.Write([]byte("x")); completed <- err }()
	connections.StopAccepting()
	if _, err := connections.Register(peer); !errors.Is(err, execution.ErrStopping) {
		t.Fatalf("late connection accepted: %v", err)
	}
	if err := connections.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case err := <-completed:
			if err == nil {
				t.Fatal("I/O was not interrupted")
			}
		case <-time.After(time.Second):
			t.Fatal("connection close left blocked I/O")
		}
	}
}
