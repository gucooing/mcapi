// Package observability provides isolated infrastructure metrics and tracing.
package observability

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Metrics owns an independent registry. Identity belongs in scrape target labels,
// not request labels; no user, model, request ID or raw URL labels are collected.
type Metrics struct {
	registry     *prometheus.Registry
	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	httpInflight *prometheus.GaugeVec
	grpcRequests *prometheus.CounterVec
	grpcDuration *prometheus.HistogramVec
	grpcInflight *prometheus.GaugeVec
}

// NewMetrics registers Go/runtime, supported process collectors, and HTTP/gRPC
// request count, duration and inflight metrics. It never uses the global registry.
func NewMetrics() (*Metrics, error) {
	m := &Metrics{
		registry:     prometheus.NewRegistry(),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "http_server_requests_total", Help: "Completed HTTP requests."}, []string{"route", "method", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "http_server_request_duration_seconds", Help: "HTTP request duration.", Buckets: prometheus.DefBuckets}, []string{"route", "method"}),
		httpInflight: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "http_server_requests_in_flight", Help: "HTTP requests currently handled."}, []string{"route"}),
		grpcRequests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "grpc_server_requests_total", Help: "Completed gRPC calls."}, []string{"method", "type", "code"}),
		grpcDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "grpc_server_request_duration_seconds", Help: "gRPC call duration.", Buckets: prometheus.DefBuckets}, []string{"method", "type"}),
		grpcInflight: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "grpc_server_requests_in_flight", Help: "gRPC calls currently handled."}, []string{"method", "type"}),
	}
	for _, collector := range []prometheus.Collector{
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.httpRequests, m.httpDuration, m.httpInflight, m.grpcRequests, m.grpcDuration, m.grpcInflight,
	} {
		if err := m.registry.Register(collector); err != nil {
			return nil, fmt.Errorf("observability: register metrics: %w", err)
		}
	}
	return m, nil
}

// Handler serves this instance's /metrics endpoint, with bounded scrape concurrency.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{MaxRequestsInFlight: 2})
}

// HTTPHandler is constructed once for a registered route, e.g. /items/{id}.
// Never pass r.URL.Path. Use a fixed "unmatched" template for a fallback handler.
// Official wrappers retain Flush, Hijack and the underlying writer's capabilities.
// The handler should include application recovery so recovered failures are counted.
func (m *Metrics) HTTPHandler(routeTemplate string, next http.Handler) http.Handler {
	if routeTemplate == "" {
		routeTemplate = "unmatched"
	}
	labels := prometheus.Labels{"route": routeTemplate}
	return promhttp.InstrumentHandlerInFlight(m.httpInflight.With(labels),
		promhttp.InstrumentHandlerDuration(m.httpDuration.MustCurryWith(labels),
			promhttp.InstrumentHandlerCounter(m.httpRequests.MustCurryWith(labels), next)))
}

// UnaryServerInterceptor instruments registered gRPC methods, not request fields.
func (m *Metrics) UnaryServerInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (reply any, err error) {
		finish := m.beginRPC(info.FullMethod, "unary")
		defer func() { finish(err) }()
		return handler(ctx, req)
	}
}

// StreamServerInterceptor counts one stream over its full lifetime, not messages.
// Unknown-service dispatchers are grouped under a fixed method name.
func (m *Metrics) StreamServerInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		method := info.FullMethod
		if srv == nil {
			method = "unknown"
		}
		finish := m.beginRPC(method, "stream")
		defer func() { finish(err) }()
		return handler(srv, stream)
	}
}

func (m *Metrics) beginRPC(method, kind string) func(error) {
	started := time.Now()
	inflight := m.grpcInflight.WithLabelValues(method, kind)
	inflight.Inc()
	return func(err error) {
		inflight.Dec()
		code := status.Code(err)
		if code > codes.Unauthenticated {
			code = codes.Unknown
		}
		m.grpcRequests.WithLabelValues(method, kind, code.String()).Inc()
		m.grpcDuration.WithLabelValues(method, kind).Observe(time.Since(started).Seconds())
	}
}
