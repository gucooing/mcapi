//go:build wireinject

package main

import (
	"context"
	"log/slog"

	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/apps/proxy/data"
	"github.com/gucooing/gateapi/apps/proxy/server"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/observability"
)

func wireApp(ctx context.Context, info bootstrap.Info, cfg *conf.Bootstrap, logger *slog.Logger) (*bootstrap.App, func(), error) {
	panic(wire.Build(
		wire.FieldsOf(new(*conf.Bootstrap), "Server", "Data", "Discovery", "Observability", "Execution"),
		data.ProviderSet, server.ProviderSet, newExecutions, newHealth, newDiscovery,
		newTracing, observability.NewMetrics, newApp,
	))
}
