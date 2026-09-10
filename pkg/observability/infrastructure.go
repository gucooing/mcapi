package observability

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
)

// Register adds native collectors to this instance's registry. For PostgreSQL use
// collectors.NewDBStatsCollector(db, "account"); the name is a fixed alias, not a DSN.
// Register during construction and return errors to the application's startup path.
func (m *Metrics) Register(collectors ...prometheus.Collector) error {
	for _, collector := range collectors {
		if collector == nil {
			return errors.New("observability: collector cannot be nil")
		}
		if err := m.registry.Register(collector); err != nil {
			return fmt.Errorf("observability: register collector: %w", err)
		}
	}
	return nil
}

// RedisPoolStats reads the native PoolStats snapshot only during a scrape. Pass
// client.PoolStats, never a callback that performs network I/O. A missing snapshot
// is NaN (unknown), not a healthy zero. name must be a fixed pool alias.
func RedisPoolStats(name string, snapshot func() *redis.PoolStats) []prometheus.Collector {
	labels := prometheus.Labels{"pool": name}
	value := func(read func(*redis.PoolStats) float64) func() float64 {
		return func() float64 {
			if snapshot == nil {
				return math.NaN()
			}
			stats := snapshot()
			if stats == nil {
				return math.NaN()
			}
			return read(stats)
		}
	}
	gauge := func(name, help string, read func(*redis.PoolStats) float64) prometheus.Collector {
		return prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: labels}, value(read))
	}
	counter := func(name, help string, read func(*redis.PoolStats) float64) prometheus.Collector {
		return prometheus.NewCounterFunc(prometheus.CounterOpts{Name: name, Help: help, ConstLabels: labels}, value(read))
	}
	return []prometheus.Collector{
		gauge("redis_pool_connections", "Current Redis pool connections.", func(s *redis.PoolStats) float64 { return float64(s.TotalConns) }),
		gauge("redis_pool_idle_connections", "Idle Redis pool connections.", func(s *redis.PoolStats) float64 { return float64(s.IdleConns) }),
		gauge("redis_pool_in_use_connections", "Redis pool connections in use.", func(s *redis.PoolStats) float64 {
			if s.IdleConns > s.TotalConns {
				return math.NaN()
			}
			return float64(s.TotalConns - s.IdleConns)
		}),
		gauge("redis_pool_pending_requests", "Requests waiting for a Redis pool connection.", func(s *redis.PoolStats) float64 { return float64(s.PendingRequests) }),
		counter("redis_pool_waits_total", "Redis connection acquisition waits.", func(s *redis.PoolStats) float64 { return float64(s.WaitCount) }),
		counter("redis_pool_wait_duration_seconds_total", "Total Redis connection wait time.", func(s *redis.PoolStats) float64 { return float64(s.WaitDurationNs) / float64(time.Second) }),
		counter("redis_pool_timeouts_total", "Redis connection acquisition timeouts.", func(s *redis.PoolStats) float64 { return float64(s.Timeouts) }),
	}
}

// NATSStats exposes local Conn statistics and buffered outgoing bytes. It performs
// no Ping, Flush, or server queries. Disconnected is a known zero for connected;
// an unavailable buffer or missing connection is NaN. name is a fixed alias.
func NATSStats(name string, connection *nats.Conn) []prometheus.Collector {
	labels := prometheus.Labels{"connection": name}
	counter := func(name, help string, read func(nats.Statistics) uint64) prometheus.Collector {
		return prometheus.NewCounterFunc(prometheus.CounterOpts{Name: name, Help: help, ConstLabels: labels}, func() float64 {
			if connection == nil {
				return math.NaN()
			}
			return float64(read(connection.Stats()))
		})
	}
	return []prometheus.Collector{
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "nats_client_connected", Help: "Whether the NATS client is currently connected.", ConstLabels: labels}, func() float64 {
			if connection == nil {
				return math.NaN()
			}
			if connection.IsConnected() {
				return 1
			}
			return 0
		}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "nats_client_buffered_bytes", Help: "Bytes buffered for outgoing NATS messages.", ConstLabels: labels}, func() float64 {
			if connection == nil {
				return math.NaN()
			}
			buffered, err := connection.Buffered()
			if err != nil {
				return math.NaN()
			}
			return float64(buffered)
		}),
		counter("nats_client_received_messages_total", "NATS messages received.", func(s nats.Statistics) uint64 { return s.InMsgs }),
		counter("nats_client_sent_messages_total", "NATS messages sent.", func(s nats.Statistics) uint64 { return s.OutMsgs }),
		counter("nats_client_received_bytes_total", "NATS payload bytes received.", func(s nats.Statistics) uint64 { return s.InBytes }),
		counter("nats_client_sent_bytes_total", "NATS payload bytes sent.", func(s nats.Statistics) uint64 { return s.OutBytes }),
		counter("nats_client_reconnects_total", "NATS client reconnects.", func(s nats.Statistics) uint64 { return s.Reconnects }),
	}
}
