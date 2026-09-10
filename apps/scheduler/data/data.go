package data

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"

	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/scheduler/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/messaging"
	"github.com/gucooing/gateapi/pkg/observability"
	"github.com/gucooing/gateapi/pkg/storage"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/redis/go-redis/v9"
)

var ProviderSet = wire.NewSet(NewData)

// Data owns only infrastructure clients. Business schemas and repositories are
// introduced with the corresponding domain contracts.
type Data struct {
	Postgres *sql.DB
	Redis    *redis.Client
	NATS     *messaging.Client
}

// NewData verifies storage connectivity before the service becomes ready.
// Both construction failure and process shutdown release acquired resources.
func NewData(ctx context.Context, cfg *conf.Data, info bootstrap.Info, logger *slog.Logger, metrics *observability.Metrics) (*Data, func(), error) {
	natsConfig, err := cfg.NATSConfig(info.Name + "/" + info.ID)
	if err != nil {
		return nil, nil, err
	}
	d := &Data{}
	cleanup := sync.OnceFunc(func() {
		if d.NATS != nil {
			drainCtx, cancel := context.WithTimeout(context.Background(), natsConfig.DrainTimeout)
			if err := d.NATS.Drain(drainCtx); err != nil {
				logger.Error("drain NATS", "error", err)
			}
			cancel()
			_ = d.NATS.Close()
		}
		if d.Redis != nil {
			if err := d.Redis.Close(); err != nil {
				logger.Error("close Redis", "error", err)
			}
		}
		if d.Postgres != nil {
			if err := d.Postgres.Close(); err != nil {
				logger.Error("close PostgreSQL", "error", err)
			}
		}
	})
	d.Postgres, err = storage.OpenPostgres(ctx, cfg.PostgresConfig())
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	d.Redis, err = storage.OpenRedis(ctx, cfg.RedisConfig())
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	d.NATS, err = messaging.Connect(ctx, natsConfig)
	if err != nil {
		cleanup()
		return nil, nil, err
	}

	if err := metrics.Register(collectors.NewDBStatsCollector(d.Postgres, "postgres")); err != nil {
		cleanup()
		return nil, nil, err
	}
	if err := metrics.Register(observability.RedisPoolStats("redis", d.Redis.PoolStats)...); err != nil {
		cleanup()
		return nil, nil, err
	}
	if err := metrics.Register(observability.NATSStats("jetstream", d.NATS.JetStream().Conn())...); err != nil {
		cleanup()
		return nil, nil, err
	}
	return d, cleanup, nil
}
