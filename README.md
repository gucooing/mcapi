# GateAPI

本项目按 [当前架构文档](docs/architecture.md) 第 10—16 章组织后端。当前实现服务启动、配置、通信、存储连接、身份上下文、基础观测与代理执行生命周期。业务接口、业务表、计费结算、来源调度算法和 AI 协议适配留在后续实现。

## 服务与目录

| 服务 | 命令 | 业务监听默认值 | 管理监听默认值 | 数据连接 |
| --- | --- | --- | --- | --- |
| 用户接口 | `cmd/user` | HTTP :8000 | 127.0.0.1:9100 | 无 |
| 管理接口 | `cmd/admin` | HTTP :8001 | 127.0.0.1:9101 | 无 |
| AI 代理 | `cmd/proxy` | HTTP :8002 | 127.0.0.1:9102 | PostgreSQL、JetStream |
| 账号 | `cmd/account` | gRPC :9001 | 127.0.0.1:9103 | PostgreSQL、Redis、JetStream |
| 商品计费 | `cmd/billing` | gRPC :9002 | 127.0.0.1:9104 | PostgreSQL、Redis、JetStream |
| 供给调度 | `cmd/scheduler` | gRPC :9003 | 127.0.0.1:9105 | PostgreSQL、Redis、JetStream |
| 用户运营 | `cmd/operations` | gRPC :9004 | 127.0.0.1:9106 | PostgreSQL、JetStream |

服务名为 `gateapi:<service>`，每个进程具有独立实例 ID。`apps/<service>/conf` 是应用自己的配置 Proto 模块；`server` 负责传输，拥有数据的服务通过 `data` 持有长连接。实际业务出现后再添加对应的 `biz`、`service` 和 Ent schema。

`pkg/bootstrap`、`discovery`、`transport`、`identity`、`storage`、`messaging`、`health`、`observability` 只提供公共基础能力。没有额外的 AI 网关、通用 business 服务、业务规则公共包或服务定位器。

## 配置与运行

需要 Go 1.27、Buf、Consul；持有数据的服务还需要各自有权限访问的 PostgreSQL 数据库、Redis 和启用 JetStream 的 NATS。配置文件不自动创建数据库、业务表、消息流或消费者，也不执行迁移。

从仓库根目录运行：

```sh
go run ./cmd/user -conf apps/user/conf
# 其他服务替换 user；-conf 也可指定单个 YAML 文件。
```

配置使用 `${ENV:default}` 占位符；无默认值的 `${ENV}` 必须非空。环境值在 YAML 解析后替换，不作为 YAML 片段执行。每个服务进程分别设置自己的环境变量：

| 配置 | 说明 |
| --- | --- |
| `CONSUL_ADDRESS`、`CONSUL_SCHEME`、`CONSUL_TOKEN` | 注册发现连接；同一个客户端同时负责注册和发现。 |
| `HTTP_ADDR` / `GRPC_ADDR` | 本实例业务监听地址。 |
| `HTTP_ADVERTISE_ADDR` / `GRPC_ADVERTISE_ADDR` | 其他实例实际可达的业务地址。 |
| `MANAGEMENT_ADDR`、`MANAGEMENT_ADVERTISE_ADDR` | 管理监听及 Consul 可达的健康检查地址。跨容器部署必须显式调整默认回环地址。 |
| `POSTGRES_DSN` | 每个数据服务自己的 PostgreSQL 连接串；数据库账号及写入权限按服务分配。 |
| `REDIS_ADDR`、`REDIS_USERNAME`、`REDIS_PASSWORD`、`REDIS_DB` | 账号、计费和调度服务的 Redis 连接；TLS 由对应配置启用。 |
| `NATS_URL`、`NATS_CREDENTIALS_FILE` | 数据服务各自的 NATS 凭据。发布、订阅和 JetStream 权限由 NATS 服务端控制。 |
| `SERVICE_CERT_FILE`、`SERVICE_KEY_FILE`、`SERVICE_CA_FILE` | 内部 gRPC 的服务证书、私钥和信任 CA。 |
| `IDENTITY_SIGNING_KEY_FILE` | 当前服务用于内部身份凭证的 Ed25519 PKCS#8 PEM 私钥。 |
| `TRACING_ENABLED`、`OTLP_ENDPOINT`、`OTLP_INSECURE`、`TRACE_SAMPLE_RATIO` | 可选 OTLP/HTTP 导出；endpoint 为 `host:port`，为空时不导出。 |
| `PROXY_MAX_DURATION` | 一次代理执行的最大时长，默认 `600s`。 |

所有监听、连接池和超时参数以对应应用的 `config.yaml` 为准。Duration 使用 Protobuf JSON 的秒格式（如 `60s`、`300s`），不写 `1m` 或 `5m`。用户和管理 HTTP 入口目前没有业务 RPC 调用；其客户端配置供后续实际服务适配器使用，不在启动时创建无用途的连接。

## 内部通信与生命周期

内部 gRPC 强制 mTLS，证书 DNS SAN 与 `security.tls.service_dns` 一致，例如 `account.gateapi.internal`；服务证书按使用场景具备 serverAuth/clientAuth。服务名与 TLS DNS 身份分别配置，发现结果不能改写认证目标。更新证书、私钥和 CA 文件后，新握手读取新文件；已有连接维持已建立的会话。

`security.identity.verification_key_files` 是“调用服务 DNS → Ed25519 PKIX 公钥 PEM 文件”的显式信任表。接收端同时验证凭证签名、mTLS 调用方、目标服务及有效期。`server.grpc.methods` 按完整 RPC 方法列出允许调用的服务；未列出的调用拒绝。默认公钥信任表为空，启用内部调用前需要配置对应调用方公钥。业务主体、角色权限、封禁和资源归属校验由后续所属业务服务实现。

管理端口提供 `/livez`、`/readyz`、`/metrics`，内部服务还注册标准 gRPC Health。指标包含 Go/process、HTTP/gRPC，以及数据服务的 PostgreSQL 连接池、Redis 连接池、NATS 连接状态与缓冲快照；采集不执行网络查询。正常下线先停止接单和就绪状态，再注销实例、等待已受理任务完成，最后关闭连接。注册或注销失败也会执行资源清理。

代理使用原生 `net/http`，无统一短写超时。应用内的执行管理器为每次调用创建独立截止时间，客户端断开不取消已受理执行；所有后续调用，包括已有 WebSocket 上的调用，都须经过同一受理门禁。已接管连接独立登记，执行结束后关闭。当前没有 AI 业务路由，也没有模拟上游调用。

JetStream 发布需要调用方提供原事件 ID，并等待服务端确认。消费者可使用原生 JetStream API；事务 outbox、业务去重和异步账务处理应在相应领域实现。

## 生成与验证

```sh
make config
make wire
make build
go test ./...
go test -race ./...
go test -race -tags=integration ./pkg/transport ./pkg/discovery
```

构建输出位于 `bin/`，每个服务一个可执行文件。`make api` 与 `make ent` 在没有业务 Proto 或 schema 时跳过；增加相应源文件后再生成。生成文件不手工修改。

测试中的本地 HTTP、TLS 和 gRPC 验证不等同于 PostgreSQL、Redis、NATS、Consul 联调。实际部署还需使用自己的基础设施、证书、数据库账号及消息权限验证连接和生命周期。
