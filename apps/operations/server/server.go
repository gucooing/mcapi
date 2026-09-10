package server

import (
	"context"
	"net/http"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/operations/conf"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/observability"
)

var ProviderSet = wire.NewSet(NewGRPCServer, NewManagementServer)

// ManagementServer exposes only infrastructure health and metrics. Its explicit
// advertised address is separate from the application's business listener.
// It intentionally does not implement transport.Endpointer.
type ManagementServer struct{ server *kratoshttp.Server }

func NewManagementServer(c *conf.Server, h *health.Health, metrics *observability.Metrics, tracing *observability.Tracing) (*ManagementServer, error) {
	endpoint, err := c.ManagementEndpoint()
	if err != nil {
		return nil, err
	}
	cfg := c.GetManagement()
	srv := kratoshttp.NewServer(
		kratoshttp.Address(cfg.GetAddr()), kratoshttp.Endpoint(endpoint),
		kratoshttp.Timeout(cfg.GetTimeout().AsDuration()),
	)
	srv.Handle("/livez", observe("/livez", http.HandlerFunc(h.Livez), metrics, tracing))
	srv.Handle("/readyz", observe("/readyz", http.HandlerFunc(h.Readyz), metrics, tracing))
	srv.Handle("/metrics", metrics.Handler())
	return &ManagementServer{server: srv}, nil
}

func observe(route string, handler http.Handler, metrics *observability.Metrics, tracing *observability.Tracing) http.Handler {
	return tracing.HTTPHandler(route, metrics.HTTPHandler(route, handler))
}

func (s *ManagementServer) Start(ctx context.Context) error { return s.server.Start(ctx) }
func (s *ManagementServer) Stop(ctx context.Context) error  { return s.server.Stop(ctx) }
