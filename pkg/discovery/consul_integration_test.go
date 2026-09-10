//go:build integration

package discovery_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	"github.com/gucooing/gateapi/pkg/discovery"
	"github.com/hashicorp/consul/api"
)

func TestConsulReadinessDiscoveryAndClose(t *testing.T) {
	var ready atomic.Bool
	ready.Store(true)
	var connections atomic.Int64
	closed := make(chan struct{}, 8)
	registrations := make(chan api.AgentServiceRegistration, 2)
	enteredSlow := make(chan struct{}, 2)
	consul := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Consul-Token") != "configured-token" {
			t.Errorf("unexpected Consul token")
		}
		switch {
		case r.URL.Path == "/v1/agent/service/register":
			var registration api.AgentServiceRegistration
			if err := json.NewDecoder(r.Body).Decode(&registration); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			if r.URL.Query().Get("replace-existing-checks") != "true" {
				t.Error("registration did not replace old checks")
			}
			registrations <- registration
			_, _ = w.Write([]byte("true"))
		case strings.HasPrefix(r.URL.Path, "/v1/agent/service/deregister/"):
			_, _ = w.Write([]byte("true"))
		case r.URL.Path == "/v1/health/service/slow":
			enteredSlow <- struct{}{}
			<-r.Context().Done()
		case r.URL.Path == "/v1/health/service/gateapi:account":
			if !r.URL.Query().Has("passing") {
				t.Error("query omitted passing-only filter")
			}
			state, index := api.HealthPassing, "1"
			if !ready.Load() {
				state, index = api.HealthCritical, "2"
			}
			w.Header().Set("X-Consul-Index", index)
			// A critical entry is deliberately included to verify defensive
			// filtering even if the catalog response contains an unhealthy peer.
			entries := []*api.ServiceEntry{{Service: &api.AgentService{
				ID: "account-1", Service: "gateapi:account", Tags: []string{"version=test"},
				TaggedAddresses: map[string]api.ServiceAddress{"grpcs": {Address: "grpcs://127.0.0.1:9000"}},
			}, Checks: api.HealthChecks{{Status: state}}}}
			_ = json.NewEncoder(w).Encode(entries)
		default:
			http.NotFound(w, r)
		}
	}))
	consul.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
		if state == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	consul.Start()
	defer consul.Close()
	cfg := discovery.Config{Address: strings.TrimPrefix(consul.URL, "http://"), Scheme: "http", Token: "configured-token",
		Timeout: 300 * time.Millisecond, HealthCheckInterval: time.Second, HealthCheckURL: "http://127.0.0.1:8080/readyz"}
	client, err := discovery.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	instance := &registry.ServiceInstance{ID: "account-1", Name: "gateapi:account", Version: "test", Endpoints: []string{"grpcs://127.0.0.1:9000"}}
	if err := client.Register(context.Background(), instance); err != nil {
		t.Fatal(err)
	}
	registration := <-registrations
	if registration.Check == nil || registration.Check.HTTP != cfg.HealthCheckURL || registration.Check.TCP != "" ||
		registration.Check.Status != api.HealthCritical || registration.Check.Interval != "1s" || registration.Check.Timeout != "300ms" {
		t.Fatalf("registration did not use readiness: %+v", registration.Check)
	}
	services, err := client.GetService(context.Background(), instance.Name)
	if err != nil || len(services) != 1 || services[0].Version != "test" || services[0].Endpoints[0] != instance.Endpoints[0] {
		t.Fatalf("services=%+v, %v", services, err)
	}
	watcher, err := client.Watch(context.Background(), instance.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Stop()
	if services, err := watcher.Next(); err != nil || len(services) != 1 {
		t.Fatalf("initial watch: %v, %v", services, err)
	}
	ready.Store(false)
	if services, err := watcher.Next(); err != nil || len(services) != 0 {
		t.Fatalf("unhealthy watch: %v, %v", services, err)
	}
	if err := client.Deregister(context.Background(), instance); err != nil {
		t.Fatal(err)
	}
	if connections.Load() != 1 {
		t.Fatalf("registration and discovery did not reuse HTTP connection: %d", connections.Load())
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close did not close idle HTTP connection")
	}
	if _, err := watcher.Next(); !errors.Is(err, context.Canceled) {
		t.Fatalf("watch survived close: %v", err)
	}

	// A new owned client verifies both configured timeouts and watch cancellation.
	client, err = discovery.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	start := time.Now()
	if _, err := client.GetService(context.Background(), "slow"); err == nil || time.Since(start) > time.Second {
		t.Fatalf("Consul timeout not bounded: %v", err)
	}
	<-enteredSlow
	watcher, err = client.Watch(context.Background(), "slow")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := watcher.Next(); done <- err }()
	<-enteredSlow
	if err := watcher.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("watch cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("watch Stop did not cancel query")
	}
}

func TestConsulTokenComesOnlyFromConfig(t *testing.T) {
	t.Setenv("CONSUL_HTTP_TOKEN", "ambient-secret")
	t.Setenv("CONSUL_HTTP_TOKEN_FILE", filepath.Join(t.TempDir(), "absent-token-file"))
	for _, token := range []string{"", "ambient-secret", "configured-secret"} {
		name := "anonymous"
		if token != "" {
			name = "explicit_" + token
		}
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("X-Consul-Token"); got != token {
					t.Error("Consul token was selected outside Config")
				}
				w.Header().Set("X-Consul-Index", "1")
				_, _ = w.Write([]byte("[]"))
			}))
			defer server.Close()
			client, err := discovery.New(discovery.Config{Address: strings.TrimPrefix(server.URL, "http://"), Scheme: "http", Token: token,
				Timeout: time.Second, HealthCheckInterval: time.Second, HealthCheckURL: "http://127.0.0.1:8080/readyz"})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if _, err := client.GetService(context.Background(), "gateapi:account"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
