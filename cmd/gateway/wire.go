//go:build wireinject
// +build wireinject

// The build tag makes sure the stub is not built in the final build.

package main

import (
	"log/slog"

	"github.com/gucooing/gateapi/apps/gateway/biz"
	"github.com/gucooing/gateapi/apps/gateway/conf"
	"github.com/gucooing/gateapi/apps/gateway/data"
	"github.com/gucooing/gateapi/apps/gateway/server"
	"github.com/gucooing/gateapi/apps/gateway/service"

	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

// wireApp init kratos application.
func wireApp(*conf.Server, *conf.Data, *slog.Logger) (*kratos.App, func(), error) {
	panic(wire.Build(server.ProviderSet, data.ProviderSet, biz.ProviderSet, service.ProviderSet, newApp))
}
