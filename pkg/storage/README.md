# storage

提供独立的 PostgreSQL、Redis 连接构造函数，不依赖应用 conf，不包含业务仓库或统一资源管理器。完整 Config 字段见 postgres.go、redis.go。

- OpenPostgres(ctx, *PostgresConfig) (*sql.DB, error)：pgx stdlib 驱动，返回值可交给 Ent dialect/sql.OpenDB。MaxOpenConns 必须正数，MaxIdleConns 在 0 到 MaxOpenConns 之间；0 表示不保留空闲连接。
- OpenRedis(ctx, *RedisConfig) (*redis.Client, error)：单 Redis endpoint；PoolSize 同时设置 MaxActiveConns，MinIdleConns 不能超过池上限。包含用户名、密码、TLS 和拨号、读写、池等待超时。关闭命令自动重试，避免隐式重放不确定写入。
- 两者 PingTimeout 必须正数；初始化 Ping 使用调用方 context 与 PingTimeout 中较早的期限，失败关闭刚创建的连接池，成功后的 Close 归调用方。
- Redis 的 DialTimeout、ReadTimeout、WriteTimeout、PoolTimeout 必须正数。两者 ConnMaxIdleTime、ConnMaxLifetime 为 0 时关闭对应过期限制；负数非法。
- Redis Addr 只接受 host:port（IPv6 使用方括号）；TLSConfig 为 nil 时使用普通 TCP，否则克隆配置、验证服务器并要求 TLS 1.2 或更新版本。PostgreSQL TLS 通过 DSN 配置。
- nil 配置/非法配置可用 errors.Is(err, ErrInvalidConfig) 判断；nil context 返回 ErrNilContext。初始化错误不输出 DSN、密码或驱动原始错误文本，并保留 errors.Is 的失败识别能力。运行时直接返回原生客户端，由调用方处理其错误与观测。

验证命令从仓库根执行：

~~~powershell
go test -mod=readonly -race ./pkg/storage
go test -mod=readonly -tags=integration -run Integration -v ./pkg/storage
~~~

integration 标签下，PostgreSQL 从 TEST_POSTGRES_DSN 读取测试连接串；Redis 使用 TEST_REDIS_ADDR，可选 TEST_REDIS_USERNAME、TEST_REDIS_PASSWORD、TEST_REDIS_TLS=1。未设置对应地址会明确跳过，不表示真实服务验证通过。PostgreSQL 测试只执行 SELECT 1 并验证 Ent 适配；Redis 测试使用随机键、短 TTL 并清理该键。

官方 API 核对来源：

~~~text
https://pkg.go.dev/github.com/jackc/pgx/v5@v5.11.0/stdlib
https://redis.io/docs/latest/develop/clients/go/produsage/
https://github.com/redis/go-redis/blob/v9.22.0/options.go
~~~
