package data_test

import (
	"io"
	"log/slog"
	"testing"

	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/apps/proxy/data"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/observability"
)

func TestNewDataRequiresServiceNATSCredentialsBeforeConnecting(t *testing.T) {
	cfg := &conf.Data{Postgres: &conf.Data_Postgres{}, Nats: &conf.Data_NATS{CredentialsFile: " "}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	metrics, err := observability.NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	result, cleanup, err := data.NewData(t.Context(), cfg, bootstrap.Info{Name: "gateapi:proxy"}, logger, metrics)
	if err == nil || err.Error() != "proxy service-specific NATS credentials file is required" || result != nil || cleanup != nil {
		t.Fatalf("missing credentials should fail before connecting: data=%v cleanup=%v err=%v", result, cleanup != nil, err)
	}
}
