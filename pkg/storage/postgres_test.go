package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func postgresTestConfig() PostgresConfig {
	return PostgresConfig{DSN: "postgres://test:secret-for-test@localhost/test?sslmode=disable", MaxOpenConns: 2, MaxIdleConns: 1, PingTimeout: time.Second}
}

func TestPostgresValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*PostgresConfig)
	}{
		{"empty DSN", func(c *PostgresConfig) { c.DSN = " " }},
		{"unbounded pool", func(c *PostgresConfig) { c.MaxOpenConns = 0 }},
		{"negative idle count", func(c *PostgresConfig) { c.MaxIdleConns = -1 }},
		{"idle exceeds pool", func(c *PostgresConfig) { c.MaxIdleConns = 3 }},
		{"negative idle time", func(c *PostgresConfig) { c.ConnMaxIdleTime = -1 }},
		{"negative lifetime", func(c *PostgresConfig) { c.ConnMaxLifetime = -1 }},
		{"missing ping timeout", func(c *PostgresConfig) { c.PingTimeout = 0 }},
		{"invalid DSN with secret", func(c *PostgresConfig) { c.DSN = "postgres://test:secret-for-test@localhost:notaport/db" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := postgresTestConfig()
			tt.change(&cfg)
			db, err := OpenPostgres(context.Background(), &cfg)
			if db != nil || !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("db=%v err=%v", db, err)
			}
			if strings.Contains(err.Error(), "secret-for-test") {
				t.Fatal("configuration error exposed credentials")
			}
		})
	}
	if _, err := OpenPostgres(context.Background(), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil config: %v", err)
	}
	cfg := postgresTestConfig()
	if _, err := OpenPostgres(nil, &cfg); !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenPostgres(ctx, &cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
}

func TestPostgresFailedPingClosesPool(t *testing.T) {
	t.Parallel()
	pingErr := errors.New("upstream echoed secret-for-test")
	closeErr := errors.New("close echoed secret-for-test")
	cfg := postgresTestConfig()
	cfg.PingTimeout = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	conn := &postgresTestConn{pingErr: pingErr, closeErr: closeErr}
	var opened *sql.DB
	db, err := openPostgres(ctx, &cfg, func(pgx.ConnConfig) *sql.DB {
		opened = sql.OpenDB(postgresTestConnector{conn})
		return opened
	})
	if db != nil || !errors.Is(err, pingErr) || !errors.Is(err, closeErr) {
		t.Fatalf("db=%v err=%v", db, err)
	}
	if strings.Contains(err.Error(), "secret-for-test") {
		t.Fatal("failure exposed credentials")
	}
	if !conn.deadline.Equal(deadline) {
		t.Fatal("ping did not preserve the caller's earlier deadline")
	}
	if conn.closed.Load() != 1 || opened.Stats().OpenConnections != 0 {
		t.Fatal("failed initialization leaked its connection")
	}
	if err := opened.PingContext(ctx); err == nil {
		t.Fatal("failed initialization returned an open pool")
	}
}

// This driver verifies database/sql lifecycle behavior without PostgreSQL.
type postgresTestConnector struct{ conn *postgresTestConn }

func (c postgresTestConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c postgresTestConnector) Driver() driver.Driver                        { return postgresTestDriver{c.conn} }

type postgresTestDriver struct{ conn *postgresTestConn }

func (d postgresTestDriver) Open(string) (driver.Conn, error) { return d.conn, nil }

type postgresTestConn struct {
	pingErr  error
	closeErr error
	deadline time.Time
	closed   atomic.Int32
}

func (c *postgresTestConn) Ping(ctx context.Context) error {
	c.deadline, _ = ctx.Deadline()
	return c.pingErr
}
func (c *postgresTestConn) Close() error                        { c.closed.Add(1); return c.closeErr }
func (c *postgresTestConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not used") }
func (c *postgresTestConn) Begin() (driver.Tx, error)           { return nil, errors.New("not used") }
