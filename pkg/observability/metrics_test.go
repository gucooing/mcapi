package observability

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	dto "github.com/prometheus/client_model/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestMetricsUseRouteTemplatesAndIndependentRegistries(t *testing.T) {
	m, err := NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	const route = "/items/{id}"
	handler := m.HTTPHandler(route, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var gauge dto.Metric
		if err := m.httpInflight.WithLabelValues(route).Write(&gauge); err != nil {
			t.Error(err)
		}
		if gauge.GetGauge().GetValue() != 1 {
			t.Error("inflight was not incremented before handling")
		}
		w.WriteHeader(http.StatusCreated)
	}))
	for _, request := range []struct{ method, path string }{
		{"GET", "/items/private-one?secret=first"}, {"GET", "/items/private-two?secret=second"},
		{"CUSTOM-ONE", "/items/private-three"}, {"CUSTOM-TWO", "/items/private-four"},
	} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(request.method, request.path, nil))
	}
	scrape := httptest.NewRecorder()
	m.Handler().ServeHTTP(scrape, httptest.NewRequest("GET", "/metrics", nil))
	body := scrape.Body.String()
	for _, forbidden := range []string{"private-one", "private-two", "private-three", "CUSTOM-ONE", "secret="} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("unbounded request value leaked into metrics: %s", forbidden)
		}
	}
	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	counts, histograms := 0, uint64(0)
	for _, family := range families {
		for _, metric := range family.Metric {
			switch family.GetName() {
			case "http_server_requests_total":
				counts += int(metric.GetCounter().GetValue())
			case "http_server_request_duration_seconds":
				histograms += metric.GetHistogram().GetSampleCount()
			case "http_server_requests_in_flight":
				if metric.GetGauge().GetValue() != 0 {
					t.Error("inflight leaked")
				}
			}
		}
	}
	if counts != 4 || histograms != 4 {
		t.Fatalf("request/duration counts = %d/%d", counts, histograms)
	}
	scrape2 := httptest.NewRecorder()
	second.Handler().ServeHTTP(scrape2, httptest.NewRequest("GET", "/metrics", nil))
	if strings.Contains(scrape2.Body.String(), route) {
		t.Fatal("registries are not isolated")
	}
}

func TestHTTPInstrumentationPreservesSSEAndWebSocket(t *testing.T) {
	metrics, err := NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	tracing, err := NewTracing(context.Background(), Config{}, bootstrap.Info{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer tracing.Shutdown(context.Background())
	wrap := func(route string, h http.Handler) http.Handler {
		return metrics.HTTPHandler(route, tracing.HTTPHandler(route, h))
	}
	mux := http.NewServeMux()
	release := make(chan struct{})
	mux.Handle("/sse", wrap("/sse", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})))
	mux.Handle("/ws", wrap("/ws", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		kind, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WriteMessage(kind, message)
	})))
	server := httptest.NewServer(mux)
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/sse", nil)
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	response.Body.Close()
	if err != nil || line != "data: first\n" {
		t.Fatalf("SSE was buffered or lost: %q, %v", line, err)
	}
	dialer := websocket.Dialer{HandshakeTimeout: time.Second}
	conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_, message, err := conn.ReadMessage()
	if err != nil || string(message) != "hello" {
		t.Fatalf("WebSocket hijack/echo failed: %v", err)
	}
}

func TestGRPCMetricsCountErrorsAndReleaseInflight(t *testing.T) {
	m, err := NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	method := "/account.v1.Account/Get"
	_, err = m.UnaryServerInterceptor()(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) {
		var gauge dto.Metric
		_ = m.grpcInflight.WithLabelValues(method, "unary").Write(&gauge)
		if gauge.GetGauge().GetValue() != 1 {
			t.Error("gRPC inflight not acquired")
		}
		return nil, status.Error(codes.PermissionDenied, "business rejection")
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatal("middleware changed the result")
	}
	var count, gauge dto.Metric
	_ = m.grpcRequests.WithLabelValues(method, "unary", "PermissionDenied").Write(&count)
	_ = m.grpcInflight.WithLabelValues(method, "unary").Write(&gauge)
	if count.GetCounter().GetValue() != 1 || gauge.GetGauge().GetValue() != 0 {
		t.Fatal("gRPC metrics did not account for completion")
	}
}
