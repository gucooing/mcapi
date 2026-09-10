//go:build integration

package server_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/gucooing/gateapi/apps/admin/conf"
	"github.com/gucooing/gateapi/apps/admin/server"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/observability"
	"google.golang.org/protobuf/types/known/durationpb"
)

type recordingRegistry struct {
	registered chan *registry.ServiceInstance
}

func (r *recordingRegistry) Register(_ context.Context, instance *registry.ServiceInstance) error {
	copy := *instance
	copy.Endpoints = append([]string(nil), instance.Endpoints...)
	r.registered <- &copy
	return nil
}
func (*recordingRegistry) Deregister(context.Context, *registry.ServiceInstance) error { return nil }

func TestManagementAddressIsNotRegistered(t *testing.T) {
	metrics, err := observability.NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	info := bootstrap.Info{Name: "gateapi:admin", ID: "admin-endpoint-test"}
	tracing, err := observability.NewTracing(context.Background(), observability.Config{}, info)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracing.Shutdown(context.Background()) })
	h := health.New()
	cfg := &conf.Server{
		Http:       &conf.Server_HTTP{Addr: "127.0.0.1:0", AdvertiseAddr: "127.0.0.1:18001", Timeout: durationpb.New(time.Second)},
		Management: &conf.Server_Management{Addr: "127.0.0.1:0", AdvertiseAddr: "127.0.0.1:19101", Timeout: durationpb.New(time.Second)},
	}
	public, err := server.NewHTTPServer(cfg, h, metrics, tracing)
	if err != nil {
		t.Fatal(err)
	}
	management, err := server.NewManagementServer(cfg, h, metrics, tracing)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := any(management).(transport.Endpointer); ok {
		t.Fatal("management listener exposes a service discovery endpoint")
	}
	recorder := &recordingRegistry{registered: make(chan *registry.ServiceInstance, 1)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := bootstrap.NewApp(info, logger, recorder, public, management)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- app.Run() }()
	t.Cleanup(func() {
		if err := app.Stop(); err != nil {
			t.Error(err)
		}
		select {
		case err := <-finished:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("application did not stop")
		}
	})
	select {
	case instance := <-recorder.registered:
		if instance.Name != info.Name || instance.ID != info.ID {
			t.Fatalf("unexpected registered identity: %+v", instance)
		}
		if len(instance.Endpoints) != 1 || instance.Endpoints[0] != "http://127.0.0.1:18001" {
			t.Fatalf("unexpected service endpoints: %v", instance.Endpoints)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("service did not register")
	}
}
