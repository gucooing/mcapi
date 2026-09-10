package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/gucooing/gateapi/pkg/identity"
	"go.opentelemetry.io/otel/trace"
)

func TestLoggerUsesIdentityRequestAndTraceContext(t *testing.T) {
	var output bytes.Buffer
	logger, err := NewLogger(Info{Name: "account", ID: "instance", Version: "v1"}, slog.NewJSONHandler(&output, nil))
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := trace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
	sid, _ := trace.SpanIDFromHex("0123456789abcdef")
	ctx := identity.WithRequestID(context.Background(), "request-123")
	ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}))
	logger.With("component", "test").InfoContext(ctx, "handled")
	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"service.id": "instance", "service.name": "account", "service.version": "v1", "request.id": "request-123", "trace.id": tid.String(), "span.id": sid.String()} {
		if record[key] != want {
			t.Errorf("%s = %v, want %q", key, record[key], want)
		}
	}
}
