package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// PostgresConfig is independent of application configuration and protobufs.
// MaxOpenConns and PingTimeout must be positive. Zero MaxIdleConns disables
// idle retention; zero idle time or lifetime disables the corresponding expiry.
// DSN follows pgx syntax, including PostgreSQL TLS settings.
type PostgresConfig struct {
	DSN             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxIdleTime time.Duration
	ConnMaxLifetime time.Duration
	PingTimeout     time.Duration
}

// OpenPostgres configures a bounded database/sql pool and pings it before
// returning. On failure the pool is closed. The caller owns DB.Close on success.
// The returned DB can be passed directly to Ent's dialect/sql.OpenDB.
func OpenPostgres(ctx context.Context, cfg *PostgresConfig) (*sql.DB, error) {
	return openPostgres(ctx, cfg, func(c pgx.ConnConfig) *sql.DB { return stdlib.OpenDB(c) })
}

func openPostgres(ctx context.Context, cfg *PostgresConfig, open func(pgx.ConnConfig) *sql.DB) (*sql.DB, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := validatePostgres(cfg); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("storage: postgres open: %w", err)
	}
	parsed, err := pgx.ParseConfig(cfg.DSN)
	if err != nil {
		// pgx parse errors can retain the complete connection string.
		return nil, fmt.Errorf("%w: postgres DSN cannot be parsed; check DSN syntax and TLS options", ErrInvalidConfig)
	}
	db := open(*parsed)
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	pingCtx, cancel := context.WithTimeout(ctx, cfg.PingTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		pingErr := &connectionError{op: "postgres ping", cause: err}
		if closeErr := db.Close(); closeErr != nil {
			return nil, errors.Join(pingErr, &connectionError{op: "postgres close after failed ping", cause: closeErr})
		}
		return nil, pingErr
	}
	return db, nil
}

func validatePostgres(cfg *PostgresConfig) error {
	var field string
	switch {
	case cfg == nil:
		field = "postgres config is nil"
	case strings.TrimSpace(cfg.DSN) == "":
		field = "postgres DSN is required"
	case cfg.MaxOpenConns <= 0:
		field = "postgres MaxOpenConns must be positive"
	case cfg.MaxIdleConns < 0 || cfg.MaxIdleConns > cfg.MaxOpenConns:
		field = "postgres MaxIdleConns must be between zero and MaxOpenConns"
	case cfg.ConnMaxIdleTime < 0 || cfg.ConnMaxLifetime < 0:
		field = "postgres connection idle time and lifetime must not be negative"
	case cfg.PingTimeout <= 0:
		field = "postgres PingTimeout must be positive"
	default:
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidConfig, field)
}
