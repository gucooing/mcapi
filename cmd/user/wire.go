//go:build wireinject
// +build wireinject

// The build tag makes sure the stub is not built in the final build.

package main

import (
	"log/slog"

	"github.com/gucooing/gateapi/apps/user/biz"
	"github.com/gucooing/gateapi/apps/user/conf"
	"github.com/gucooing/gateapi/apps/user/data"
	"github.com/gucooing/gateapi/apps/user/server"
	"github.com/gucooing/gateapi/apps/user/service"

	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

// wireApp init kratos application.
func wireApp(*conf.Server, *conf.Data, *slog.Logger) (*kratos.App, func(), error) {
	panic(wire.Build(server.ProviderSet, data.ProviderSet, biz.ProviderSet, service.ProviderSet, newApp))
}
