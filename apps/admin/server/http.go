package server

import (
	"net/http"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/gucooing/gateapi/apps/admin/conf"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/observability"
)

// NewHTTPServer has no business routes until the owning API contracts exist.
func NewHTTPServer(c *conf.Server, h *health.Health, metrics *observability.Metrics, tracing *observability.Tracing) (*kratoshttp.Server, error) {
	endpoint, err := c.Endpoint()
	if err != nil {
		return nil, err
	}
	cfg := c.GetHttp()
	srv := kratoshttp.NewServer(
		kratoshttp.Address(cfg.GetAddr()), kratoshttp.Endpoint(endpoint),
		kratoshttp.Timeout(cfg.GetTimeout().AsDuration()),
		kratoshttp.Filter(identity.HTTPBoundary),
		kratoshttp.NotFoundHandler(observe("unmatched", http.NotFoundHandler(), metrics, tracing)),
	)
	srv.Handle("/livez", observe("/livez", http.HandlerFunc(h.Livez), metrics, tracing))
	srv.Handle("/readyz", observe("/readyz", http.HandlerFunc(h.Readyz), metrics, tracing))
	return srv, nil
}
