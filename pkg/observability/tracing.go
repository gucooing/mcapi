package observability

import (
	"context"
	"errors"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gucooing/gateapi/pkg/bootstrap"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/stats"
)

const (
	traceQueueSize     = 2048
	traceBatchSize     = 512
	traceExportTimeout = 5 * time.Second
)

// Config is adapted from each application's own configuration proto.
type Config struct {
	Enabled bool
	// Endpoint is an optional OTLP/HTTP host:port, typically collector:4318.
	// Empty means no export. Disabled tracing never initializes an exporter.
	Endpoint string
	Insecure bool
	// SampleRatio is in [0,1]. Zero samples no new root spans.
	SampleRatio float64
	// ShutdownTimeout bounds telemetry flushing only; zero selects five seconds.
	ShutdownTimeout time.Duration
}

// Tracing owns a provider and propagator for explicit injection. It does not
// replace global providers. Applications own its shutdown after servers drain.
type Tracing struct {
	Provider        *sdktrace.TracerProvider
	Propagator      propagation.TextMapPropagator
	shutdownTimeout time.Duration
	exporter        sdktrace.SpanExporter
}

// NewTracing configures bounded, nonblocking batch export. An empty endpoint
// keeps tracing local. Configuration is never included in errors or logs.
func NewTracing(ctx context.Context, config Config, info bootstrap.Info) (*Tracing, error) {
	info, err := bootstrap.ResolveInfo(info)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(config.SampleRatio) || config.SampleRatio < 0 || config.SampleRatio > 1 {
		return nil, errors.New("observability: sample ratio must be between zero and one")
	}
	if config.ShutdownTimeout < 0 {
		return nil, errors.New("observability: shutdown timeout cannot be negative")
	}
	if config.ShutdownTimeout == 0 {
		config.ShutdownTimeout = traceExportTimeout
	}
	var exporter sdktrace.SpanExporter
	if config.Enabled && config.Endpoint != "" {
		host, port, err := net.SplitHostPort(config.Endpoint)
		number, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || host == "" || number < 1 || number > 65535 || strings.ContainsAny(host, "/?#@ \t\r\n") {
			return nil, errors.New("observability: OTLP endpoint must be host:port")
		}
		scheme := "https://"
		if config.Insecure {
			scheme = "http://"
		}
		// Explicit URL/path overrides exporter endpoint environment defaults.
		exporter, err = otlptracehttp.New(ctx,
			otlptracehttp.WithEndpointURL(scheme+config.Endpoint+"/v1/traces"),
			otlptracehttp.WithTimeout(traceExportTimeout),
			otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}),
		)
		if err != nil {
			return nil, errors.New("observability: initialize trace exporter failed")
		}
	}
	sampler := sdktrace.NeverSample()
	if config.Enabled {
		sampler = sdktrace.ParentBased(sdktrace.TraceIDRatioBased(config.SampleRatio))
	}
	provider := newTraceProvider(info, sampler, exporter)
	return &Tracing{
		Provider:        provider,
		Propagator:      propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
		shutdownTimeout: config.ShutdownTimeout,
		exporter:        exporter,
	}, nil
}

func newTraceProvider(info bootstrap.Info, sampler sdktrace.Sampler, exporter sdktrace.SpanExporter) *sdktrace.TracerProvider {
	options := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(resource.NewSchemaless(
			attribute.String("service.name", info.Name), attribute.String("service.version", info.Version), attribute.String("service.instance.id", info.ID),
		)),
		sdktrace.WithSampler(sampler),
		sdktrace.WithRawSpanLimits(sdktrace.SpanLimits{
			AttributeValueLengthLimit: 2048, AttributeCountLimit: 64,
			EventCountLimit: 32, LinkCountLimit: 32,
			AttributePerEventCountLimit: 16, AttributePerLinkCountLimit: 16,
		}),
	}
	if exporter != nil {
		options = append(options, sdktrace.WithBatcher(exporter,
			sdktrace.WithMaxQueueSize(traceQueueSize), sdktrace.WithMaxExportBatchSize(traceBatchSize),
			sdktrace.WithBatchTimeout(2*time.Second), sdktrace.WithExportTimeout(traceExportTimeout),
		))
	}
	return sdktrace.NewTracerProvider(options...)
}

// Shutdown bounds telemetry flushing independently of the application's drain.
// Call with a live lifecycle context, not a cancelled request context.
func (t *Tracing) Shutdown(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, t.shutdownTimeout)
	defer cancel()
	err := t.Provider.Shutdown(ctx)
	if err != nil && t.exporter != nil {
		// Interrupt pending OTLP requests if the SDK drain outlives the deadline.
		err = errors.Join(err, t.exporter.Shutdown(ctx))
	}
	return err
}

// HTTPHandler wraps a handler with standard trace propagation and a fixed route
// name, preserving streaming writer capabilities. Metrics use Metrics separately.
func (t *Tracing) HTTPHandler(routeTemplate string, next http.Handler) http.Handler {
	if routeTemplate == "" {
		routeTemplate = "unmatched"
	}
	return otelhttp.NewHandler(next, routeTemplate,
		otelhttp.WithSpanOptions(trace.WithAttributes(attribute.String("http.route", routeTemplate))),
		otelhttp.WithTracerProvider(t.Provider), otelhttp.WithPropagators(t.Propagator),
		otelhttp.WithMeterProvider(metricnoop.NewMeterProvider()),
		otelhttp.WithSpanNameFormatter(func(string, *http.Request) string { return routeTemplate }),
	)
}

// HTTPTransport propagates traces to outgoing HTTP calls without changing timeouts.
func (t *Tracing) HTTPTransport(base http.RoundTripper) http.RoundTripper {
	return otelhttp.NewTransport(base,
		otelhttp.WithTracerProvider(t.Provider), otelhttp.WithPropagators(t.Propagator),
		otelhttp.WithMeterProvider(metricnoop.NewMeterProvider()),
	)
}

// GRPCServerHandler covers unary and streaming RPCs. Install with grpc.StatsHandler.
func (t *Tracing) GRPCServerHandler() stats.Handler {
	return otelgrpc.NewServerHandler(otelgrpc.WithTracerProvider(t.Provider), otelgrpc.WithPropagators(t.Propagator), otelgrpc.WithMeterProvider(metricnoop.NewMeterProvider()))
}

// GRPCClientHandler propagates traces across outgoing unary and streaming RPCs.
func (t *Tracing) GRPCClientHandler() stats.Handler {
	return otelgrpc.NewClientHandler(otelgrpc.WithTracerProvider(t.Provider), otelgrpc.WithPropagators(t.Propagator), otelgrpc.WithMeterProvider(metricnoop.NewMeterProvider()))
}
