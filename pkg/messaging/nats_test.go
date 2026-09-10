package messaging

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func messagingTestConfig() Config {
	return Config{URLs: []string{"nats://localhost:4222"}, ConnectTimeout: time.Second, ReconnectWait: time.Second, MaxReconnects: 2, ReconnectBufferSize: 1024, DrainTimeout: time.Second}
}

func TestConfigValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"no servers", func(c *Config) { c.URLs = nil }},
		{"invalid scheme", func(c *Config) { c.URLs = []string{"http://localhost"} }},
		{"embedded credentials", func(c *Config) { c.URLs = []string{"nats://user:secret-for-test@localhost"} }},
		{"port out of range", func(c *Config) { c.URLs = []string{"nats://localhost:65536"} }},
		{"query", func(c *Config) { c.URLs = []string{"nats://localhost?token=secret-for-test"} }},
		{"conflicting credentials", func(c *Config) { c.Token = "secret-for-test"; c.CredentialsFile = "client.creds" }},
		{"unbounded connect", func(c *Config) { c.ConnectTimeout = 0 }},
		{"unbounded reconnect", func(c *Config) { c.MaxReconnects = -1 }},
		{"negative buffer", func(c *Config) { c.ReconnectBufferSize = -1 }},
		{"missing reconnect wait", func(c *Config) { c.ReconnectWait = 0 }},
		{"unbounded drain", func(c *Config) { c.DrainTimeout = 0 }},
		{"unverified TLS", func(c *Config) { c.TLSConfig = &tls.Config{InsecureSkipVerify: true} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := messagingTestConfig()
			tt.change(&cfg)
			c, err := Connect(context.Background(), &cfg)
			if c != nil || !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("client=%v err=%v", c, err)
			}
			if strings.Contains(err.Error(), "secret-for-test") {
				t.Fatal("configuration error exposed credentials")
			}
		})
	}
	if _, err := Connect(context.Background(), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil config: %v", err)
	}
	cfg := messagingTestConfig()
	if _, err := Connect(nil, &cfg); !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Connect(ctx, &cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
}

func TestConnectionOptionsDisableReconnectAndBuffer(t *testing.T) {
	t.Parallel()
	cfg := messagingTestConfig()
	cfg.MaxReconnects, cfg.ReconnectBufferSize = 0, 0
	cfg.TLSConfig = &tls.Config{ServerName: "localhost"}
	c := &Client{closed: make(chan struct{})}
	opts, err := connectionOptions(&cfg, c)
	if err != nil {
		t.Fatal(err)
	}
	if opts.AllowReconnect || opts.ReconnectBufSize != -1 || !opts.SkipHostLookup {
		t.Fatal("zero limits or context-aware DNS were lost")
	}
	cfg.URLs[0] = "nats://changed:4222"
	if opts.Servers[0] != "nats://localhost:4222" || opts.TLSConfig == cfg.TLSConfig || cfg.TLSConfig.MinVersion != 0 {
		t.Fatal("connection configuration aliases caller-owned values")
	}
}

func TestPublishPreservesEventIDContextAndAck(t *testing.T) {
	t.Parallel()
	ack := &jetstream.PubAck{Stream: "test", Sequence: 4}
	publisher := &testJetStream{ack: ack}
	conn := &testNATSConnection{closed: make(chan struct{}), started: make(chan struct{}, 1)}
	c := &Client{conn: conn, js: publisher}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for range 2 {
		got, err := c.Publish(ctx, "test.events", []byte("payload"), "original-event-id")
		if err != nil || got != ack {
			t.Fatalf("ack=%v err=%v", got, err)
		}
	}
	if publisher.ctx != ctx || len(publisher.messages) != 2 {
		t.Fatal("context or publish count changed")
	}
	for _, msg := range publisher.messages {
		if msg.Subject != "test.events" || string(msg.Data) != "payload" || msg.Header.Get(jetstream.MsgIDHeader) != "original-event-id" {
			t.Fatal("publish changed message identity or payload")
		}
	}
	publisher.err = nats.ErrNoResponders
	if _, err := c.Publish(ctx, "test.events", nil, "original-event-id"); !errors.Is(err, nats.ErrNoResponders) {
		t.Fatalf("publish failure identity lost: %v", err)
	}
}

