package server

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/gucooing/gateapi/apps/proxy/execution"
)

// Connections owns shutdown of hijacked transport connections, which net/http
// does not close. Register the underlying transport, never a protocol close
// callback that waits for a WebSocket close handshake or a reader goroutine.
// Read/write and ordinary disconnection remain the protocol owner's concern.
type Connections struct {
	mu          sync.Mutex
	stopping    bool
	nextID      uint64
	connections map[uint64]net.Conn
}

func NewConnections() *Connections {
	return &Connections{connections: make(map[uint64]net.Conn)}
}

// Register transfers shutdown ownership on success. On failure the caller
// must close conn. The returned removal function is idempotent; the protocol
// owner calls it after closing a normally disconnected connection. Each new
// call on a registered connection must still pass execution.Manager.Begin.
func (c *Connections) Register(conn net.Conn) (func(), error) {
	if conn == nil {
		return nil, errors.New("proxy connection is nil")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return nil, execution.ErrStopping
	}
	c.nextID++
	id := c.nextID
	c.connections[id] = conn
	return func() {
		c.mu.Lock()
		delete(c.connections, id)
		c.mu.Unlock()
	}, nil
}

// StopAccepting prevents a late upgrade from escaping shutdown ownership.
func (c *Connections) StopAccepting() {
	c.mu.Lock()
	c.stopping = true
	c.mu.Unlock()
}

// Close is called after executions have drained. It removes all registrations
// under the lock and closes transports outside it. Expiring transport I/O
// first unblocks readers/writers and avoids waiting for protocol handshakes.
func (c *Connections) Close() error {
	c.mu.Lock()
	c.stopping = true
	connections := c.connections
	c.connections = nil
	c.mu.Unlock()

	var errs []error
	for _, conn := range connections {
		_ = conn.SetDeadline(time.Now())
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
