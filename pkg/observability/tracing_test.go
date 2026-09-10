package observability

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gucooing/gateapi/pkg/bootstrap"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"
)

func TestDisabledOrLocalTracingNeverExports(t *testing.T) {
	var uploads atomic.Int32
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { uploads.Add(1); w.WriteHeader(200) }))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", collector.URL+"/v1/traces")
	for _, tc := range []struct {
		name   string
		config Config
	}{
		{"disabled", Config{Endpoint: strings.TrimPrefix(collector.URL, "http://"), Insecure: true, SampleRatio: 1}},
		{"no endpoint", Config{Enabled: true, SampleRatio: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracing, err := NewTracing(context.Background(), tc.config, bootstrap.Info{Name: "test"})
			if err != nil {
				t.Fatal(err)
			}
			_, span := tracing.Provider.Tracer("test").Start(context.Background(), "request")
			span.End()
			if err := tracing.Provider.ForceFlush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := tracing.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
	if uploads.Load() != 0 {
		t.Fatal("disabled/local tracing contacted exporter")
	}
}

func TestHTTPAndGRPCPropagateStandardTraceContext(t *testing.T) {
	tracing, err := NewTracing(context.Background(), Config{Enabled: true, SampleRatio: 1}, bootstrap.Info{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer tracing.Shutdown(context.Background())
	parent, _ := trace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
	spanID, _ := trace.SpanIDFromHex("0123456789abcdef")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: parent, SpanID: spanID, TraceFlags: trace.FlagsSampled}))
	seen := make(chan trace.TraceID, 1)
	downstream := httptest.NewServer(tracing.HTTPHandler("/resource/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- trace.SpanContextFromContext(r.Context()).TraceID()
		w.WriteHeader(204)
	})))
	defer downstream.Close()
	req, _ := http.NewRequestWithContext(ctx, "GET", downstream.URL+"/resource/secret-id", nil)
	client := &http.Client{Transport: tracing.HTTPTransport(http.DefaultTransport), Timeout: time.Second}
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if got := <-seen; got != parent {
		t.Fatal("HTTP trace context was not propagated")
	}
	headers := make(http.Header)
	tracing.Propagator.Inject(ctx, propagation.HeaderCarrier(headers))
	if !strings.HasPrefix(headers.Get("traceparent"), "00-"+parent.String()+"-") {
		t.Fatal("nonstandard trace header")
	}

	listener := bufconn.Listen(1024 * 1024)
	rpcSeen := make(chan trace.TraceID, 1)
	server := grpc.NewServer(grpc.StatsHandler(tracing.GRPCServerHandler()), grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		rpcSeen <- trace.SpanContextFromContext(ctx).TraceID()
		return next(ctx, req)
	}))
	grpc_health_v1.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(listener) }()
	defer listener.Close()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///trace", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithStatsHandler(tracing.GRPCClientHandler()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := <-rpcSeen; got != parent {
		t.Fatal("gRPC trace context was not propagated")
	}
}

type blockedExporter struct {
	entered     chan struct{}
	stopped     chan struct{}
	enteredOnce sync.Once
	stopOnce    sync.Once
}

func (e *blockedExporter) ExportSpans(ctx context.Context, _ []sdktrace.ReadOnlySpan) error {
	e.enteredOnce.Do(func() { close(e.entered) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.stopped:
		return nil
	}
}
func (e *blockedExporter) Shutdown(context.Context) error {
	e.stopOnce.Do(func() { close(e.stopped) })
	return nil
}

func TestFullTraceQueueDoesNotBlockRequestsAndShutdownIsBounded(t *testing.T) {
	exporter := &blockedExporter{entered: make(chan struct{}), stopped: make(chan struct{})}
	defer exporter.Shutdown(context.Background())
	provider := newTraceProvider(bootstrap.Info{Name: "test", ID: "instance"}, sdktrace.AlwaysSample(), exporter)
	tracing := &Tracing{Provider: provider, shutdownTimeout: 20 * time.Millisecond, exporter: exporter}
	tracer := provider.Tracer("test")
	for range traceBatchSize {
		_, span := tracer.Start(context.Background(), "request")
		span.End()
	}
	select {
	case <-exporter.entered:
	case <-time.After(time.Second):
		t.Fatal("exporter was not called")
	}
	produced := make(chan struct{})
	go func() {
		defer close(produced)
		for range traceQueueSize * 3 {
			_, span := tracer.Start(context.Background(), "request")
			span.End()
		}
	}()
	select {
	case <-produced:
	case <-time.After(time.Second):
		t.Fatal("requests blocked behind telemetry upload")
	}
	started := time.Now()
	err := tracing.Shutdown(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v", err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("shutdown ignored its timeout")
	}
	select {
	case <-exporter.stopped:
	default:
		t.Fatal("exporter was not stopped on timeout")
	}
}
