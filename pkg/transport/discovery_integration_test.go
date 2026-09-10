//go:build integration

package transport_test

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	transport "github.com/gucooing/gateapi/pkg/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	pb "google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/status"
)

type pushDiscovery struct {
	updates chan []*registry.ServiceInstance
}

func (*pushDiscovery) GetService(context.Context, string) ([]*registry.ServiceInstance, error) {
	return nil, nil
}
func (d *pushDiscovery) Watch(ctx context.Context, _ string) (registry.Watcher, error) {
	ctx, cancel := context.WithCancel(ctx)
	return &pushWatcher{ctx: ctx, cancel: cancel, updates: d.updates}, nil
}

type pushWatcher struct {
	ctx     context.Context
	cancel  context.CancelFunc
	updates <-chan []*registry.ServiceInstance
}

func (w *pushWatcher) Next() ([]*registry.ServiceInstance, error) {
	select {
	case <-w.ctx.Done():
		return nil, w.ctx.Err()
	case instances := <-w.updates:
		return instances, nil
	}
}
func (w *pushWatcher) Stop() error { w.cancel(); return nil }

func TestHealthyInstanceRoundRobinAndWithdrawal(t *testing.T) {
	ca := newCA(t)
	proxyTLS, accountTLS := certificate(t, ca, proxyDNS, 2), certificate(t, ca, accountDNS, 3)
	proxyCredentials, public := newCredentials(t, proxyDNS, nil)
	accountCredentials, _ := newCredentials(t, accountDNS, map[string]ed25519.PublicKey{proxyDNS: public})
	policy := transport.RPCPolicy{pb.TestService_UnaryCall_FullMethodName: {proxyDNS}}
	_, first := startServer(t, accountTLS, accountCredentials, policy, "first")
	_, second := startServer(t, accountTLS, accountCredentials, policy, "second")
	d := &pushDiscovery{updates: make(chan []*registry.ServiceInstance, 4)}
	d.updates <- []*registry.ServiceInstance{
		{ID: "1", Name: "gateapi:account", Endpoints: []string{"grpcs://" + first}},
		{ID: "2", Name: "gateapi:account", Endpoints: []string{"grpcs://" + second}},
		{ID: "wrong-name", Name: "gateapi:admin", Endpoints: []string{"grpcs://127.0.0.1:1"}},
		{ID: "plaintext", Name: "gateapi:account", Endpoints: []string{"grpc://127.0.0.1:2"}},
	}
	conn := internalClient(t, "discovery:///gateapi:account", proxyTLS, accountDNS, time.Second, d, proxyCredentials)
	client := pb.NewTestServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	seen := map[string]bool{}
	for len(seen) < 2 && ctx.Err() == nil {
		response, err := client.UnaryCall(ctx, &pb.SimpleRequest{}, grpc.WaitForReady(true))
		if err != nil {
			t.Fatal(err)
		}
		seen[readObservation(t, response.GetPayload().GetBody()).Server] = true
	}
	if len(seen) != 2 {
		t.Fatal("client did not reach both healthy instances")
	}
	counts := map[string]int{}
	for range 12 {
		response, err := client.UnaryCall(ctx, &pb.SimpleRequest{})
		if err != nil {
			t.Fatal(err)
		}
		counts[readObservation(t, response.GetPayload().GetBody()).Server]++
	}
	if counts["first"] != 6 || counts["second"] != 6 {
		t.Fatalf("not round robin: %v", counts)
	}
	d.updates <- nil
	for ctx.Err() == nil {
		_, err := client.UnaryCall(ctx, &pb.SimpleRequest{})
		if status.Code(err) == codes.Unavailable {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("empty health set retained old endpoints")
}
