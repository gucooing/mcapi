package server

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/apps/proxy/execution"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/health"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/observability"
	"google.golang.org/protobuf/types/known/durationpb"
)

func newTestHTTP(t *testing.T, address string) (*HTTPServer, *observability.Metrics, *observability.Tracing) {
	t.Helper()
	if address == "" {
		address = "127.0.0.1:0"
	}
	manager, err := execution.NewManager(10 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	h := health.New()
	metrics, err := observability.NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	tracing, err := observability.NewTracing(t.Context(), observability.Config{}, bootstrap.Info{Name: "gateapi:proxy", ID: "http-test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracing.Shutdown(context.WithoutCancel(t.Context())) })
	c := &conf.Server{Http: &conf.Server_HTTP{
		Network: "tcp", Addr: address,
		ReadHeaderTimeout: durationpb.New(time.Second), IdleTimeout: durationpb.New(time.Minute), MaxHeaderBytes: 8192,
	}, Management: &conf.Server_Management{Addr: "127.0.0.1:0", Timeout: durationpb.New(time.Second)}}
	s, cleanup, err := NewHTTPServer(t.Context(), c, manager, NewConnections(), h, metrics, tracing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	if s.http.WriteTimeout != 0 || s.http.ReadTimeout != 0 {
		t.Fatal("global I/O timeout truncates streams")
	}
	return s, metrics, tracing
}

func startTestHTTP(t *testing.T, s *HTTPServer) string {
	t.Helper()
	endpoint, err := s.Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Start(t.Context()) }()
	t.Cleanup(func() {
		if err := s.Stop(t.Context()); err != nil {
			t.Error(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("HTTP Start did not exit after Stop")
		}
	})
	return endpoint.String()
}

func waitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatal("lifecycle operation did not finish")
	}
}

func TestHTTPStopBeforeStartAndEndpointCleanup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint bool
	}{
		{name: "before listener"}, {name: "after endpoint", endpoint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := newTestHTTP(t, "")
			var addresses []string
			if tc.endpoint {
				endpoint, err := s.Endpoint()
				if err != nil {
					t.Fatal(err)
				}
				management, err := s.ManagementEndpoint()
				if err != nil {
					t.Fatal(err)
				}
				addresses = []string{endpoint.Host, management.Host}
				if endpoint.Host == management.Host {
					t.Fatal("management and public endpoint overlap")
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := s.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if err := s.Start(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Endpoint(); !errors.Is(err, http.ErrServerClosed) {
				t.Fatalf("Endpoint after Stop: %v", err)
			}
			for _, address := range addresses {
				listener, err := net.Listen("tcp", address)
				if err != nil {
					t.Fatalf("pre-start listener leaked: %v", err)
				}
				_ = listener.Close()
			}
		})
	}
}

func TestHTTPFailedListenStillCleansConnections(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	s, _, _ := newTestHTTP(t, occupied.Addr().String())
	local, peer := net.Pipe()
	defer peer.Close()
	defer local.Close()
	if _, err := s.connections.Register(local); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context()); err == nil {
		t.Fatal("expected listen failure")
	}
	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("connection survived startup cleanup: %v", err)
	}
}

func TestHTTPManagementListenFailureReleasesPublicListener(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	available, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := available.Addr().String()
	_ = available.Close()
	s, _, _ := newTestHTTP(t, address)
	s.management.Addr = occupied.Addr().String()
	if _, err := s.Endpoint(); err == nil {
		t.Fatal("expected management listen failure")
	}
	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("partially constructed public listener leaked: %v", err)
	}
	_ = listener.Close()
}

func TestHTTPConcurrentStartAndStop(t *testing.T) {
	s, _, _ := newTestHTTP(t, "")
	results := make(chan error, 2)
	begin := make(chan struct{})
	go func() { <-begin; results <- s.Start(t.Context()) }()
	go func() { <-begin; results <- s.Stop(t.Context()) }()
	close(begin)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("concurrent Start and Stop deadlocked")
		}
	}
	if _, err := s.Endpoint(); !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("listener reopened after Stop: %v", err)
	}
}

