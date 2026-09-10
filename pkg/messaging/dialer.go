package messaging

import (
	"context"
	"net"
	"sync"
	"time"
)

// startupDialer closes the actual socket when initial context cancellation
// interrupts the NATS handshake. detach removes those cancellation callbacks
// before the startup context is released; reconnect uses only the dial timeout.
type startupDialer struct {
	netDialer net.Dialer
	mu        sync.Mutex
	initial   func(string, string) (net.Conn, error)
	stops     []func() bool
}

func newStartupDialer(ctx context.Context, timeout time.Duration) *startupDialer {
	d := &startupDialer{netDialer: net.Dialer{Timeout: timeout}}
	d.initial = func(network, address string) (net.Conn, error) {
		conn, err := d.netDialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		if d.initial != nil {
			d.stops = append(d.stops, context.AfterFunc(ctx, func() { _ = conn.Close() }))
		}
		d.mu.Unlock()
		return conn, nil
	}
	return d
}

func (d *startupDialer) Dial(network, address string) (net.Conn, error) {
	d.mu.Lock()
	initial := d.initial
	d.mu.Unlock()
	if initial != nil {
		return initial(network, address)
	}
	return d.netDialer.Dial(network, address)
}

func (d *startupDialer) detach() {
	d.mu.Lock()
	d.initial = nil
	stops := d.stops
	d.stops = nil
	d.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}
