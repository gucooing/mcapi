package observability

import (
	"math"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestInfrastructureSnapshotsAndUnknownValues(t *testing.T) {
	metrics, err := NewMetrics()
	if err != nil {
		t.Fatal(err)
	}
	stats := &redis.PoolStats{TotalConns: 5, IdleConns: 2, PendingRequests: 3, WaitCount: 7, WaitDurationNs: int64(2 * time.Second), Timeouts: 1}
	if err := metrics.Register(RedisPoolStats("account", func() *redis.PoolStats { return stats })...); err != nil {
		t.Fatal(err)
	}
	if err := metrics.Register(RedisPoolStats("missing", nil)...); err != nil {
		t.Fatal(err)
	}
	if err := metrics.Register(NATSStats("events", nil)...); err != nil {
		t.Fatal(err)
	}
	families, err := metrics.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.Metric {
			resource := ""
			for _, label := range metric.Label {
				if label.GetName() == "pool" || label.GetName() == "connection" {
					resource = label.GetValue()
				}
			}
			if resource == "" {
				continue
			}
			value := metric.GetGauge().GetValue()
			if metric.Counter != nil {
				value = metric.Counter.GetValue()
			}
			if resource == "missing" || resource == "events" {
				if !math.IsNaN(value) {
					t.Fatalf("unavailable %s appeared as %v", family.GetName(), value)
				}
			} else {
				known[family.GetName()] = value
			}
		}
	}
	for name, want := range map[string]float64{"redis_pool_in_use_connections": 3, "redis_pool_pending_requests": 3, "redis_pool_waits_total": 7, "redis_pool_wait_duration_seconds_total": 2} {
		if known[name] != want {
			t.Errorf("%s = %v, want %v", name, known[name], want)
		}
	}
}
