package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gucooing/gateapi/apps/admin/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/observability"
	"google.golang.org/protobuf/types/known/durationpb"
)

func TestHTTPBoundaryAndHealthLifecycle(t *testing.T) {
	metrics, err := observability.NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	tracing, err := observability.NewTracing(context.Background(), observability.Config{}, bootstrap.Info{Name: "gateapi:admin"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracing.Shutdown(context.Background()) })
	h := health.New()
	cfg := &conf.Server{
		Http:       &conf.Server_HTTP{Addr: "127.0.0.1:8001", AdvertiseAddr: "127.0.0.1:8001", Timeout: durationpb.New(time.Second)},
		Management: &conf.Server_Management{Addr: "127.0.0.1:9101", AdvertiseAddr: "127.0.0.1:9101", Timeout: durationpb.New(time.Second)},
	}
	public, err := NewHTTPServer(cfg, h, metrics, tracing)
	if err != nil {
		t.Fatal(err)
	}
	management, err := NewManagementServer(cfg, h, metrics, tracing)
	if err != nil {
		t.Fatal(err)
	}
	check := func(handler http.Handler, path string, want int) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != want {
			t.Fatalf("%s status = %d, want %d", path, response.Code, want)
		}
	}
	check(public, "/readyz", http.StatusServiceUnavailable)
	check(management.server, "/readyz", http.StatusServiceUnavailable)
	h.SetReady(true)
	check(public, "/readyz", http.StatusOK)
	check(management.server, "/readyz", http.StatusOK)
	check(public, "/metrics", http.StatusNotFound)
	check(management.server, "/metrics", http.StatusOK)
	check(public, "/api/auth/login", http.StatusNotFound)
	check(management.server, "/api/auth/login", http.StatusNotFound)

	// A real application handler receives a fresh request ID and no trusted subject
	// or internal headers copied from the external request.
	public.HandleFunc("/boundary-test", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := identity.FromContext(r.Context()); ok {
			t.Error("external subject remained trusted")
		}
		if r.Header.Get("X-User-ID") != "" || r.Header.Get(identity.CredentialHeader) != "" {
			t.Error("internal headers reached handler")
		}
		id := identity.RequestID(r.Context())
		if id == "" || id == "forged" || id != w.Header().Get(identity.RequestIDHeader) {
			t.Error("request ID was not assigned at ingress")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/boundary-test", nil)
	request.Header.Set("X-User-ID", "forged")
	request.Header.Set(identity.CredentialHeader, "forged")
	request.Header.Set(identity.RequestIDHeader, "forged")
	request = request.WithContext(identity.WithSubject(request.Context(), identity.Subject{SubjectType: identity.TypeAdmin, ID: "forged", RequestID: "forged"}))
	response := httptest.NewRecorder()
	public.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("handler was not reached: %d", response.Code)
	}

	h.Drain()
	h.SetReady(true)
	check(public, "/readyz", http.StatusServiceUnavailable)
	check(management.server, "/readyz", http.StatusServiceUnavailable)
	check(public, "/livez", http.StatusOK)
	check(management.server, "/livez", http.StatusOK)
	scrape := httptest.NewRecorder()
	management.server.ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(scrape.Body.String(), "http_server_requests_total") {
		t.Fatal("HTTP instrumentation did not reach the metrics registry")
	}
}
