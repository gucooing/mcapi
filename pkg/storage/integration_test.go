//go:build integration

package storage

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"os"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is unset; real PostgreSQL was not tested")
	}
	cfg := postgresTestConfig()
	cfg.DSN = dsn
	cfg.PingTimeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := OpenPostgres(ctx, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	// Verify the real database/sql connection can also be used by Ent.
	drv := entsql.OpenDB(dialect.Postgres, db)
	var rows entsql.Rows
	if err := drv.Query(ctx, "SELECT 1", nil, &rows); err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("no result: %v", rows.Err())
	}
	var got int
	if err := rows.Scan(&got); err != nil || got != 1 {
		t.Fatalf("result=%d err=%v", got, err)
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("unexpected result: %v", rows.Err())
	}
}

func TestRedisIntegration(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR is unset; real Redis was not tested")
	}
	cfg := redisTestConfig()
	cfg.Addr = addr
	cfg.Username, cfg.Password = os.Getenv("TEST_REDIS_USERNAME"), os.Getenv("TEST_REDIS_PASSWORD")
	if os.Getenv("TEST_REDIS_TLS") == "1" {
		cfg.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	cfg.PingTimeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := OpenRedis(ctx, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := "gateapi:storage:test:" + rand.Text()
	t.Cleanup(func() {
		defer client.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cleanupCancel()
		if err := client.Del(cleanupCtx, key).Err(); err != nil {
			t.Error(err)
		}
	})
	if err := client.Set(ctx, key, "value", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Get(ctx, key).Result(); err != nil || got != "value" {
		t.Fatalf("result=%q err=%v", got, err)
	}
}
