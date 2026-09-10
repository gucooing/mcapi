// Package health exposes process liveness and explicit readiness/drain state.
// Business outcomes do not participate in these checks.
package health

import (
	"net/http"
	"sync"

	"google.golang.org/grpc"
	grpchealth "google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

// Health starts live but not ready. A drained instance cannot become ready again.
type Health struct {
	mu       sync.RWMutex
	ready    bool
	draining bool
	services []string
	grpc     *grpchealth.Server
}

// New creates health state for the whole server and optional gRPC service names.
func New(services ...string) *Health {
	h := &Health{services: append([]string{""}, services...), grpc: grpchealth.NewServer()}
	h.SetReady(false)
	return h
}

// SetReady is called by lifecycle/dependency checks, never by business metrics.
// It has no effect once Drain has begun.
func (h *Health) SetReady(ready bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.draining {
		return
	}
	h.ready = ready
	status := grpc_health_v1.HealthCheckResponse_NOT_SERVING
	if ready {
		status = grpc_health_v1.HealthCheckResponse_SERVING
	}
	for _, service := range h.services {
		h.grpc.SetServingStatus(service, status)
	}
}

// Drain permanently marks the instance unready and notifies gRPC health watchers.
// It does not cancel accepted requests or close application-owned connections.
func (h *Health) Drain() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.draining {
		return
	}
	h.draining = true
	h.ready = false
	h.grpc.Shutdown()
}

// Ready reports whether the application can admit new work.
func (h *Health) Ready() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.ready
}

// Livez is the /livez handler. Draining remains live while accepted work finishes.
func (h *Health) Livez(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

// Readyz is the /readyz handler; startup and draining return HTTP 503.
func (h *Health) Readyz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if !h.Ready() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready\n"))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

// RegisterGRPC registers standard Check/List/Watch health RPCs, once before serving.
// Construct Kratos gRPC servers with grpc.CustomHealth() first.
func (h *Health) RegisterGRPC(server grpc.ServiceRegistrar) {
	grpc_health_v1.RegisterHealthServer(server, h.grpc)
}
