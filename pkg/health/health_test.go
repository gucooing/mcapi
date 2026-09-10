package health

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"
)

func TestReadinessDrainAndGRPCWatch(t *testing.T) {
	h := New("account")
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	h.RegisterGRPC(server)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	defer listener.Close()
	conn, err := grpc.NewClient("passthrough:///health", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	watch, err := grpc_health_v1.NewHealthClient(conn).Watch(ctx, &grpc_health_v1.HealthCheckRequest{Service: "account"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func()
		code   int
		ready  bool
	}{
		{"startup", func() {}, 503, false},
		{"ready", func() { h.SetReady(true) }, 200, true},
		{"draining", h.Drain, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change()
			got, err := watch.Recv()
			if err != nil {
				t.Fatal(err)
			}
			serving := got.Status == grpc_health_v1.HealthCheckResponse_SERVING
			if serving != tc.ready || h.Ready() != tc.ready {
				t.Fatal("HTTP/gRPC readiness mismatch")
			}
			req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
			ready := httptest.NewRecorder()
			h.Readyz(ready, req)
			live := httptest.NewRecorder()
			h.Livez(live, req)
			if ready.Code != tc.code || live.Code != 200 {
				t.Fatalf("ready/live status = %d/%d", ready.Code, live.Code)
			}
		})
	}
	var changes sync.WaitGroup
	for range 8 {
		changes.Go(func() {
			for range 100 {
				h.SetReady(true)
				h.Drain()
			}
		})
	}
	changes.Wait()
	if h.Ready() {
		t.Fatal("drained health became ready")
	}
	check, err := grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{})
	if err != nil || check.Status != grpc_health_v1.HealthCheckResponse_NOT_SERVING {
		t.Fatal("whole-server health resumed after drain")
	}
}