func TestHTTPClientDisconnectThenStopWaitsForExecutionAndClosesWS(t *testing.T) {
	s, metrics, tracing := newTestHTTP(t, "")
	accepted := make(chan context.Context, 1)
	handlerExited := make(chan struct{})
	workDone := make(chan struct{})
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	s.http.Handler = identity.HTTPBoundary(observe("/test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, complete, err := s.executions.Begin(r.Context())
		if err != nil {
			http.Error(w, "stopping", http.StatusServiceUnavailable)
			return
		}
		accepted <- ctx
		// Execution belongs to the manager, even after the HTTP handler exits.
		go func() {
			defer complete()
			defer close(workDone)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: accepted\n\n")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
		close(handlerExited)
	}), metrics, tracing))
	management, err := s.ManagementEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	address := startTestHTTP(t, s)
	// Stand-in for a previously hijacked WS transport; no WS protocol is built.
	socket, peer := net.Pipe()
	defer peer.Close()
	defer socket.Close()
	remove, err := s.connections.Register(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	socketClosed := make(chan struct{})
	go func() { _, _ = socket.Read(make([]byte, 1)); close(socketClosed) }()

	requestCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, address+"/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	ctx := <-accepted
	cancel()
	_ = response.Body.Close()
	waitSignal(t, handlerExited)
	if ctx.Err() != nil {
		t.Fatal("disconnect canceled accepted execution")
	}
	s.health.SetReady(true)
	s.Drain()
	if s.health.Ready() {
		t.Fatal("draining instance remained ready")
	}
	// This is the same gate a future message on the registered WS must use.
	if _, _, err := s.executions.Begin(t.Context()); !errors.Is(err, execution.ErrStopping) {
		t.Fatalf("new WS call after drain: %v", err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(requestCtx) }()
	readiness, err := client.Get(management.String() + "/readyz")
	if err != nil {
		t.Fatalf("management unavailable while executions drain: %v", err)
	}
	_ = readiness.Body.Close()
	if readiness.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("draining readiness = %d", readiness.StatusCode)
	}
	select {
	case err := <-stopped:
		t.Fatalf("Stop returned before execution completion: %v", err)
	default:
	}
	select {
	case <-socketClosed:
		t.Fatal("WS closed before executions completed")
	default:
	}
	if ctx.Err() != nil {
		t.Fatal("Stop canceled old execution")
	}
	releaseOnce()
	waitSignal(t, workDone)
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop or completion deadlocked")
	}
	waitSignal(t, socketClosed)
}

func TestHTTPStreamingCapabilitiesThroughSharedMiddleware(t *testing.T) {
	t.Run("SSE", func(t *testing.T) {
		s, metrics, tracing := newTestHTTP(t, "")
		release := make(chan struct{})
		releaseOnce := sync.OnceFunc(func() { close(release) })
		defer releaseOnce()
		handlerError := make(chan error, 1)
		s.http.Handler = identity.HTTPBoundary(observe("/stream", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := w.(http.Flusher); !ok {
				handlerError <- errors.New("Flusher lost")
				return
			}
			if _, ok := w.(http.Hijacker); !ok {
				handlerError <- errors.New("Hijacker lost")
				return
			}
			controller := http.NewResponseController(w)
			if err := controller.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
				handlerError <- err
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: first\n\n")
			if err := controller.Flush(); err != nil {
				handlerError <- err
				return
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, err := io.WriteString(w, "data: last\n\n")
			handlerError <- err
		}), metrics, tracing))
		address := startTestHTTP(t, s)
		client := &http.Client{Timeout: 3 * time.Second}
		defer client.CloseIdleConnections()
		response, err := client.Get(address + "/stream")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		first, err := reader.ReadString('\n')
		if err != nil || first != "data: first\n" {
			t.Fatalf("incremental flush: %q, %v", first, err)
		}
		releaseOnce()
		rest, err := io.ReadAll(reader)
		if err != nil || !strings.Contains(string(rest), "data: last") {
			t.Fatalf("stream completion: %q, %v", rest, err)
		}
		if err := <-handlerError; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("hijack", func(t *testing.T) {
		s, metrics, tracing := newTestHTTP(t, "")
		handlerError := make(chan error, 1)
		s.http.Handler = identity.HTTPBoundary(observe("/hijack", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, buffered, err := http.NewResponseController(w).Hijack()
			if err != nil {
				handlerError <- err
				return
			}
			defer conn.Close()
			remove, err := s.connections.Register(conn)
			if err != nil {
				handlerError <- err
				return
			}
			defer remove()
			_, err = buffered.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			if err == nil {
				err = buffered.Flush()
			}
			handlerError <- err
		}), metrics, tracing))
		address := startTestHTTP(t, s)
		client := &http.Client{Timeout: 2 * time.Second}
		defer client.CloseIdleConnections()
		response, err := client.Get(address + "/hijack")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || string(body) != "ok" {
			t.Fatalf("hijacked response: %q, %v", body, err)
		}
		if err := <-handlerError; err != nil {
			t.Fatal(err)
		}
	})
}

func TestHandlerExposesInfrastructureAndOrdinary404(t *testing.T) {
	s, _, _ := newTestHTTP(t, "")
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/livez", http.StatusOK}, {"/readyz", http.StatusServiceUnavailable}, {"/metrics", http.StatusOK},
		{"/", http.StatusNotFound}, {"/v1/responses", http.StatusNotFound}, {"/v1/chat/completions", http.StatusNotFound},
	} {
		t.Run(tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			s.management.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.status)
			}
		})
	}
	for _, route := range []string{"/livez", "/readyz", "/metrics", "/v1/responses", "/"} {
		recorder := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, route, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("public %s = %d, want 404", route, recorder.Code)
		}
	}
	s.health.SetReady(true)
	for _, ready := range []bool{true, false} {
		if !ready {
			s.Drain()
		}
		recorder := httptest.NewRecorder()
		s.management.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		expected := http.StatusOK
		if !ready {
			expected = http.StatusServiceUnavailable
		}
		if recorder.Code != expected {
			t.Fatalf("ready=%v status=%d", ready, recorder.Code)
		}
	}
}
