package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/apps/proxy/data"
	"github.com/gucooing/gateapi/apps/proxy/execution"
	"github.com/gucooing/gateapi/apps/proxy/server"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/discovery"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/observability"
)

func newExecutions(c *conf.Execution) (*execution.Manager, error) {
	return execution.NewManager(c.GetMaxDuration().AsDuration())
}

func newHealth() *health.Health { return health.New() }

func newDiscovery(c *conf.Discovery, hs *server.HTTPServer) (*discovery.Client, func(), error) {
	if c == nil {
		return nil, nil, errors.New("proxy discovery configuration is required")
	}
	endpoint, err := hs.ManagementEndpoint()
	if err != nil {
		return nil, nil, err
	}
	endpoint.Path = "/readyz"
	client, err := discovery.New(discovery.Config{
		HealthCheckURL: endpoint.String(),
		Address:        c.GetAddress(), Scheme: c.GetScheme(), Token: c.GetToken(), Datacenter: c.GetDatacenter(),
		Timeout: c.GetTimeout().AsDuration(), HealthCheckInterval: c.GetHealthCheckInterval().AsDuration(),
	})
	if err != nil {
		return nil, nil, err
	}
	return client, func() { _ = client.Close() }, nil
}

func newTracing(ctx context.Context, c *conf.Observability, info bootstrap.Info, logger *slog.Logger) (*observability.Tracing, func(), error) {
	if c == nil {
		return nil, nil, errors.New("proxy observability configuration is required")
	}
	tracing, err := observability.NewTracing(ctx, observability.Config{
		Enabled: c.GetTracingEnabled(), Endpoint: c.GetOtlpEndpoint(), Insecure: c.GetOtlpInsecure(),
		SampleRatio: c.GetTraceSampleRatio(), ShutdownTimeout: c.GetShutdownTimeout().AsDuration(),
	}, info)
	if err != nil {
		return nil, nil, err
	}
	return tracing, func() {
		if err := tracing.Shutdown(context.WithoutCancel(ctx)); err != nil {
			logger.Error("shutdown proxy tracing", "error", err)
		}
	}, nil
}

// Data is constructed before the server and remains owned until app.Run and
// the server's cleanup have completed. There are no business repositories yet.
func newApp(info bootstrap.Info, logger *slog.Logger, _ *data.Data, discoveryClient *discovery.Client, hs *server.HTTPServer, h *health.Health) (*bootstrap.App, error) {
	return bootstrap.NewAppWithHooks(info, logger, discoveryClient, bootstrap.Hooks{
		AfterStart: []func(context.Context) error{func(context.Context) error { h.SetReady(true); return nil }},
		BeforeStop: []func(context.Context) error{func(context.Context) error { hs.Drain(); return nil }},
	}, hs)
}
