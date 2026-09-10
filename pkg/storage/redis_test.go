package storage

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func redisTestConfig() RedisConfig {
	return RedisConfig{Addr: "localhost:6379", PoolSize: 2, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, PoolTimeout: time.Second, PingTimeout: time.Second}
}

func TestRedisValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*RedisConfig)
	}{
		{"empty address", func(c *RedisConfig) { c.Addr = "" }},
		{"credentials in address", func(c *RedisConfig) { c.Addr = "user:secret@host:6379" }},
		{"bad port", func(c *RedisConfig) { c.Addr = "localhost:0" }},
		{"negative database", func(c *RedisConfig) { c.DB = -1 }},
		{"unbounded pool", func(c *RedisConfig) { c.PoolSize = 0 }},
		{"idle exceeds pool", func(c *RedisConfig) { c.MinIdleConns = 3 }},
		{"missing dial timeout", func(c *RedisConfig) { c.DialTimeout = 0 }},
		{"unbounded read", func(c *RedisConfig) { c.ReadTimeout = -1 }},
		{"unbounded write", func(c *RedisConfig) { c.WriteTimeout = -1 }},
		{"missing pool timeout", func(c *RedisConfig) { c.PoolTimeout = 0 }},
		{"missing ping timeout", func(c *RedisConfig) { c.PingTimeout = 0 }},
		{"negative lifetime", func(c *RedisConfig) { c.ConnMaxLifetime = -1 }},
		{"insecure TLS", func(c *RedisConfig) { c.TLSConfig = &tls.Config{InsecureSkipVerify: true} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := redisTestConfig()
			tt.change(&cfg)
			client, err := OpenRedis(context.Background(), &cfg)
			if client != nil || !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("client=%v err=%v", client, err)
			}
		})
	}
	if _, err := OpenRedis(context.Background(), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil config: %v", err)
	}
	cfg := redisTestConfig()
	if _, err := OpenRedis(nil, &cfg); !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenRedis(ctx, &cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
}

func TestRedisOptionsBoundPoolAndPreserveTLSContext(t *testing.T) {
	t.Parallel()
	cfg := redisTestConfig()
	cfg.TLSConfig = &tls.Config{ServerName: "localhost"}
	opts, err := redisOptions(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if opts.MaxActiveConns != cfg.PoolSize || !opts.ContextTimeoutEnabled || opts.MaxRetries != -1 {
		t.Fatal("pool, context or write retry policy is not explicit")
	}
	if opts.TLSConfig == cfg.TLSConfig || cfg.TLSConfig.MinVersion != 0 || opts.TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Fatal("TLS config was mutated or not hardened")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := opts.Dialer(ctx, "tcp", cfg.Addr); !errors.Is(err, context.Canceled) {
		t.Fatalf("TLS dial ignored cancellation: %v", err)
	}
}

func TestRedisFailedPingClosesClient(t *testing.T) {
	t.Parallel()
	cfg := redisTestConfig()
	dialErr := errors.New("dial echoed secret-for-test")
	var opened *redis.Client
	client, err := openRedis(context.Background(), &cfg, func(opts *redis.Options) *redis.Client {
		// Exercise the real client/pool with a failing dialer, without a server.
		opts.DialerRetries = 1
		opts.Dialer = func(context.Context, string, string) (net.Conn, error) { return nil, dialErr }
		opened = redis.NewClient(opts)
		return opened
	})
	if client != nil || !errors.Is(err, dialErr) {
		t.Fatalf("client=%v err=%v", client, err)
	}
	if strings.Contains(err.Error(), "secret-for-test") {
		t.Fatal("failure exposed credentials")
	}
	if err := opened.Ping(context.Background()).Err(); !errors.Is(err, redis.ErrClosed) {
		t.Fatalf("failed initialization left the client open: %v", err)
	}
}
