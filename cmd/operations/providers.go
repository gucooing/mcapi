package main

import (
	"context"
	"log/slog"
	"sync"

	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/gucooing/gateapi/apps/operations/conf"
	"github.com/gucooing/gateapi/apps/operations/data"
	"github.com/gucooing/gateapi/apps/operations/server"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/discovery"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/observability"
)

func newDiscovery(c *conf.Discovery, s *conf.Server, logger *slog.Logger) (*discovery.Client, func(), error) {
	endpoint, err := s.ManagementEndpoint()
	if err != nil {
		return nil, nil, err
	}
	endpoint.Path = "/readyz"
	client, err := discovery.New(c.DiscoveryConfig(endpoint.String()))
	if err != nil {
		return nil, nil, err
	}
	cleanup := sync.OnceFunc(func() {
		if err := client.Close(); err != nil {
			logger.Error("close discovery", "error", err)
		}
	})
	return client, cleanup, nil
}

func newTracing(ctx context.Context, c *conf.Observability, info bootstrap.Info, logger *slog.Logger) (*observability.Tracing, func(), error) {
	tracing, err := observability.NewTracing(ctx, c.TracingConfig(), info)
	if err != nil {
		return nil, nil, err
	}
	cleanup := sync.OnceFunc(func() {
		if err := tracing.Shutdown(context.Background()); err != nil {
			logger.Error("flush tracing", "error", err)
		}
	})
	return tracing, cleanup, nil
}

func newHealth() *health.Health { return health.New(Name) }

// Acquiring Data before constructing the app ensures readiness cannot precede
// successful infrastructure initialization. Wire owns reverse-order cleanup.
func newApp(info bootstrap.Info, logger *slog.Logger, registry *discovery.Client, h *health.Health, public *grpc.Server, management *server.ManagementServer, _ *data.Data) (*bootstrap.App, error) {
	return bootstrap.NewAppWithHooks(info, logger, registry, bootstrap.Hooks{
		AfterStart: []func(context.Context) error{func(context.Context) error { h.SetReady(true); return nil }},
		BeforeStop: []func(context.Context) error{func(context.Context) error { h.Drain(); return nil }},
	}, public, management)
}
