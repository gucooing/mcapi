package server

import (
	"net/http"

	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/observability"
)

// NewHandler keeps the public listener at ordinary 404s until real protocol
// handlers exist. Infrastructure endpoints belong to the management listener.
func NewHandler(metrics *observability.Metrics, tracing *observability.Tracing) http.Handler {
	return identity.HTTPBoundary(observe("unmatched", http.NotFoundHandler(), metrics, tracing))
}

func newManagementHandler(h *health.Health, metrics *observability.Metrics, tracing *observability.Tracing) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /livez", observe("/livez", http.HandlerFunc(h.Livez), metrics, tracing))
	mux.Handle("GET /readyz", observe("/readyz", http.HandlerFunc(h.Readyz), metrics, tracing))
	mux.Handle("GET /metrics", metrics.Handler())
	return mux
}

// Route names are constant labels; neither raw paths nor request IDs become
// metrics labels. These shared wrappers retain streaming writer capabilities.
func observe(route string, next http.Handler, metrics *observability.Metrics, tracing *observability.Tracing) http.Handler {
	return tracing.HTTPHandler(route, metrics.HTTPHandler(route, next))
}
