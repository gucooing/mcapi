package server

import (
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/gucooing/gateapi/apps/operations/conf"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/observability"
	"github.com/gucooing/gateapi/pkg/transport"
	"google.golang.org/grpc"
)

// NewGRPCServer installs authenticated, default-deny transport and the shared
// readiness state. Business services are registered only with real contracts.
func NewGRPCServer(c *conf.Server, security *conf.Security, credentials *identity.Credentials, h *health.Health, metrics *observability.Metrics, tracing *observability.Tracing) (*kratosgrpc.Server, error) {
	endpoint, err := c.Endpoint()
	if err != nil {
		return nil, err
	}
	cfg := c.GRPCConfig(security)
	cfg.StatsHandler = tracing.GRPCServerHandler()
	cfg.UnaryInterceptors = []grpc.UnaryServerInterceptor{metrics.UnaryServerInterceptor()}
	cfg.StreamInterceptors = []grpc.StreamServerInterceptor{metrics.StreamServerInterceptor()}
	srv, err := transport.NewGRPCServer(cfg, credentials, kratosgrpc.Endpoint(endpoint))
	if err != nil {
		return nil, err
	}
	h.RegisterGRPC(srv)
	return srv, nil
}
