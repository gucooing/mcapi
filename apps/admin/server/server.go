package server

import (
	"github.com/go-kratos/kratos/contrib/registry/consul/v3"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/admin/conf"
	"github.com/gucooing/gateapi/pkg/grpc"
	"github.com/gucooing/gateapi/pkg/utils"
	"github.com/hashicorp/consul/api"
	"net"
	"net/url"
)

// ProviderSet is server providers.
var ProviderSet = wire.NewSet(NewHTTPServer, NewRegistrar, NewDiscovery, grpc.NewBusinessGrpcClient, GetALLEndpoints)

func GetALLEndpoints(cfg *conf.Server) ([]*url.URL, error) {
	_, port, err := net.SplitHostPort(cfg.Http.Addr)
	if err != nil {
		return nil, err
	}
	return utils.GetURLs("http", port), nil
}

func NewRegistrar(cfg *conf.Consul) (registry.Registrar, error) {
	config := &api.Config{
		Address:    cfg.Address,
		Scheme:     cfg.Scheme,
		PathPrefix: "",
		Datacenter: cfg.Datacenter,
		Transport:  nil,
		HttpClient: nil,
		HttpAuth:   nil,
		WaitTime:   cfg.WaitTime.AsDuration(),
		Token:      cfg.Token,
		TokenFile:  "",
		Namespace:  "",
		Partition:  "",
		TLSConfig:  api.TLSConfig{},
	}
	client, err := api.NewClient(config)
	if err != nil {
		return nil, err
	}
	return consul.New(client), nil
}

func NewDiscovery(cfg *conf.Consul) (registry.Discovery, error) {
	config := &api.Config{
		Address:    cfg.Address,
		Scheme:     cfg.Scheme,
		PathPrefix: "",
		Datacenter: cfg.Datacenter,
		Transport:  nil,
		HttpClient: nil,
		HttpAuth:   nil,
		WaitTime:   cfg.WaitTime.AsDuration(),
		Token:      cfg.Token,
		TokenFile:  "",
		Namespace:  "",
		Partition:  "",
		TLSConfig:  api.TLSConfig{},
	}
	client, err := api.NewClient(config)
	if err != nil {
		return nil, err
	}
	return consul.New(client), nil
}
