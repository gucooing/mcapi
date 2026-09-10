// Package storage opens application-owned PostgreSQL and Redis connections.
package storage

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrInvalidConfig = errors.New("storage: invalid config")
	ErrNilContext    = errors.New("storage: nil context")
)

// connectionError omits driver text, which may contain credentials or server
// supplied text. Is preserves error identity without exposing an unsafe Unwrap.
type connectionError struct {
	op    string
	cause error
}

func (e *connectionError) Error() string {
	reason := "connection operation failed; check address, authentication and TLS settings"
	switch {
	case errors.Is(e.cause, context.Canceled):
		reason = "context canceled"
	case errors.Is(e.cause, context.DeadlineExceeded):
		reason = "context deadline exceeded"
	default:
		var pgErr *pgconn.PgError
		var netErr net.Error
		switch {
		case errors.As(e.cause, &pgErr):
			reason = "PostgreSQL rejected the connection; check authentication and database access"
		case errors.As(e.cause, &netErr) && netErr.Timeout():
			reason = "network timeout"
		case errors.As(e.cause, &netErr):
			reason = "network connection failed; check address and TLS settings"
		}
	}
	return fmt.Sprintf("storage: %s: %s (%T)", e.op, reason, e.cause)
}

func (e *connectionError) Is(target error) bool { return errors.Is(e.cause, target) }
