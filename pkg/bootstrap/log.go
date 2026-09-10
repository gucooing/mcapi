package bootstrap

import (
	"context"
	"log/slog"
	"os"

	"github.com/go-kratos/kratos/v3/log"
	"github.com/gucooing/gateapi/pkg/identity"
	"go.opentelemetry.io/otel/trace"
)

// NewLogger adds instance identity and request/trace context to a slog handler.
// A nil handler selects JSON on stderr. It does not set a global logger.
func NewLogger(info Info, handler slog.Handler) (*slog.Logger, error) {
	info, err := ResolveInfo(info)
	if err != nil {
		return nil, err
	}
	if isNil(handler) {
		handler = slog.NewJSONHandler(os.Stderr, nil)
	}
	return log.NewLogger(handler, log.WithExtractor(func(ctx context.Context) []slog.Attr {
		attrs := []slog.Attr{slog.String("request.id", identity.RequestID(ctx))}
		sc := trace.SpanContextFromContext(ctx)
		if sc.IsValid() {
			attrs = append(attrs, slog.String("trace.id", sc.TraceID().String()), slog.String("span.id", sc.SpanID().String()))
		}
		return attrs
	})).With(
		slog.String("service.id", info.ID),
		slog.String("service.name", info.Name),
		slog.String("service.version", info.Version),
	), nil
}
