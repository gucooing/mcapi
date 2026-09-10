package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

type lifecycleServer struct {
	entered     chan struct{}
	stopped     chan struct{}
	exited      chan struct{}
	stopOnce    sync.Once
	stopCount   atomic.Int32
	hadDeadline atomic.Bool
}

func newLifecycleServer() *lifecycleServer {
	return &lifecycleServer{entered: make(chan struct{}), stopped: make(chan struct{}), exited: make(chan struct{})}
}
func (s *lifecycleServer) Start(context.Context) error {
	close(s.entered)
	<-s.stopped
	close(s.exited)
	return nil
}
func (s *lifecycleServer) Stop(ctx context.Context) error {
	s.stopCount.Add(1)
	_, deadline := ctx.Deadline()
	s.hadDeadline.Store(deadline)
	s.stopOnce.Do(func() { close(s.stopped) })
	return nil
}

type testRegistrar struct {
	register   func(context.Context, *registry.ServiceInstance) error
	deregister func(context.Context, *registry.ServiceInstance) error
}

func (r testRegistrar) Register(ctx context.Context, instance *registry.ServiceInstance) error {
	if r.register != nil {
		return r.register(ctx, instance)
	}
	return nil
}
func (r testRegistrar) Deregister(ctx context.Context, instance *registry.ServiceInstance) error {
	if r.deregister != nil {
		return r.deregister(ctx, instance)
	}
	return nil
}

func TestAppStartupFailuresStopServers(t *testing.T) {
	failure := errors.New("startup failed")
	for _, name := range []string{"registration", "after start"} {
		t.Run(name, func(t *testing.T) {
			server := newLifecycleServer()
			registrar := testRegistrar{register: func(context.Context, *registry.ServiceInstance) error {
				if name == "registration" {
					return failure
				}
				return nil
			}}
			hooks := Hooks{AfterStart: []func(context.Context) error{func(context.Context) error {
				if name == "after start" {
					return failure
				}
				return nil
			}}}
			app, err := NewAppWithHooks(Info{Name: "test"}, slog.New(slog.NewTextHandler(io.Discard, nil)), registrar, hooks, server)
			if err != nil {
				t.Fatal(err)
			}
			finished := make(chan error, 1)
			go func() { finished <- app.Run() }()
			if err := awaitRun(t, finished); !errors.Is(err, failure) {
				t.Fatalf("Run error = %v", err)
			}
			select {
			case <-server.exited:
			default:
				t.Fatal("Run returned before server exited")
			}
			if server.stopCount.Load() != 1 {
				t.Fatalf("Stop calls = %d", server.stopCount.Load())
			}
			if server.hadDeadline.Load() {
				t.Fatal("graceful stop has an automatic deadline")
			}
		})
	}
}

func TestAppDeregisterFailureStillStops(t *testing.T) {
	server := newLifecycleServer()
	ready := make(chan struct{})
	failure := errors.New("discovery unavailable")
	var deregistrations atomic.Int32
	registrar := testRegistrar{deregister: func(context.Context, *registry.ServiceInstance) error {
		deregistrations.Add(1)
		return failure
	}}
	app, err := NewAppWithHooks(Info{Name: "test"}, slog.New(slog.NewTextHandler(io.Discard, nil)), registrar,
		Hooks{AfterStart: []func(context.Context) error{func(context.Context) error { close(ready); return nil }}}, server)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- app.Run() }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("app did not start")
	}
	if err := app.Stop(); !errors.Is(err, failure) {
		t.Fatalf("Stop error = %v", err)
	}
	if err := awaitRun(t, finished); !errors.Is(err, failure) {
		t.Fatalf("Run error = %v", err)
	}
	select {
	case <-server.exited:
	default:
		t.Fatal("server did not exit")
	}
	if server.stopCount.Load() != 1 || deregistrations.Load() != 1 {
		t.Fatal("lifecycle cleanup was duplicated")
	}
	if server.hadDeadline.Load() {
		t.Fatal("stop context has a deadline")
	}
}

type brokenEndpoint struct {
	*lifecycleServer
	err error
}

func (s *brokenEndpoint) Endpoint() (*url.URL, error) { return nil, s.err }

func TestEndpointFailureClosesPreviouslyAllocatedHTTPListener(t *testing.T) {
	server := khttp.NewServer(khttp.Address("127.0.0.1:0"))
	endpoint, err := server.Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("second endpoint failed")
	broken := &brokenEndpoint{lifecycleServer: newLifecycleServer(), err: failure}
	app, err := NewApp(Info{Name: "test"}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, server, broken)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- app.Run() }()
	if err := awaitRun(t, finished); !errors.Is(err, failure) {
		t.Fatalf("Run error = %v", err)
	}
	conn, err := net.DialTimeout("tcp", endpoint.Host, 100*time.Millisecond)
	if err == nil {
		conn.Close()
		t.Fatal("listener allocated by Endpoint is still open")
	}
}

func awaitRun(t *testing.T, finished <-chan error) error {
	t.Helper()
	select {
	case err := <-finished:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not finish cleanup")
		return nil
	}
}

func TestInfoAndStartupMetadata(t *testing.T) {
	info, err := ResolveInfo(Info{Name: "test", Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	same, err := ResolveInfo(Info{Name: "test", Version: "v1"})
	if err != nil || same.ID != info.ID || info.ID == "" {
		t.Fatal("identity is not stable within a process")
	}
	app, err := NewApp(info, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if app.ID() != info.ID || app.Version() != "v1" || app.Name() != "test" {
		t.Fatal("identity mismatch")
	}
	started, err := time.Parse(time.RFC3339, app.Metadata()["started_at"])
	if err != nil || started.Location() != time.UTC {
		t.Fatal("missing UTC started_at")
	}
}
