package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/go-kratos/kratos/v3/transport"
	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/apps/proxy/execution"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/observability"
	"golang.org/x/sync/errgroup"
)

// HTTPServer owns a streaming public listener and a separate management
// listener. Future protocol handlers share its execution and connection owners.
type HTTPServer struct {
	http                    *http.Server
	management              *http.Server
	executions              *execution.Manager
	connections             *Connections
	health                  *health.Health
	network                 string
	advertiseAddr           string
	managementAdvertiseAddr string

	mu                 sync.Mutex
	listener           net.Listener
	managementListener net.Listener
	stopping           bool
	drainOnce          sync.Once
	drainErr           error
	stopOnce           sync.Once
	stopErr            error
}

var _ transport.Server = (*HTTPServer)(nil)
var _ transport.Endpointer = (*HTTPServer)(nil)

func NewHTTPServer(ctx context.Context, c *conf.Server, executions *execution.Manager, connections *Connections, h *health.Health, metrics *observability.Metrics, tracing *observability.Tracing) (*HTTPServer, func(), error) {
	hc, mc := c.GetHttp(), c.GetManagement()
	if hc == nil || mc == nil || executions == nil || connections == nil || h == nil || metrics == nil || tracing == nil {
		return nil, nil, errors.New("proxy HTTP configuration and lifecycle dependencies are required")
	}
	if hc.GetReadHeaderTimeout().AsDuration() <= 0 || hc.GetIdleTimeout().AsDuration() <= 0 || hc.GetMaxHeaderBytes() <= 0 || mc.GetTimeout().AsDuration() <= 0 {
		return nil, nil, errors.New("proxy HTTP header/idle timeouts, header limit and management timeout must be positive")
	}
	network := hc.GetNetwork()
	if network == "" {
		network = "tcp"
	}
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, nil, errors.New("proxy HTTP network must be tcp, tcp4 or tcp6")
	}
	for _, address := range []string{hc.GetAddr(), mc.GetAddr()} {
		if _, _, err := net.SplitHostPort(address); err != nil {
			return nil, nil, errors.New("proxy HTTP listener addresses must include a port")
		}
	}
	for _, address := range []string{hc.GetAdvertiseAddr(), mc.GetAdvertiseAddr()} {
		if address == "" {
			continue
		}
		host, port, err := net.SplitHostPort(address)
		number, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || host == "" || number <= 0 || number > 65535 || net.ParseIP(host).IsUnspecified() {
			return nil, nil, errors.New("proxy advertised addresses must have a reachable host and nonzero port")
		}
	}
	s := &HTTPServer{
		http: &http.Server{
			Addr: hc.GetAddr(), Handler: NewHandler(metrics, tracing),
			ReadHeaderTimeout: hc.GetReadHeaderTimeout().AsDuration(),
			IdleTimeout:       hc.GetIdleTimeout().AsDuration(), MaxHeaderBytes: int(hc.GetMaxHeaderBytes()),
			// Global read/write deadlines would truncate HTTP/SSE/WS streams.
		},
		management: &http.Server{
			Addr: mc.GetAddr(), Handler: newManagementHandler(h, metrics, tracing),
			ReadHeaderTimeout: mc.GetTimeout().AsDuration(), ReadTimeout: mc.GetTimeout().AsDuration(),
			WriteTimeout: mc.GetTimeout().AsDuration(), IdleTimeout: time.Minute, MaxHeaderBytes: 64 << 10,
		},
		executions: executions, connections: connections, health: h,
		network: network, advertiseAddr: hc.GetAdvertiseAddr(), managementAdvertiseAddr: mc.GetAdvertiseAddr(),
	}
	// Wire also invokes cleanup after failed startup. Stop drains before Data
	// is released, even if Endpoint acquired listeners before Start ran.
	return s, func() { _ = s.Stop(ctx) }, nil
}

func (s *HTTPServer) listen() (net.Listener, net.Listener, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return nil, nil, http.ErrServerClosed
	}
	if s.listener == nil {
		listener, err := net.Listen(s.network, s.http.Addr)
		if err != nil {
			return nil, nil, err
		}
		management, err := net.Listen("tcp", s.management.Addr)
		if err != nil {
			_ = listener.Close()
			return nil, nil, err
		}
		s.listener, s.managementListener = listener, management
	}
	return s.listener, s.managementListener, nil
}

// Endpoint advertises only the public listener as a service destination.
func (s *HTTPServer) Endpoint() (*url.URL, error) {
	listener, _, err := s.listen()
	if err != nil {
		return nil, err
	}
	address := s.advertiseAddr
	if address == "" {
		address = listener.Addr().String()
	}
	return &url.URL{Scheme: "http", Host: address}, nil
}

// ManagementEndpoint is used explicitly for Consul's readiness check.
func (s *HTTPServer) ManagementEndpoint() (*url.URL, error) {
	_, listener, err := s.listen()
	if err != nil {
		return nil, err
	}
	address := s.managementAdvertiseAddr
	if address == "" {
		address = listener.Addr().String()
	}
	return &url.URL{Scheme: "http", Host: address}, nil
}

func (s *HTTPServer) Start(ctx context.Context) error {
	listener, management, err := s.listen()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	if err != nil {
		return err
	}
	serve := func(server *http.Server, listener net.Listener) error {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		s.mu.Lock()
		stopping := s.stopping
		s.mu.Unlock()
		if stopping && errors.Is(err, net.ErrClosed) {
			return nil
		}
		// If one listener fails, drain the other too so Start cannot wait
		// forever for the remaining listener before reporting the failure.
		return errors.Join(err, s.Stop(ctx))
	}
	var group errgroup.Group
	group.Go(func() error { return serve(s.http, listener) })
	group.Go(func() error { return serve(s.management, management) })
	return group.Wait()
}

// Drain closes admission before discovery withdrawal. Management remains
// available and unready while execution and output are still finishing.
func (s *HTTPServer) Drain() {
	s.drainOnce.Do(func() {
		s.executions.Stop()
		s.connections.StopAccepting()
		s.health.Drain()
		s.mu.Lock()
		s.stopping = true
		listener := s.listener
		s.mu.Unlock()
		s.http.SetKeepAlivesEnabled(false)
		if listener != nil {
			if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				s.drainErr = err
			}
		}
	})
}

// Stop waits for execution owners, closes idle hijacked transports, and
// finishes HTTP output before releasing either listener. A process stop signal
// does not become a shared deadline for already accepted calls.
func (s *HTTPServer) Stop(ctx context.Context) error {
	s.Drain()
	s.stopOnce.Do(func() {
		<-s.executions.Stop()
		connectionErr := s.connections.Close()
		ctx = context.WithoutCancel(ctx)
		httpErr := s.http.Shutdown(ctx)
		if errors.Is(httpErr, net.ErrClosed) {
			httpErr = nil
		}
		managementErr := s.management.Shutdown(ctx)
		s.mu.Lock()
		listener := s.managementListener
		s.mu.Unlock()
		// Shutdown does not know listeners acquired by Endpoint but not Serve.
		if listener != nil {
			if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				managementErr = errors.Join(managementErr, err)
			}
		}
		s.stopErr = errors.Join(s.drainErr, connectionErr, httpErr, managementErr)
	})
	return s.stopErr
}
