// Package execution owns the lifetime of calls accepted by this proxy instance.
package execution

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/gucooing/gateapi/pkg/identity"
)

var ErrStopping = errors.New("proxy is stopping")

// Manager tracks executions, including calls whose client has disconnected.
// It does not run application work or own protocol messages.
type Manager struct {
	mu          sync.Mutex
	maxDuration time.Duration
	active      int
	stopping    bool
	drained     chan struct{}
}

func NewManager(maxDuration time.Duration) (*Manager, error) {
	if maxDuration <= 0 {
		return nil, errors.New("proxy execution max duration must be positive")
	}
	return &Manager{maxDuration: maxDuration, drained: make(chan struct{})}, nil
}

// Begin is the admission gate for every call, including later calls on an
// existing WebSocket. The execution retains request metadata but inherits
// neither client cancellation nor the client's deadline. Each call receives
// a fresh platform request ID, available through identity.RequestID.
//
// The caller owns the work: pass the returned context to all execution I/O and
// defer complete until execution and output have exited. Deadline expiry
// cancels the work; it is not proof that work has stopped using shared clients.
// Complete is safe to call repeatedly and concurrently.
func (m *Manager) Begin(ctx context.Context) (context.Context, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return nil, nil, ErrStopping
	}
	requestID, err := identity.NewRequestID()
	if err != nil {
		return nil, nil, err
	}
	ctx = identity.WithRequestID(context.WithoutCancel(ctx), requestID)
	ctx, cancel := context.WithTimeout(ctx, m.maxDuration)
	m.active++
	complete := sync.OnceFunc(func() {
		cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.active--
		if m.stopping && m.active == 0 {
			close(m.drained)
		}
	})
	return ctx, complete, nil
}

// Stop atomically seals Begin and returns the completion signal. Waiting never
// holds the admission lock, and stopping does not cancel accepted executions.
// Their existing deadlines remain unchanged. Repeated calls return the same
// signal, which closes after every execution owner calls complete.
func (m *Manager) Stop() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stopping {
		m.stopping = true
		if m.active == 0 {
			close(m.drained)
		}
	}
	return m.drained
}
