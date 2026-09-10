package storage

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisConfig configures one Redis endpoint. PoolSize is also the hard maximum
// number of active pooled connections. All operation timeouts must be positive.
// Zero connection idle time or lifetime disables the corresponding expiry.
// TLSConfig is cloned before use; nil selects a plain TCP connection.
type RedisConfig struct {
	Addr            string
	Username        string
	Password        string
	DB              int
	TLSConfig       *tls.Config
	PoolSize        int
	MinIdleConns    int
	DialTimeout     time.Duration
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	PoolTimeout     time.Duration
	ConnMaxIdleTime time.Duration
	ConnMaxLifetime time.Duration
	PingTimeout     time.Duration
}

// OpenRedis pings the configured client with the caller's context. A failed
// initialization closes the client; the caller owns Client.Close on success.
func OpenRedis(ctx context.Context, cfg *RedisConfig) (*redis.Client, error) {
	return openRedis(ctx, cfg, redis.NewClient)
}

func openRedis(ctx context.Context, cfg *RedisConfig, open func(*redis.Options) *redis.Client) (*redis.Client, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	opts, err := redisOptions(cfg)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("storage: redis open: %w", err)
	}
	client := open(opts)
	pingCtx, cancel := context.WithTimeout(ctx, cfg.PingTimeout)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		pingErr := &connectionError{op: "redis ping", cause: err}
		if closeErr := client.Close(); closeErr != nil {
			return nil, errors.Join(pingErr, &connectionError{op: "redis close after failed ping", cause: closeErr})
		}
		return nil, pingErr
	}
	return client, nil
}

func redisOptions(cfg *RedisConfig) (*redis.Options, error) {
	if err := validateRedis(cfg); err != nil {
		return nil, err
	}
	var tlsConfig *tls.Config
	if cfg.TLSConfig != nil {
		tlsConfig = cfg.TLSConfig.Clone()
		if tlsConfig.MinVersion == 0 {
			tlsConfig.MinVersion = tls.VersionTLS12
		}
	}
	idleTime := cfg.ConnMaxIdleTime
	if idleTime == 0 {
		// go-redis treats zero as its default rather than disabling expiry.
		idleTime = -1
	}
	opts := &redis.Options{
		Addr: cfg.Addr, Username: cfg.Username, Password: cfg.Password, DB: cfg.DB,
		TLSConfig: tlsConfig, PoolSize: cfg.PoolSize, MaxActiveConns: cfg.PoolSize,
		MaxIdleConns: cfg.PoolSize, MinIdleConns: cfg.MinIdleConns,
		DialTimeout: cfg.DialTimeout, ReadTimeout: cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout, PoolTimeout: cfg.PoolTimeout,
		ConnMaxIdleTime: idleTime, ConnMaxLifetime: cfg.ConnMaxLifetime,
		ContextTimeoutEnabled: true,
		// Do not replay an uncertain write behind the caller's back.
		MaxRetries: -1,
	}
	// go-redis's default TLS dialer does not use DialContext for its handshake.
	// Use the same context for TCP, DNS and TLS establishment.
	dialer := &net.Dialer{Timeout: cfg.DialTimeout}
	if tlsConfig == nil {
		opts.Dialer = dialer.DialContext
	} else {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsConfig}
		opts.Dialer = tlsDialer.DialContext
	}
	return opts, nil
}

func validateRedis(cfg *RedisConfig) error {
	var field string
	switch {
	case cfg == nil:
		field = "redis config is nil"
	case !validRedisAddress(cfg.Addr):
		field = "redis Addr must be host:port with a port between 1 and 65535"
	case cfg.DB < 0:
		field = "redis DB must not be negative"
	case cfg.PoolSize <= 0:
		field = "redis PoolSize must be positive"
	case cfg.MinIdleConns < 0 || cfg.MinIdleConns > cfg.PoolSize:
		field = "redis MinIdleConns must be between zero and PoolSize"
	case cfg.DialTimeout <= 0 || cfg.ReadTimeout <= 0 || cfg.WriteTimeout <= 0 || cfg.PoolTimeout <= 0 || cfg.PingTimeout <= 0:
		field = "redis dial, read, write, pool and ping timeouts must be positive"
	case cfg.ConnMaxIdleTime < 0 || cfg.ConnMaxLifetime < 0:
		field = "redis connection idle time and lifetime must not be negative"
	case cfg.TLSConfig != nil && (cfg.TLSConfig.InsecureSkipVerify || (cfg.TLSConfig.MinVersion != 0 && cfg.TLSConfig.MinVersion < tls.VersionTLS12) || (cfg.TLSConfig.MaxVersion != 0 && cfg.TLSConfig.MaxVersion < max(tls.VersionTLS12, cfg.TLSConfig.MinVersion))):
		field = "redis TLS must verify the server and allow TLS 1.2 or newer"
	default:
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidConfig, field)
}

func validRedisAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || strings.ContainsAny(host, "@/\\ \t\r\n") {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}
