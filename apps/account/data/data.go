package data

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/account/conf"
	accountent "github.com/gucooing/gateapi/apps/account/data/ent"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"github.com/gucooing/gateapi/pkg/messaging"
	"github.com/gucooing/gateapi/pkg/observability"
	"github.com/gucooing/gateapi/pkg/storage"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/redis/go-redis/v9"
)

var ProviderSet = wire.NewSet(NewData)

// Data owns long-lived infrastructure clients and the account service's typed
// Ent client. Business repositories are introduced with their domain
// contracts; the Ent client still shares the storage pool created here.
type Data struct {
	Postgres *sql.DB
	// Ent shares the Postgres pool above. It is the account service's typed
	// database client; the underlying pool remains created by pkg/storage.
	Ent   *accountent.Client
	Redis *redis.Client
	NATS  *messaging.Client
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
		if d.Ent != nil {
			if err := d.Ent.Close(); err != nil {
				logger.Error("close Ent client", "error", err)
			}
			d.Ent = nil
			d.Postgres = nil
		} else if d.Postgres != nil {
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
	d.Ent = accountent.NewClient(accountent.Driver(entsql.OpenDB(dialect.Postgres, d.Postgres)))
	if err := d.Ent.Schema.Create(ctx); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("auto-migrate account schema: %w", err)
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