func TestPublishRejectsInvalidMessageAndCanceledContext(t *testing.T) {
	t.Parallel()
	publisher := &testJetStream{}
	c := &Client{conn: &testNATSConnection{}, js: publisher}
	tests := []struct{ name, subject, id string }{
		{"empty subject", "", "event"}, {"wildcard", "test.*", "event"},
		{"empty token", "test..event", "event"}, {"whitespace", "test. event", "event"},
		{"empty ID", "test.events", ""}, {"header injection", "test.events", "event\r\nOther: value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := c.Publish(context.Background(), tt.subject, nil, tt.id); !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("invalid message accepted: %v", err)
			}
		})
	}
	if _, err := c.Publish(nil, "test.events", nil, "event"); !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Publish(ctx, "test.events", nil, "event"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
	if len(publisher.messages) != 0 {
		t.Fatal("invalid or canceled message reached JetStream")
	}
}

func TestDrainWaitsForCloseAndReportsFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		err          error
		disconnected bool
	}{
		{name: "success"},
		{name: "async timeout", err: nats.ErrDrainTimeout},
		{name: "disconnect", err: errors.New("transport disconnected"), disconnected: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			closed := make(chan struct{})
			conn := &testNATSConnection{closed: closed, started: make(chan struct{}, 1)}
			c := &Client{conn: conn, closed: closed}
			cfg := messagingTestConfig()
			opts, err := connectionOptions(&cfg, c)
			if err != nil {
				t.Fatal(err)
			}
			// A recovered error before shutdown must not poison a later clean drain.
			opts.AsyncErrorCB(nil, nil, nats.ErrSlowConsumer)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- c.Drain(ctx) }()
			select {
			case <-conn.started:
			case <-ctx.Done():
				t.Fatal("drain did not start")
			}
			select {
			case err := <-result:
				t.Fatalf("drain returned before connection closed: %v", err)
			default:
			}
			if tt.disconnected {
				opts.DisconnectedErrCB(nil, tt.err)
			} else {
				opts.AsyncErrorCB(nil, nil, tt.err)
			}
			conn.Close()
			if err := <-result; !errors.Is(err, tt.err) {
				t.Fatalf("drain error lost: %v", err)
			}
			if err := c.Drain(ctx); !errors.Is(err, tt.err) {
				t.Fatalf("repeat drain error lost: %v", err)
			}
			if conn.drainCalls.Load() != 1 {
				t.Fatal("drain started more than once")
			}
		})
	}
}

func TestDrainCancellationClosesConnection(t *testing.T) {
	t.Parallel()
	closed := make(chan struct{})
	conn := &testNATSConnection{closed: closed, started: make(chan struct{}, 1)}
	c := &Client{conn: conn, closed: closed}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- c.Drain(ctx) }()
	select {
	case <-conn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("drain did not start")
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error lost: %v", err)
	}
	if !conn.IsClosed() {
		t.Fatal("cancellation did not close the connection")
	}
}

func TestNilAndZeroClient(t *testing.T) {
	t.Parallel()
	for _, c := range []*Client{nil, {}} {
		if c.JetStream() != nil {
			t.Fatal("uninitialized JetStream is non-nil")
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if err := c.Drain(context.Background()); !errors.Is(err, ErrClosed) {
			t.Fatalf("drain: %v", err)
		}
		if _, err := c.Publish(context.Background(), "test.events", nil, "event"); !errors.Is(err, ErrClosed) {
			t.Fatalf("publish: %v", err)
		}
	}
}

type testJetStream struct {
	jetstream.JetStream
	ctx      context.Context
	messages []*nats.Msg
	ack      *jetstream.PubAck
	err      error
}

func (j *testJetStream) PublishMsg(ctx context.Context, msg *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	j.ctx = ctx
	j.messages = append(j.messages, msg)
	return j.ack, j.err
}

type testNATSConnection struct {
	closed     chan struct{}
	started    chan struct{}
	closeOnce  sync.Once
	isClosed   atomic.Bool
	drainCalls atomic.Int32
}

func (c *testNATSConnection) Drain() error { c.drainCalls.Add(1); c.started <- struct{}{}; return nil }
func (c *testNATSConnection) Close() {
	c.closeOnce.Do(func() { c.isClosed.Store(true); close(c.closed) })
}
func (c *testNATSConnection) IsClosed() bool { return c.isClosed.Load() }
