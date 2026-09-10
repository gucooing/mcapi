package bootstrap

import (
	"context"
	"errors"
	"net/url"
	"sync"

	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/go-kratos/kratos/v3/transport"
	"golang.org/x/sync/errgroup"
)

// App adds failure cleanup to Kratos v3 without changing its normal lifecycle.
// Call this wrapper's Run/Stop methods, not the embedded Kratos app's methods.
type App struct {
	*kratos.App
	servers   []*managedServer
	registrar *safeRegistrar
}

// Run waits for the application's servers to exit, including when Kratos returns
// early after a registration or startup-hook failure. It reports deregistration
// errors after allowing the servers to stop.
func (a *App) Run() error {
	err := a.App.Run()
	if err != nil {
		err = errors.Join(err, a.App.Stop())
		// Kratos skips its errgroup.Wait on startup failure. Stop also covers servers
		// whose Endpoint acquired a listener before a later Endpoint failed.
		var stops errgroup.Group
		for _, server := range a.servers {
			stops.Go(func() error { return server.cleanup(context.Background()) })
		}
		err = errors.Join(err, stops.Wait())
	}
	return errors.Join(err, a.registrar.error())
}

// Stop initiates graceful stop. Run remains the owner of waiting for completion.
// A discovery outage is returned as an error but cannot prevent cancellation.
func (a *App) Stop() error {
	return errors.Join(a.App.Stop(), a.registrar.error())
}

// Returning a deregistration error directly from Kratos v3's registrar prevents
// App.Stop from cancelling its context. Save it and report it from our facade.
type safeRegistrar struct {
	delegate registry.Registrar
	servers  []*managedServer
	once     sync.Once
	mu       sync.Mutex
	err      error
}

func (r *safeRegistrar) Register(ctx context.Context, instance *registry.ServiceInstance) error {
	// Kratos signals its startup waitgroup just before invoking Start. Wait until
	// every wrapper has entered Start so immediate registry failure cannot leave
	// a scheduled, untracked Start running after Run returns.
	for _, server := range r.servers {
		<-server.startEntered
	}
	if r.delegate == nil {
		return nil
	}
	return r.delegate.Register(ctx, instance)
}

func (r *safeRegistrar) Deregister(ctx context.Context, instance *registry.ServiceInstance) error {
	r.once.Do(func() {
		if r.delegate != nil {
			err := r.delegate.Deregister(ctx, instance)
			r.mu.Lock()
			r.err = err
			r.mu.Unlock()
		}
	})
	return nil
}

func (r *safeRegistrar) error() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

type managedServer struct {
	server           transport.Server
	mu               sync.Mutex
	started          bool
	endpointResolved bool
	startEntered     chan struct{}
	startDone        chan struct{}
	startOnce        sync.Once
	startErr         error
	stopOnce         sync.Once
	stopErr          error
}

func (s *managedServer) Start(ctx context.Context) error {
	s.startOnce.Do(func() {
		s.mu.Lock()
		s.started = true
		close(s.startEntered)
		s.mu.Unlock()
		defer close(s.startDone)
		s.startErr = s.server.Start(ctx)
	})
	return s.startErr
}

func (s *managedServer) Stop(ctx context.Context) error {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		started := s.started
		s.mu.Unlock()
		s.stopErr = s.server.Stop(ctx)
		if started && s.stopErr == nil {
			<-s.startDone
		}
	})
	return s.stopErr
}

func (s *managedServer) cleanup(ctx context.Context) error {
	s.mu.Lock()
	resolved, started := s.endpointResolved, s.started
	s.mu.Unlock()
	if resolved && !started {
		// Kratos Endpoint may allocate a listener before Run starts any servers.
		// Enter Start once so Serve takes ownership of that listener; Stop can then
		// shut it down. Start also closes it if shutdown wins the scheduling race.
		go func() { _ = s.Start(ctx) }()
		<-s.startEntered
	}
	return s.Stop(ctx)
}

// Preserve Endpointer only for servers that actually implement it.
type managedEndpointer struct {
	*managedServer
	transport.Endpointer
}

func (s *managedEndpointer) Endpoint() (*url.URL, error) {
	endpoint, err := s.Endpointer.Endpoint()
	if err == nil {
		s.mu.Lock()
		s.endpointResolved = true
		s.mu.Unlock()
	}
	return endpoint, err
}
