package data

import (
	"crypto/tls"
	_ "github.com/go-sql-driver/mysql"
	"github.com/google/wire"
	"github.com/gucooing/gateapi/apps/admin/conf"
	"github.com/redis/go-redis/v9"
)

// ProviderSet is data providers.
var ProviderSet = wire.NewSet(NewData, NewAuthRepo)

// Data holds the long-lived storage clients shared by repos.
type Data struct {
	rdb *redis.Client
}

// NewData opens the database client and returns it with a cleanup function.
func NewData(c *conf.Data) (*Data, error) {
	rdb := NewRedisClient(c.Redis)
	return &Data{rdb: rdb}, nil
}

func NewRedisClient(cfg *conf.Data_Redis) *redis.Client {
	opts := &redis.Options{
		Addr:         cfg.Addr,
		Username:     cfg.Username,
		Password:     cfg.Password,
		DB:           int(cfg.DB),
		DialTimeout:  cfg.DialTimeout.AsDuration(),  // 建连超时
		ReadTimeout:  cfg.ReadTimeout.AsDuration(),  // 读取超时
		WriteTimeout: cfg.WriteTimeout.AsDuration(), // 写入超时
		PoolSize:     int(cfg.PoolSize),             // 连接池大小
		MinIdleConns: int(cfg.MinIdleConns),         // 最小空闲连接
	}

	if cfg.EnableTls {
		opts.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: cfg.Host,
		}
	}
	client := redis.NewClient(opts)

	return client
}
