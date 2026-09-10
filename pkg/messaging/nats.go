package messaging

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// natsConnection describes only the transport lifecycle that Client owns.
type natsConnection interface {
	Drain() error
	Close()
	IsClosed() bool
}

// Client owns its connection and shutdown callbacks. It is safe for concurrent
// use and must not be copied. Construct it with Connect.
type Client struct {
	conn      natsConnection
	js        jetstream.JetStream
	closed    chan struct{}
	drainOnce sync.Once
	mu        sync.Mutex
	draining  bool
	drainErr  error
}

// Connect bounds initial DNS, TCP and NATS/TLS handshakes with ctx and
// ConnectTimeout. Startup cancellation is detached after a successful connection
// so it does not cancel future reconnects. No streams or consumers are created,
// and no account-management permissions are required at connection time.
func Connect(ctx context.Context, cfg *Config) (*Client, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("messaging: connect: %w", err)
	}
	c := &Client{closed: make(chan struct{})}
	opts, err := connectionOptions(cfg, c)
	if err != nil {
		return nil, &operationError{op: "configure connection", cause: err}
	}
	startCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	dialer := newStartupDialer(startCtx, cfg.ConnectTimeout)
	opts.CustomDialer = dialer
	conn, err := opts.Connect()
	dialer.detach()
	if ctxErr := startCtx.Err(); ctxErr != nil {
		if conn != nil {
			conn.Close()
		}
		return nil, fmt.Errorf("messaging: connect: %w", ctxErr)
	}
	if err != nil {
		return nil, &operationError{op: "connect", cause: err}
	}
	c.conn = conn
	js, err := jetstream.New(conn)
	if err != nil {
		conn.Close()
		return nil, &operationError{op: "initialize JetStream", cause: err}
	}
	c.js = js
	return c, nil
}

func connectionOptions(cfg *Config, c *Client) (nats.Options, error) {
	opts := nats.GetDefaultOptions()
	opts.Servers = append([]string(nil), cfg.URLs...)
	opts.Name = cfg.Name
	opts.Timeout = cfg.ConnectTimeout
	opts.DrainTimeout = cfg.DrainTimeout
	opts.AllowReconnect = cfg.MaxReconnects > 0
	opts.MaxReconnect = cfg.MaxReconnects
	opts.ReconnectWait = cfg.ReconnectWait
	opts.ReconnectBufSize = cfg.ReconnectBufferSize
	if opts.ReconnectBufSize == 0 {
		opts.ReconnectBufSize = -1
	}
	// Leave DNS to the context-aware dialer, including during reconnection.
	opts.SkipHostLookup = true
	opts.ClosedCB = func(_ *nats.Conn) { close(c.closed) }
	opts.AsyncErrorCB = func(_ *nats.Conn, _ *nats.Subscription, err error) { c.recordDrainError(err) }
	opts.DisconnectedErrCB = func(_ *nats.Conn, err error) { c.recordDrainError(err) }
	if cfg.TLSConfig != nil {
		opts.Secure = true
		opts.TLSConfig = cfg.TLSConfig.Clone()
		if opts.TLSConfig.MinVersion == 0 {
			opts.TLSConfig.MinVersion = tls.VersionTLS12
		}
	}
	if cfg.CredentialsFile != "" {
		if err := nats.UserCredentials(cfg.CredentialsFile)(&opts); err != nil {
			return opts, err
		}
	}
	if cfg.Token != "" {
		if err := nats.Token(cfg.Token)(&opts); err != nil {
			return opts, err
		}
	}
	return opts, nil
}

func (c *Client) recordDrainError(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.draining && c.drainErr == nil {
		c.drainErr = err
	}
}

// JetStream returns the native API, including consumer configuration, Fetch,
// Consume and explicit acknowledgements. A nil/zero Client returns nil.
// Its underlying connection's closed/error callbacks are owned by Client.
// Stream provisioning and stopping/waiting for native consumers belong to the
// caller; drain those consumers before calling Client.Drain.
func (c *Client) JetStream() jetstream.JetStream {
	if c == nil {
		return nil
	}
	return c.js
}

// Publish waits for the server's JetStream acknowledgement. messageID must be
// the original event ID on every retry, including an uncertain acknowledgement.
// The component never creates IDs or automatically retries a publish. Native
// JetStream deduplication is bounded by the stream's duplicate window and does
// not replace a consumer's transactional business deduplication.
func (c *Client) Publish(ctx context.Context, subject string, data []byte, messageID string) (*jetstream.PubAck, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if c == nil || c.conn == nil || c.js == nil || c.conn.IsClosed() {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("messaging: publish: %w", err)
	}
	if !validSubject(subject) {
		return nil, fmt.Errorf("%w: subject must be a concrete NATS subject", ErrInvalidMessage)
	}
	if strings.TrimSpace(messageID) == "" || strings.ContainsFunc(messageID, unicode.IsControl) {
		return nil, fmt.Errorf("%w: messageID must be nonempty and contain no control characters", ErrInvalidMessage)
	}
	msg := &nats.Msg{Subject: subject, Data: data, Header: nats.Header{jetstream.MsgIDHeader: []string{messageID}}}
	ack, err := c.js.PublishMsg(ctx, msg, jetstream.WithRetryAttempts(0))
	if err != nil {
		return nil, &operationError{op: "publish", cause: err}
	}
	return ack, nil
}

func validSubject(subject string) bool {
	if subject == "" || strings.ContainsAny(subject, "*>") || strings.ContainsFunc(subject, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	for _, token := range strings.Split(subject, ".") {
		if token == "" {
			return false
		}
	}
	return true
}

// Drain starts NATS drain once and waits for its closed callback. It preserves
// drain failures, including asynchronous drain timeout. Canceling ctx forcibly
// closes the connection and returns the context error. The configured native
// DrainTimeout bounds subscription drain; a caller deadline also bounds the
// subsequent native publisher flush. Repeated calls wait for the same shutdown.
func (c *Client) Drain(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if c == nil || c.conn == nil || c.closed == nil {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		c.conn.Close()
		return fmt.Errorf("messaging: drain: %w", err)
	}
	c.drainOnce.Do(func() {
		c.mu.Lock()
		c.draining = true
		c.mu.Unlock()
		if err := c.conn.Drain(); err != nil && !errors.Is(err, nats.ErrConnectionClosed) {
			c.mu.Lock()
			if c.drainErr == nil {
				c.drainErr = err
			}
			c.mu.Unlock()
			c.conn.Close()
		}
	})
	select {
	case <-c.closed:
		c.mu.Lock()
		err := c.drainErr
		c.mu.Unlock()
		if err != nil {
			return &operationError{op: "drain", cause: err}
		}
		return nil
	case <-ctx.Done():
		c.conn.Close()
		return fmt.Errorf("messaging: drain: %w", ctx.Err())
	}
}

// Close immediately closes the connection without draining. It is safe to call
// repeatedly or on a nil/zero Client. Use Drain for graceful shutdown.
func (c *Client) Close() error {
	if c != nil && c.conn != nil {
		c.conn.Close()
	}
	return nil
}
