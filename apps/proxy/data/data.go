package data

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/messaging"
	"github.com/gucooing/gateapi/pkg/observability"
	"github.com/gucooing/gateapi/pkg/storage"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

var ProviderSet = wire.NewSet(NewData)

// Data owns this application's PostgreSQL and JetStream connections. No
// business schemas, consumers or RPC clients exist until their contracts do.
type Data struct {
	postgres *sql.DB
	nats     *messaging.Client
}

// NewData opens shared infrastructure clients before the application is ready.
// Wire releases them after the HTTP server has drained, or on construction error.
func NewData(ctx context.Context, c *conf.Data, info bootstrap.Info, logger *slog.Logger, metrics *observability.Metrics) (*Data, func(), error) {
	if c.GetPostgres() == nil || c.GetNats() == nil || logger == nil || metrics == nil {
		return nil, nil, errors.New("proxy PostgreSQL, NATS configuration, logger and metrics are required")
	}
	nc := c.GetNats()
	if strings.TrimSpace(nc.GetCredentialsFile()) == "" {
		return nil, nil, errors.New("proxy service-specific NATS credentials file is required")
	}
	// This timeout bounds connection cleanup only, after executions have exited.
	drainTimeout := nc.GetDrainTimeout().AsDuration()
	if drainTimeout <= 0 {
		return nil, nil, errors.New("proxy NATS drain timeout must be positive")
	}
	d := &Data{}
	cleanup := sync.OnceFunc(func() {
		if d.nats != nil {
			drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
			if err := d.nats.Drain(drainCtx); err != nil {
				logger.Error("drain proxy NATS", "error", err)
			}
			cancel()
			if err := d.nats.Close(); err != nil {
				logger.Error("close proxy NATS", "error", err)
			}
		}
		if d.postgres != nil {
			if err := d.postgres.Close(); err != nil {
				logger.Error("close proxy PostgreSQL", "error", err)
			}
		}
	})
	pc := c.GetPostgres()
	var err error
	d.postgres, err = storage.OpenPostgres(ctx, &storage.PostgresConfig{
		DSN: pc.GetDsn(), MaxOpenConns: int(pc.GetMaxOpenConns()), MaxIdleConns: int(pc.GetMaxIdleConns()),
		ConnMaxIdleTime: pc.GetConnMaxIdleTime().AsDuration(), ConnMaxLifetime: pc.GetConnMaxLifetime().AsDuration(),
		PingTimeout: pc.GetPingTimeout().AsDuration(),
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	d.nats, err = messaging.Connect(ctx, &messaging.Config{
		URLs: nc.GetServers(), Name: info.Name + "/" + info.ID, CredentialsFile: nc.GetCredentialsFile(),
		ConnectTimeout: nc.GetConnectTimeout().AsDuration(), ReconnectWait: nc.GetReconnectWait().AsDuration(),
		MaxReconnects: int(nc.GetMaxReconnects()), ReconnectBufferSize: int(nc.GetReconnectBufferSize()),
		DrainTimeout: drainTimeout,
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	// Collectors read native client snapshots only; scraping does not issue I/O.
	if err := metrics.Register(collectors.NewDBStatsCollector(d.postgres, "postgres")); err != nil {
		cleanup()
		return nil, nil, err
	}
	if err := metrics.Register(observability.NATSStats("jetstream", d.nats.JetStream().Conn())...); err != nil {
		cleanup()
		return nil, nil, err
	}
	return d, cleanup, nil
}
