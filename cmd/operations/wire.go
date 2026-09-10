//go:build wireinject

package main

import (
	"context"
	"log/slog"

	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/operations/conf"
	"github.com/gucooing/gateapi/apps/operations/data"
	"github.com/gucooing/gateapi/apps/operations/server"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/observability"
)

func wireApp(context.Context, bootstrap.Info, *conf.Bootstrap, *slog.Logger) (*bootstrap.App, func(), error) {
	panic(wire.Build(
		wire.FieldsOf(new(*conf.Bootstrap), "Server", "Discovery", "Observability", "Security", "Data"),
		newDiscovery, newTracing, newHealth, observability.NewMetrics,
		conf.NewCredentials, data.ProviderSet,
		server.ProviderSet, newApp,
	))
}
