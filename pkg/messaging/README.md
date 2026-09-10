# messaging

Connect(ctx, *Config) (*Client, error) 创建 NATS 连接及原生 jetstream.JetStream 句柄。完整独立 Config 见 config.go；不创建业务 stream、consumer、outbox 或后台任务框架。

- URLs 必填，接受不含嵌入凭据的 nats:// 或 tls:// 地址；CredentialsFile 与 Token 可选且互斥。TLSConfig 克隆后使用，要求服务器验证和 TLS 1.2 或更新版本。
- ConnectTimeout、ReconnectWait、DrainTimeout 必须正数。MaxReconnects 是 NATS 每台服务器的重连次数限制，0 禁用重连。ReconnectBufferSize 是字节上限，0 禁用断线缓冲。负数非法。
- 初始化 DNS/拨号/握手受调用方 context 和 ConnectTimeout 约束；取消关闭正在握手的 socket。初始化结束移除启动取消回调，后续重连不继承启动 context。
- Publish(ctx, subject, data, messageID) (*jetstream.PubAck, error) 等待服务器确认，不产生新 ID、不自动重试。重投包括确认丢失时必须使用原事件 ID；去重窗口由 stream 配置决定，业务事务幂等由所属服务实现。
- JetStream() jetstream.JetStream 保留原生 stream、consumer、Fetch、Consume 和 Ack API。连接成功不验证当前账号的 JetStream 管理权限或创建资源；所属服务在使用原生 API 时得到具体权限/可用性结果。
- Drain(ctx) error 启动 drain 并等待关闭回调，保留 drain 期间异步错误。ctx 取消或到期会主动关闭连接并返回 context 错误。NATS 的 DrainTimeout 用于订阅 drain，之后还有原生 publisher flush；需要整体期限时由调用方给 ctx 设置 deadline。
- 先停止应用新发布，等待在途发布及原生 consumer 的 Drain/Closed，再调用 Client.Drain。该组件不接管 consumer 回调和业务处理 goroutine。Close() error 用于立即关闭，可重复调用，nil/零值安全。
- 原生连接可由 JetStream().Conn() 读取状态、LastError 和统计。ClosedHandler、DisconnectErrHandler 与 ErrorHandler 由本组件管理；若附加观测回调，必须链式保留已有回调，不能覆盖掉它们。错误包装保留 errors.Is，不输出凭据或服务端原始错误文本。

~~~powershell
go test -mod=readonly -race ./pkg/messaging
go test -mod=readonly -tags=integration -run Integration -v ./pkg/messaging
~~~

实服测试使用 TEST_NATS_URL，可选 TEST_NATS_TOKEN 或 TEST_NATS_CREDENTIALS_FILE；测试账号需能管理随机测试 stream/consumer 并发布、消费。测试验证同 ID 去重、原生消费确认和 drain，清理自己创建的 stream。未设置地址会明确跳过。本地单测使用 fake 或静默 TCP 对端，不是 NATS/JetStream 集成测试。

官方 API 核对来源：

~~~text
https://pkg.go.dev/github.com/nats-io/nats.go@v1.53.1
https://github.com/nats-io/nats.go/blob/v1.53.1/jetstream/README.md
https://github.com/nats-io/nats.go/blob/v1.53.1/jetstream/publish.go
~~~
