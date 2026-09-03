# AI Gateway / Proxy Platform 架构设计

> 状态：Architecture Draft  
> 目标：作为项目总体架构、模块划分、技术选型及后续 Codex 开发的基础设计文档。

---

# 1. 项目概述

本项目是一个面向 AI API 的多协议 Gateway / Proxy 平台。

系统的核心特点不是传统意义上的 API Gateway，而是：

> **用户使用什么协议访问 Gateway，Gateway 就使用对应协议访问上游 AI Provider。**

Gateway 不承担不同 AI 协议之间的统一转换，而是承担：

- 请求接入
- 协议识别
- 协议级请求解析
- 身份认证
- 路由
- Provider 选择
- 负载均衡
- 故障转移
- 限流
- Usage 统计
- Token 统计
- 计费事件生成
- Streaming 处理
- 日志
- 监控
- 链路追踪

同时保持客户端和 Provider 之间原有协议的语义。

例如：

```text
Client
  |
  | OpenAI HTTP API
  v
Gateway
  |
  | OpenAI HTTP API
  v
OpenAI Provider
```

或者：

```text
Client
  |
  | Anthropic HTTP + SSE
  v
Gateway
  |
  | Anthropic HTTP + SSE
  v
Anthropic Provider
```

或者：

```text
Client
  |
  | WebSocket
  v
Gateway
  |
  | WebSocket
  v
Provider
```

或者：

```text
Client
  |
  | gRPC
  v
Gateway
  |
  | gRPC
  v
Provider
```

---

# 2. 核心架构原则

## 2.1 Gateway 不是传统 RPC Microservice

Gateway 是 Data Plane，而不是普通的业务微服务。

不应该强制使用类似：

```text
Proto
  ↓
Generated Service
  ↓
Transport
  ↓
Business Service
```

这种模型。

Gateway 的核心模型是：

```text
Connection
  ↓
Protocol
  ↓
Request / Response Stream
  ↓
Inspect + Forward
```

---

## 2.2 对外协议保持原始协议

核心原则：

```text
Client Protocol == Provider Protocol
```

例如：

```text
OpenAI HTTP
    ↓
OpenAI HTTP
```

```text
Anthropic HTTP
    ↓
Anthropic HTTP
```

```text
WebSocket
    ↓
WebSocket
```

```text
gRPC
    ↓
gRPC
```

不要求统一转换成：

```text
Internal RPC
Unified HTTP API
Unified gRPC API
```

---

# 3. 总体架构

```text
                                  Internet
                                      |
                  +-------------------+-------------------+
                  |                   |                   |
                  v                   v                   v
          +---------------+   +---------------+   +---------------+
          | Gateway Node  |   | Gateway Node  |   | Gateway Node  |
          |      #1       |   |      #2       |   |      #N       |
          +-------+-------+   +-------+-------+   +-------+-------+
                  |                   |                   |
                  +-------------------+-------------------+
                                      |
                              Provider Routing
                                      |
             +------------------------+------------------------+
             |                        |                        |
             v                        v                        v
      +--------------+         +--------------+         +--------------+
      | Provider A   |         | Provider B   |         | Provider C   |
      | OpenAI       |         | Anthropic    |         | Gemini       |
      +--------------+         +--------------+         +--------------+


                    +-----------------------------------+
                    |            Public Plane            |
                    |                                   |
                    | Gateway                           |
                    | User API                          |
                    | Admin API                          |
                    +----------------+------------------+
                                     |
                                Internal RPC
                                     |
                    +----------------v------------------+
                    |          Business Plane           |
                    |                                   |
                    | Auth Service                      |
                    | User Service                      |
                    | Billing Service                   |
                    | Quota Service                     |
                    | Provider Service                  |
                    | Model Service                     |
                    | Config Service                    |
                    +----------------+------------------+
                                     |
                                 Kratos
                                     |
                    +----------------+------------------+
                    |                                   |
                  Redis                               MySQL
                    |
                   MQ
```

```
ai-platform/
│
├── go.mod
├── go.sum
├── Makefile
├── AGENTS.md
│
├── apps/
│   │
│   ├── gateway-api/
│   │   ├── main.go
│   │   ├── internal/
│   │   └── configs/
│   │
│   ├── user-api/
│   │   ├── main.go
│   │   ├── internal/
│   │   └── configs/
│   │
│   ├── admin-api/
│   │   ├── main.go
│   │   ├── internal/
│   │   └── configs/
│   │
│   └── business-service/
│       ├── main.go
│       ├── internal/
│       └── configs/
│   
│
├── api/
│   ├── auth/
│   ├── billing/
│   ├── quota/
│   ├── provider/
│   └── config/
│
├── pkg/
│   ├── types/
│   ├── errors/
│   ├── middleware/
│   ├── discovery/
│   └── clients/
│
├── internal/
│   ├── bootstrap/
│   ├── logger/
│   ├── tracing/
│   └── metrics/
│
├── deploy/
│   ├── docker/
│   └── k8s/
│
└── docs/
    ├── architecture.md
    └── protocol/
```

---

# 4. 三个对外入口

系统存在三个主要的 Public Service。

## 4.1 Gateway

Gateway 是 AI 数据面。

职责：

- AI API 请求接入
- 多协议支持
- Provider Routing
- Streaming
- Request Inspection
- Response Inspection
- Usage Metering
- Rate Limit
- Failover
- Proxy

Gateway 可以部署多个节点。

例如：

```text
gw-ca-01
gw-ca-02
gw-ca-03

gw-us-01
gw-us-02
gw-us-03

gw-eu-01
gw-eu-02
```

客户端可以直接知道这些节点。

---

## 4.2 User API

User API 负责面向普通用户的业务接口。

例如：

```text
/api/v1/user/profile
/api/v1/user/api-keys
/api/v1/user/quota
/api/v1/user/usage
/api/v1/user/billing
/api/v1/user/gateway-nodes
```

User API 不负责 AI Proxy。

---

## 4.3 Admin API

Admin API 负责管理平台。

例如：

```text
/api/v1/admin/users
/api/v1/admin/providers
/api/v1/admin/models
/api/v1/admin/pricing
/api/v1/admin/routes
/api/v1/admin/gateways
/api/v1/admin/config
```

Admin API 不负责 AI Proxy。

---

# 5. 客户端访问模型

客户端不要求经过统一 Load Balancer。

可以由 User API 返回 Gateway Node 列表。

例如：

```http
GET /api/v1/user/gateway-nodes
```

返回：

```json
{
  "version": 12,
  "nodes": [
    {
      "id": "gw-ca-01",
      "endpoint": "https://gw-ca-01.example.com",
      "region": "ca",
      "status": "active"
    },
    {
      "id": "gw-ca-02",
      "endpoint": "https://gw-ca-02.example.com",
      "region": "ca",
      "status": "active"
    },
    {
      "id": "gw-us-01",
      "endpoint": "https://gw-us-01.example.com",
      "region": "us",
      "status": "active"
    }
  ]
}
```

客户端可以自行实现：

- 节点选择
- 健康检查
- 故障转移
- 重试
- Region 选择
- 节点缓存

---

# 6. 为什么 Gateway 不使用 Kratos 作为核心

Kratos 更适合：

```text
Business Service
    |
    +--- gRPC
    |
    +--- Service Discovery
    |
    +--- Load Balancing
    |
    +--- Middleware
```

而 Gateway 的实际需求是：

```text
HTTP/1.1
HTTP/2
SSE
WebSocket
gRPC
Streaming
Protocol Inspection
Connection Management
Transparent Forwarding
```

如果强制使用 Kratos Transport，会造成：

```text
协议模型受限
    ↓
Streaming 能力受限
    ↓
Proxy 行为受限
    ↓
需要绕过框架
    ↓
最终大量自定义
```

因此：

> **Kratos 不作为 Gateway Data Plane 的基础框架。**

---

# 7. Kratos 的正确位置

Kratos 主要用于 Business Plane。

例如：

```text
Gateway
   |
   +---- gRPC ----> Auth Service
   |
   +---- gRPC ----> Quota Service
   |
   +---- gRPC ----> Billing Service
   |
   +---- gRPC ----> Provider Service
   |
   +---- gRPC ----> Config Service
```

Business Service：

```text
Auth Service
Quota Service
Billing Service
Provider Service
Config Service
```

内部使用：

```text
Kratos
  |
  +--- gRPC
  +--- Service Discovery
  +--- Load Balancing
  +--- Middleware
```

---

# 8. Data Plane / Control Plane / Business Plane

系统必须明确区分三个平面。

## 8.1 Data Plane

Data Plane 即 Gateway。

负责：

```text
接收请求
    ↓
协议处理
    ↓
请求检查
    ↓
路由
    ↓
Provider 选择
    ↓
请求转发
    ↓
响应接收
    ↓
响应检查
    ↓
响应转发
```

Data Plane 要求：

- 高性能
- 低延迟
- Streaming
- 尽量无状态
- 不直接依赖数据库
- 尽量减少同步业务调用

---

## 8.2 Control Plane

Control Plane 负责：

```text
Provider
Model
Route
Pricing
Gateway Node
Policy
Quota
Config
```

例如：

```text
Admin
  |
  v
Provider Management
  |
  v
Routing Policy
  |
  v
Config Distribution
  |
  +------> Gateway #1
  +------> Gateway #2
  +------> Gateway #N
```

---

## 8.3 Business Plane

Business Plane 负责：

```text
User
Account
API Key
Quota
Billing
Usage
Permission
```

典型服务：

```text
User Service
Auth Service
Quota Service
Billing Service
Provider Service
Model Service
Config Service
```

---

# 9. Gateway 核心架构

Gateway 内部建议拆成：

```text
gateway/
|
+-- transport/
|
+-- proxy/
|
+-- protocol/
|
+-- routing/
|
+-- upstream/
|
+-- middleware/
|
+-- usage/
|
+-- metrics/
|
+-- tracing/
|
+-- config/
|
+-- health/
|
+-- runtime/
```

总体关系：

```text
                +----------------------+
                |       Client         |
                +----------+-----------+
                           |
                           v
                +----------------------+
                |   Transport Layer    |
                +----------+-----------+
                           |
                           v
                +----------------------+
                | Protocol Dispatcher  |
                +----------+-----------+
                           |
          +----------------+----------------+
          |                |                |
          v                v                v
       HTTP/1.1          gRPC          WebSocket
          |                |                |
          +----------------+----------------+
                           |
                           v
                +----------------------+
                | Middleware Pipeline  |
                +----------+-----------+
                           |
          +----------------+----------------+
          |                |                |
          v                v                v
        Auth            Routing         Metering
                           |
                           v
                  +------------------+
                  | Provider Router  |
                  +--------+---------+
                           |
                           v
                    Provider Pool
```

---

# 10. Proxy Runtime

Proxy Runtime 是整个系统的核心。

它不负责具体业务，而负责：

```text
Connection
Request Stream
Response Stream
Forward
Backpressure
Timeout
Cancellation
Lifecycle
```

基本原则：

```text
Forwarding != Inspection
```

---

# 11. Request Pipeline

```text
Client
  |
  v
Receive Request
  |
  v
Protocol Detection
  |
  v
Authentication
  |
  v
Route Match
  |
  v
Request Inspection
  |
  +----------------------+
  |                      |
  v                      v
Forwarder            Usage Parser
  |                      |
  v                      v
Provider             Usage Context
```

---

# 12. Response Pipeline

```text
Provider
   |
   v
Receive Response
   |
   +-----------------------+
   |                       |
   v                       v
Forwarder             Response Parser
   |                       |
   v                       v
Client                Usage Accumulator
                           |
                           v
                      Usage Event
```

核心模型：

```text
                 +------------------+
                 |      Request     |
                 +--------+---------+
                          |
              +-----------+-----------+
              |                       |
              v                       v
         Forwarding               Inspection
              |                       |
              v                       v
          Provider               Metering
```

Response 同理：

```text
                 +------------------+
                 |     Response     |
                 +--------+---------+
                          |
              +-----------+-----------+
              |                       |
              v                       v
         Forwarding               Inspection
              |                       |
              v                       v
           Client                  Billing
```

---

# 13. Streaming 是核心能力

AI Gateway 必须把 Streaming 当成一等公民。

不能采用：

```text
Provider
  |
  v
完整响应
  |
  v
Parse
  |
  v
发送 Client
```

因为这样会破坏：

- 首 Token 延迟
- Streaming
- 长连接
- 实时输出

正确方式：

```text
Provider
   |
   | Streaming
   v
Gateway
   |
   +---------------------> Client
   |
   +---------------------> Stream Parser
                               |
                               v
                         Usage Accumulator
```

---

# 14. HTTP / SSE

例如 OpenAI SSE：

```text
data: {"choices":[{"delta":{"content":"你"}}]}

data: {"choices":[{"delta":{"content":"好"}}]}

data: {"choices":[{"delta":{"content":"！"}}]}

data: [DONE]
```

Gateway：

```text
Provider
   |
   | SSE Stream
   v
Gateway
   |
   +---------------------------> Client
   |
   +---------------------------> SSE Parser
                                      |
                                      v
                                 Usage Parser
```

Parser 应支持增量处理。

不能要求完整响应已经结束之后才开始处理。

---

# 15. WebSocket

WebSocket 采用：

```text
Frame Forwarding
+
Frame Inspection
```

模型：

```text
Client
   |
   | WebSocket Frame
   v
Gateway
   |
   +---------------------> Provider
   |
   +---------------------> Inspector
```

Parser 可以在：

```text
Text Frame
Binary Frame
Control Frame
```

层进行处理。

---

# 16. gRPC

gRPC 不应该被强制转成 HTTP 内部模型。

应该单独使用 gRPC Runtime。

```text
Client
   |
   | gRPC
   v
Gateway
   |
   +------> gRPC Forward
   |
   +------> Message Inspector
   |
   v
Provider
```

对于 Streaming：

```text
Client
   |
   | gRPC Stream
   v
Gateway
   |
   +----------------------> Provider
   |
   +----------------------> Metering
```

---

# 17. Protocol Adapter

Protocol Adapter 不负责转换协议。

名字虽然叫 Adapter，但职责是：

```text
Protocol Inspection
Protocol Parsing
Usage Extraction
Request Metadata Extraction
Response Metadata Extraction
```

例如：

```text
protocol/
|
+-- http/
|   |
|   +-- openai/
|   +-- anthropic/
|   +-- gemini/
|   +-- custom/
|
+-- websocket/
|
+-- grpc/
|
+-- sse/
```

---

# 18. Protocol Inspector 接口

建议定义统一的协议解析接口。

示例：

```go
type ProtocolInspector interface {
    InspectRequest(ctx *RequestContext) (*RequestMeta, error)

    InspectRequestChunk(
        ctx *RequestContext,
        chunk []byte,
    ) (*UsageDelta, error)

    InspectResponse(
        ctx *ResponseContext,
        chunk []byte,
    ) (*UsageDelta, error)

    OnRequestComplete(
        ctx *RequestContext,
    ) (*Usage, error)

    OnResponseComplete(
        ctx *ResponseContext,
    ) (*Usage, error)
}
```

注意：

这个接口只负责：

```text
Inspect
Parse
Extract
Accumulate
```

不负责：

```text
Forward
Route
Billing DB
```

---

# 19. Usage Model

不同 Provider 的 Usage 表达形式可能不同。

因此必须有自己的内部模型。

建议：

```go
type Usage struct {
    InputTokens            int64
    OutputTokens           int64
    CachedInputTokens      int64
    ReasoningTokens        int64
    AudioInputTokens       int64
    AudioOutputTokens      int64
    ImageInputTokens       int64
    ImageOutputTokens      int64
    TotalTokens            int64
}
```

具体字段可以按照实际 Provider 持续扩展。

---

# 20. Usage Event

Usage Parser 不应该直接访问 Billing Database。

建议：

```go
type UsageEvent struct {
    RequestID   string
    UserID      string
    APIKeyID    string

    Provider    string
    Model       string
    Region      string
    Protocol    string

    Usage       Usage

    StartedAt   time.Time
    FinishedAt  time.Time

    Status      string
    ErrorCode   string
}
```

然后：

```text
Protocol Parser
      |
      v
UsageAccumulator
      |
      v
UsageEvent
      |
      v
Message Queue
      |
      v
Billing Service
```

---

# 21. Billing 架构

不要：

```text
Gateway
  |
  | 每个请求同步调用
  v
Billing Service
  |
  v
Database
```

更推荐：

```text
Gateway
  |
  v
Usage Event
  |
  v
MQ
  |
  v
Billing Service
  |
  +----> Balance
  +----> Usage
  +----> Invoice
  +----> Accounting
```

---

# 22. 为什么使用事件驱动计费

主要原因：

1. 不让 Billing 成为 Proxy 关键路径上的强依赖。
2. Provider 响应速度不应该因为 Billing 延迟而受到影响。
3. 支持异步统计。
4. 支持重复消费和重放。
5. 支持后续重新计算价格。
6. 支持审计。
7. 支持高并发。

---

# 23. Billing 必须支持幂等

同一个 Request 可能因为：

```text
Retry
Gateway Reconnect
Provider Retry
MQ Redelivery
Consumer Retry
```

产生重复事件。

因此：

```text
UsageEvent
```

必须有唯一的：

```text
RequestID
UsageEventID
```

Billing Service 必须保证：

```text
same event -> only charged once
```

---

# 24. Request Usage / Response Usage

不能只依赖 Provider 返回的 Usage。

建议保存：

```text
Request Usage
     |
     v
Provider Response Usage
     |
     v
Gateway Observed Usage
     |
     v
Billing Reconciliation
```

例如：

```text
Request:
    estimated input tokens

Provider:
    reported input tokens
    reported output tokens
    cached tokens

Gateway:
    stream observed data
```

最终：

```text
Usage Reconciliation
```

决定最终计费数据。

---

# 25. Router

Router 是另一个核心模块。

Router 不属于 Protocol 层。

Protocol 层只负责解析：

```text
model
tenant
provider
region
stream
priority
```

然后交给 Router。

---

# 26. Router 输入

推荐：

```go
type RouteRequest struct {
    TenantID    string
    UserID      string
    APIKeyID    string

    Protocol    string
    Model       string
    Provider    string

    Region      string

    Stream      bool

    Priority    int
}
```

Router 输出：

```go
type RouteTarget struct {
    ProviderID  string
    EndpointID  string
    Endpoint    string

    Protocol    string
    Model       string
}
```

---

# 27. Provider Pool

Provider 不应该只是一个 URL。

建议抽象为：

```text
Provider
 |
 +-- Endpoint
 |    |
 |    +-- Address
 |    +-- Protocol
 |    +-- Region
 |    +-- Model
 |    +-- Weight
 |    +-- Health
 |    +-- Latency
 |    +-- Concurrency
 |
 +-- HealthChecker
 |
 +-- LoadBalancer
 |
 +-- CircuitBreaker
 |
 +-- ConnectionPool
```

---

# 28. Provider Routing

例如：

```text
             Request
                |
                v
          Model Router
                |
       +--------+--------+
       |        |        |
       v        v        v
   Provider A Provider B Provider C
       |        |        |
       v        v        v
   Endpoint   Endpoint   Endpoint
```

路由条件可以包括：

```text
Model
Provider
Region
Tenant
User
Cost
Weight
Availability
Latency
Concurrency
Quota
```

---

# 29. Load Balancing

Provider 内部可以支持：

```text
Weighted Round Robin
P2C
Random
Least Connection
Latency Based
Health Based
Cost Based
```

第一阶段可以只实现：

```text
Weighted Round Robin
```

之后再逐步增加。

---

# 30. Health Check

Provider Endpoint 必须有：

```text
Healthy
Unhealthy
Degraded
Draining
Disabled
```

例如：

```text
Endpoint A
    healthy

Endpoint B
    degraded

Endpoint C
    unhealthy
```

Router 不应该把新的请求发送给：

```text
unhealthy
```

对于：

```text
draining
```

节点可以停止接收新的请求，但等待现有 Streaming 完成。

---

# 31. Failover

典型流程：

```text
Request
   |
   v
Provider A
   |
   X
   |
   v
Provider B
   |
   v
Success
```

但是 Streaming 请求必须特别谨慎。

例如：

```text
Client
   |
   v
Provider A
   |
   | 已输出部分 Token
   v
Gateway
   |
   X Provider A 断开
```

此时不能简单：

```text
重新请求 Provider B
```

否则可能导致：

```text
重复输出
重复计费
上下文不一致
结果变化
```

因此：

> **Retry Policy 必须区分 Non-Streaming 和 Streaming。**

---

# 32. Non-Streaming Retry

可以相对容易支持：

```text
Request
  |
  v
Provider A
  |
  X
  |
  v
Provider B
```

前提：

- 请求具备幂等语义
- 请求尚未产生可见副作用
- Provider 支持安全重试

---

# 33. Streaming Retry

默认策略：

```text
Streaming Started
    |
Provider Failure
    |
    X
    |
Stop
```

而不是无条件切 Provider。

后续可设计高级能力：

```text
Replay
Checkpoint
Request ID
Provider Resume
```

但第一阶段不建议复杂化。

---

# 34. Middleware Pipeline

建议 Gateway Middleware：

```text
Connection
    |
    v
Protocol
    |
    v
Request ID
    |
    v
Authentication
    |
    v
Authorization
    |
    v
Rate Limit
    |
    v
Quota
    |
    v
Routing
    |
    v
Usage Inspect
    |
    v
Forward
```

Response：

```text
Provider
    |
    v
Response Inspect
    |
    v
Usage Accumulate
    |
    v
Forward Client
    |
    v
Usage Event
```

---

# 35. Gateway 尽量无状态

Gateway 可以拥有连接级状态：

```text
HTTP Connection
WebSocket Connection
gRPC Stream
Request Context
Stream Buffer
Temporary Usage State
```

但是不能把关键业务状态保存在本地。

不应该依赖：

```text
Local DB
Local User Balance
Local Billing State
Local API Key State
```

应该放：

```text
Redis
MySQL
Message Queue
Business Service
```

---

# 36. Gateway Configuration

Gateway 需要本地缓存配置。

例如：

```text
Provider
Model
Route
Pricing
Gateway Node
Rate Limit
Quota
```

推荐：

```text
Control Plane
    |
    v
Config Service
    |
    v
Config Distribution
    |
    +----> Gateway #1
    +----> Gateway #2
    +----> Gateway #N
```

Gateway 本地应该拥有：

```text
Read-Only Config Cache
```

这样绝大多数请求不需要实时访问 Config Service。

---

# 37. 配置更新

不要每一个请求都：

```text
Gateway
   |
   v
Config Service
   |
   v
Database
```

而应该：

```text
Config Service
    |
    v
Versioned Config
    |
    v
Gateway Cache
```

例如：

```text
config_version = 125
```

Gateway：

```text
local_config_version = 125
```

更新时：

```text
126
127
128
```

逐步同步。

---

# 38. Gateway Node 管理

每个 Gateway Node 应该有：

```text
NodeID
Region
Address
Protocol
Version
Capacity
Status
```

示例：

```json
{
  "id": "gw-ca-01",
  "region": "ca",
  "endpoint": "https://gw-ca-01.example.com",
  "status": "active",
  "version": "1.0.0",
  "capacity": 100
}
```

状态：

```text
active
draining
maintenance
disabled
```

---

# 39. Gateway Drain

Gateway 节点下线的时候：

```text
active
   |
   v
draining
   |
   +---- stop accepting new connection
   |
   +---- wait existing stream
   |
   v
shutdown
```

对于 AI Streaming，这非常重要。

不能直接：

```text
kill -9
```

否则大量请求中断。

---

# 40. Client Gateway Selection

客户端应该缓存 Gateway Node List。

推荐：

```text
User API
    |
    v
Gateway Nodes
    |
    v
Client Cache
    |
    +---- Region Selection
    +---- Health
    +---- Latency
    +---- Failover
```

客户端请求：

```text
GW-1
```

失败：

```text
GW-2
```

失败：

```text
GW-3
```

---

# 41. Public Plane 和 Internal Plane

推荐网络边界：

```text
                    Internet
                       |
         +-------------+-------------+
         |             |             |
       Gateway       User API      Admin API
         |             |             |
         +-------------+-------------+
                       |
                 Internal Network
                       |
         +-------------+-------------+
         |             |             |
      Auth Service Billing Service Quota
                       |
                    Kratos
                       |
             +---------+---------+
             |                   |
           Redis                MySQL
```

Business Service 不应该暴露不必要的 Public Endpoint。

---

# 42. Internal Service Discovery

Business Plane 使用：

```text
Kratos
+
Etcd / Consul
```

例如：

```text
billing-service
```

实例：

```text
billing-01
billing-02
billing-03
```

Gateway：

```text
Gateway
    |
    | gRPC
    v
billing-service
    |
    +---- billing-01
    +---- billing-02
    +---- billing-03
```

这里使用 Kratos 的 Service Discovery + Load Balancing 非常合适。

---

# 43. 两种不同的负载均衡

系统存在两类完全不同的 LB。

## Client -> Gateway

由：

```text
Client
```

负责节点选择。

```text
Client
  |
  +---- GW-1
  +---- GW-2
  +---- GW-3
```

---

## Gateway -> Provider

由：

```text
Gateway Router
```

负责。

```text
Gateway
   |
   +---- Provider A
   +---- Provider B
   +---- Provider C
```

---

## Gateway -> Internal Service

由：

```text
Kratos
```

负责。

```text
Gateway
   |
   v
billing-service
   |
   +---- billing-1
   +---- billing-2
   +---- billing-3
```

三种 LB 不应该混为一谈。

---

# 44. Gateway 和 Business Service 的职责边界

## Gateway

负责：

```text
协议
连接
Streaming
转发
路由
Provider
Usage Inspection
Rate Limit
```

## Business Service

负责：

```text
用户
账户
API Key
余额
Quota
Pricing
Billing
Provider Config
Model Config
权限
```

---

# 45. 不允许 Gateway 直接修改 Billing 核心数据

Gateway 可以：

```text
Generate Usage Event
```

但是不要：

```text
Gateway
    |
    v
UPDATE balance
```

应该：

```text
Gateway
   |
   v
Usage Event
   |
   v
Billing
   |
   v
Transaction
```

这样业务一致性更加容易维护。

---

# 46. Billing 数据流

```text
Client
   |
   v
Gateway
   |
   v
Provider
   |
   v
Gateway
   |
   +------> Client
   |
   +------> Usage Parser
                |
                v
         UsageAccumulator
                |
                v
            UsageEvent
                |
                v
              MQ
                |
                v
         Billing Service
                |
        +-------+-------+
        |               |
        v               v
      Redis           MySQL
```

---

# 47. 可观测性

Gateway 必须具备：

```text
Metrics
Logs
Tracing
```

重点指标：

```text
Request Count
Request Latency
TTFT
Streaming Duration
Token Count
Input Tokens
Output Tokens
Provider Latency
Provider Error
HTTP Error
Rate Limit
Retry Count
Failover Count
Concurrent Connections
Concurrent Streams
```

---

# 48. AI 专用 Metrics

建议增加：

```text
ai_request_total
ai_request_duration
ai_ttft
ai_stream_duration
ai_input_tokens
ai_output_tokens
ai_cached_tokens
ai_reasoning_tokens
ai_provider_errors
ai_provider_failovers
ai_usage_events
ai_billing_events
```

标签建议包括：

```text
provider
model
region
protocol
status
```

注意避免把高基数数据，例如：

```text
user_id
request_id
api_key
```

直接作为 Prometheus 高频 Label。

---

# 49. Request ID

整个链路必须拥有统一 Request ID。

例如：

```text
Request ID:
req_01JXXXXXXXX
```

贯穿：

```text
Client
  |
  v
Gateway
  |
  v
Provider
  |
  v
Usage Event
  |
  v
Billing
```

日志：

```text
request_id
gateway_id
provider
model
user_id
api_key_id
```

---

# 50. Trace

建议：

```text
Client
   |
   v
Gateway
   |
   +---- Auth
   |
   +---- Routing
   |
   +---- Provider
   |
   +---- Billing Event
```

Trace：

```text
Trace
 ├── Gateway Receive
 ├── Auth
 ├── Routing
 ├── Provider Request
 ├── Provider Response
 ├── Usage Parse
 └── Usage Publish
```

---

# 51. 安全

Gateway 至少需要：

```text
TLS
API Key
Authentication
Authorization
Rate Limit
Request Size Limit
Timeout
Connection Limit
```

API Key 示例：

```text
Authorization: Bearer xxx
```

或者：

```text
x-api-key: xxx
```

Gateway 验证：

```text
API Key
   |
   v
Auth Service
   |
   v
User / Tenant
```

验证结果建议短时间缓存。

---

# 52. Rate Limit

Rate Limit 可以按：

```text
User
Tenant
API Key
Provider
Model
IP
Gateway
```

划分。

例如：

```text
100 req/s
100 concurrent streams
1M tokens/min
```

对于 AI 服务，Token Rate Limit 往往比单纯 Request Rate Limit 更有价值。

---

# 53. Concurrency Limit

必须支持：

```text
Max Concurrent Requests
Max Concurrent Streams
Max Provider Connections
```

例如：

```text
Tenant A
    |
    +--- max concurrent = 50
```

如果：

```text
current = 50
```

新请求：

```text
429
```

或者进入排队。

---

# 54. Timeout 模型

至少分开：

```text
Connect Timeout
Request Timeout
Response Header Timeout
Idle Timeout
Stream Timeout
Provider Timeout
```

Streaming 特别注意：

```text
Request Timeout
```

不能简单设置成短时间，否则长时间生成会被误杀。

应该根据：

```text
TTFT
Idle Timeout
Maximum Stream Duration
```

分别控制。

---

# 55. Connection Pool

每种协议都需要不同的连接管理策略。

HTTP：

```text
Connection Reuse
KeepAlive
HTTP/2 Multiplex
```

WebSocket：

```text
One connection
One long-lived session
```

gRPC：

```text
HTTP/2 Multiplexing
Stream Management
```

Gateway 不应该使用统一的 Connection Pool 抽象强行覆盖所有协议。

应该：

```text
HTTP Connection Pool
WebSocket Connection Runtime
gRPC Connection Pool
```

分别实现，再由 Proxy Runtime 统一管理生命周期。

---

# 56. Go 技术栈建议

Gateway 第一阶段建议：

```text
Go
```

基础设施优先使用：

```text
net/http
context
io
sync
atomic
net
```

HTTP：

```text
net/http
```

HTTP Proxy：

```text
自研 Forwarder
```

而不是完全依赖通用 API Gateway。

gRPC：

```text
grpc-go
```

WebSocket：

选择成熟的 Go WebSocket 库。

MQ：

根据基础设施选择：

```text
Kafka
NATS
RabbitMQ
```

配置：

```text
Etcd
Config Service
```

Business Plane：

```text
Kratos
```

---

# 57. Gateway 不应该依赖 Kratos Runtime

Gateway 不应该：

```text
import Kratos HTTP Server
import Kratos Transport
import Kratos Service Definition
```

如果需要：

```text
Gateway -> Billing
Gateway -> Auth
Gateway -> Quota
```

只在 Client 侧使用必要的：

```text
grpc-go
```

或者项目内部已经定义好的 RPC Client。

Kratos 主要存在于 Business Service 内部。

---

# 58. 推荐项目结构

建议整个项目：

```text
ai-platform/
|
+-- gateway/
|   |
|   +-- cmd/
|   |
|   +-- internal/
|       |
|       +-- runtime/
|       +-- transport/
|       +-- proxy/
|       +-- protocol/
|       +-- routing/
|       +-- upstream/
|       +-- middleware/
|       +-- usage/
|       +-- config/
|       +-- health/
|       +-- metrics/
|       +-- tracing/
|
+-- user-api/
|
+-- admin-api/
|
+-- services/
|   |
|   +-- auth-service/
|   +-- billing-service/
|   +-- quota-service/
|   +-- provider-service/
|   +-- model-service/
|   +-- config-service/
|
+-- proto/
|
+-- docs/
|
+-- deploy/
|
+-- scripts/
|
+-- AGENTS.md
```

---

# 59. Gateway 目录结构

建议：

```text
gateway/
|
+-- cmd/
|   +-- gateway/
|
+-- internal/
|
|   +-- runtime/
|   |   +-- runtime.go
|   |   +-- lifecycle.go
|   |   +-- shutdown.go
|   |
|   +-- transport/
|   |   +-- http.go
|   |   +-- http2.go
|   |   +-- websocket.go
|   |   +-- grpc.go
|   |
|   +-- proxy/
|   |   +-- proxy.go
|   |   +-- request.go
|   |   +-- response.go
|   |   +-- stream.go
|   |   +-- lifecycle.go
|   |
|   +-- protocol/
|   |   +-- registry.go
|   |   +-- detector.go
|   |   |
|   |   +-- http/
|   |       +-- openai/
|   |       +-- anthropic/
|   |       +-- gemini/
|   |       +-- custom/
|   |   |
|   |   +-- websocket/
|   |   |
|   |   +-- grpc/
|   |
|   +-- routing/
|   |   +-- router.go
|   |   +-- matcher.go
|   |   +-- balancer.go
|   |   +-- failover.go
|   |   +-- policy.go
|   |
|   +-- upstream/
|   |   +-- pool.go
|   |   +-- endpoint.go
|   |   +-- health.go
|   |   +-- breaker.go
|   |
|   +-- middleware/
|   |   +-- auth.go
|   |   +-- rate_limit.go
|   |   +-- quota.go
|   |   +-- request_id.go
|   |
|   +-- usage/
|   |   +-- accumulator.go
|   |   +-- event.go
|   |   +-- publisher.go
|   |
|   +-- config/
|   |   +-- watcher.go
|   |   +-- cache.go
|   |
|   +-- metrics/
|   |
|   +-- tracing/
|   |
|   +-- health/
|
+-- pkg/
    +-- model/
    +-- protocol/
    +-- usage/
```

---

# 60. Transport 层职责

Transport 只负责：

```text
Accept Connection
Parse Protocol
Create Context
Manage Lifecycle
```

不要让 Transport 决定：

```text
Provider
Billing
Pricing
```

---

# 61. Proxy 层职责

Proxy 负责：

```text
Request Forwarding
Response Forwarding
Stream Copy
Connection Lifecycle
Backpressure
Cancellation
Timeout
```

它不知道：

```text
Token 多少钱
用户有多少余额
Provider 是什么业务
```

---

# 62. Protocol 层职责

Protocol 负责：

```text
Parse Request
Parse Response
Detect Streaming
Extract Model
Extract Usage
Extract Finish Status
```

它不负责：

```text
Route
Billing
Database
Provider Selection
```

---

# 63. Routing 层职责

Routing：

```text
Select Provider
Select Endpoint
Load Balance
Health
Failover
```

输入：

```text
RouteRequest
```

输出：

```text
RouteTarget
```

---

# 64. Usage 层职责

Usage：

```text
Receive Parsed Usage
Accumulate
Reconcile
Generate UsageEvent
```

不直接负责：

```text
Billing Transaction
```

---

# 65. Billing Service

Billing Service：

```text
UsageEvent
   |
   v
Billing
   |
   +--- Pricing
   |
   +--- Balance
   |
   +--- Quota
   |
   +--- Invoice
   |
   +--- Ledger
```

---

# 66. Provider Service

Provider Service 负责配置：

```text
Provider
Endpoint
Credential
Model
Region
Weight
Capability
Status
```

Gateway 只读取配置。

不要让 Gateway 直接修改 Provider 数据。

---

# 67. Model Service

Model Service：

```text
Model
Provider
Capability
Protocol
Pricing
Context Limit
Input Token Price
Output Token Price
```

例如：

```text
model-x
 |
 +--- provider-a
 +--- provider-b
 +--- provider-c
```

---

# 68. Pricing

价格不要写死在 Gateway。

应该由 Control Plane 管理：

```text
Model Pricing
Provider Pricing
Tenant Pricing
User Pricing
```

例如：

```text
model
provider
currency
input_price
output_price
cached_input_price
reasoning_price
```

Gateway 只缓存必要的计费配置。

---

# 69. API Key

API Key 存在于 Business Plane。

Gateway：

```text
API Key
   |
   v
Auth
   |
   v
Identity
```

Gateway 不应该自行维护完整用户数据库。

可以做本地：

```text
short TTL cache
```

提高性能。

---

# 70. Cache

Gateway 适合缓存：

```text
Provider Config
Model Config
Route Config
Auth Result
Quota Snapshot
Gateway Node Config
Pricing Config
```

但缓存必须：

```text
Versioned
Expirable
Refreshable
```

---

# 71. 故障处理原则

系统要区分：

```text
Client Error
Provider Error
Gateway Error
Business Error
```

例如：

```text
401
403
429
408
500
502
503
504
```

不能所有错误都转成：

```text
500
```

否则客户端无法正确处理。

---

# 72. Provider Error

Provider：

```text
429
500
502
503
504
timeout
connection reset
```

Gateway 应根据错误类型判断：

```text
Retryable
Non-Retryable
Failover
```

---

# 73. Streaming Error

Streaming 已经开始之后：

```text
HTTP headers 已发送
部分数据已经输出
```

此时无法重新修改 HTTP Status Code。

所以：

> **Streaming 的错误处理必须通过协议自身的错误语义表达。**

不能依赖：

```text
HTTP 500
```

来表示所有 Streaming 错误。

---

# 74. API Gateway 的可扩展性

以后增加 Provider：

```text
provider/
    openai/
    anthropic/
    gemini/
    xxxxx/
```

主要增加：

```text
Protocol Inspector
Usage Parser
Provider Config
Routing Policy
```

而不应该修改：

```text
Proxy Runtime
Billing
Core Router
Connection Runtime
```

---

# 75. 新增协议

以后新增：

```text
Realtime Protocol
New WebSocket Protocol
Custom HTTP Protocol
New gRPC API
```

应该做到：

```text
protocol/new-protocol/
```

即可。

核心 Runtime 不应该变化。

---

# 76. Design Principle：解析不等于转换

这是本项目非常重要的一条原则。

允许：

```text
Parse
Inspect
Measure
Route
```

不要求：

```text
Transform
Convert
Normalize
```

例如：

```text
OpenAI Request
    |
    +---- Inspect
    |
    +---- Forward Original Request
```

而不是：

```text
OpenAI Request
    |
    v
Unified Request
    |
    v
Provider Request
```

---

# 77. Design Principle：Forwarding 优先

Proxy 的核心职责是：

```text
Fast Forward
```

而不是：

```text
Heavy Processing
```

所以解析系统必须避免：

```text
Full Body Buffer
```

优先使用：

```text
Streaming Parse
Incremental Decode
Zero/Low Copy
Bounded Buffer
```

---

# 78. Design Principle：Data Plane 尽量不阻塞

不应该：

```text
Request
  |
  v
DB
  |
  v
Billing
  |
  v
Provider
```

应该：

```text
Request
  |
  +---- Auth Cache
  |
  +---- Route Cache
  |
  v
Provider
```

然后异步：

```text
Usage
  |
  v
MQ
  |
  v
Business Service
```

---

# 79. Design Principle：Control Plane 不进入高频数据路径

例如：

```text
Provider Config
```

应该提前：

```text
Control Plane
    |
    v
Gateway Local Cache
```

而不是：

```text
Every Request
    |
    v
Control Plane
```

---

# 80. Gateway 多实例

部署：

```text
Gateway #1
Gateway #2
Gateway #3
Gateway #N
```

每个节点都拥有：

```text
同一份配置
同一套 Provider Pool
同一套 Routing Policy
```

但连接状态只存在于本节点。

---

# 81. Gateway 水平扩展

扩容：

```text
GW-01
GW-02
GW-03
```

变为：

```text
GW-01
GW-02
GW-03
GW-04
GW-05
GW-06
```

不要求修改 Business Service。

User API 返回新的 Gateway Node。

---

# 82. Gateway Node Discovery

推荐：

```text
Admin API
   |
   v
Gateway Registry
   |
   v
Gateway Node List
```

或者：

```text
Config Service
   |
   v
Gateway Registry
```

User API 读取：

```text
active gateway nodes
```

然后返回给客户端。

---

# 83. Gateway Registration

Gateway 启动：

```text
Gateway
   |
   v
Register
   |
   v
Gateway Registry
```

定期：

```text
Heartbeat
```

退出：

```text
Draining
   |
   v
Deregister
```

---

# 84. Gateway Registry

推荐保存：

```text
Node ID
Endpoint
Region
Protocol
Version
Capacity
Status
Last Heartbeat
```

---

# 85. Admin 管理 Gateway

Admin API 可以：

```text
List Gateway
Get Gateway
Disable Gateway
Drain Gateway
Enable Gateway
View Gateway Metrics
```

例如：

```text
gw-ca-01
    status = active

gw-ca-02
    status = draining

gw-ca-03
    status = maintenance
```

---

# 86. 项目部署模型

推荐：

```text
                    Internet
                        |
             +----------+----------+
             |          |          |
             v          v          v
           GW-01      GW-02      GW-03
             |          |          |
             +----------+----------+
                        |
                    Provider
```

User API：

```text
User API #1
User API #2
```

Admin API：

```text
Admin API #1
Admin API #2
```

Business Service：

```text
Billing #1
Billing #2
Billing #3
```

全部可以独立扩容。

---

# 87. Kubernetes 部署

推荐：

```text
Deployment:
    gateway
    user-api
    admin-api
    auth-service
    billing-service
    quota-service
```

Gateway：

```text
Deployment replicas=N
```

每个 Pod：

```text
one Gateway runtime
```

但 Gateway 节点的外部访问地址最好具有稳定语义。

如果需要让客户端识别 Node，可以通过：

```text
Gateway Registry
```

管理实际 Endpoint。

---

# 88. 关于 Gateway 与 K8s Service

Gateway 本身不一定需要通过：

```text
LoadBalancer Service
```

统一隐藏所有节点。

如果客户端需要知道节点，可以：

```text
Service / Registry
    |
    v
Gateway Node List
```

同时可以存在：

```text
global-gateway.example.com
```

作为方便访问的统一入口。

因此可以兼容：

```text
Direct Node
+
Global LB
```

两种方式。

---

# 89. 第一阶段 MVP

不建议一开始支持所有协议。

第一阶段建议：

```text
HTTP/1.1
SSE
OpenAI-compatible API
```

完成：

```text
Proxy
Routing
Auth
Usage
Billing Event
Health
Metrics
```

---

# 90. 第二阶段

加入：

```text
Anthropic
Gemini
WebSocket
```

重点完善：

```text
Protocol Parser
Streaming Parser
Provider Routing
Failover
```

---

# 91. 第三阶段

加入：

```text
gRPC
HTTP/2
更多 AI Protocol
Realtime Protocol
```

完善：

```text
Connection Management
Advanced Metering
Advanced Routing
```

---

# 92. 第一阶段不要做的事情

不要一开始做：

```text
协议统一转换
复杂 Service Mesh
全自动 Provider AI Routing
自动模型决策
复杂分布式事务
动态代码插件系统
```

优先保证：

```text
Proxy 正确
Streaming 正确
Billing 正确
Routing 正确
Failover 正确
```

---

# 93. Gateway 核心接口建议

核心接口应尽量小。

例如：

```go
type Proxy interface {
    Serve(ctx context.Context, req *Request) error
}
```

Router：

```go
type Router interface {
    Route(ctx context.Context, req *RouteRequest) (*RouteTarget, error)
}
```

Inspector：

```go
type ProtocolInspector interface {
    InspectRequest(
        ctx *RequestContext,
    ) (*RequestMeta, error)

    InspectResponseChunk(
        ctx *ResponseContext,
        chunk []byte,
    ) (*UsageDelta, error)
}
```

Usage：

```go
type UsagePublisher interface {
    Publish(ctx context.Context, event *UsageEvent) error
}
```

---

# 94. Request Context

建议：

```go
type RequestContext struct {
    RequestID string

    UserID    string
    TenantID  string
    APIKeyID  string

    Protocol  string
    Model     string
    Provider  string

    Stream    bool

    StartTime time.Time
}
```

注意：

RequestContext 只表示一次请求，不应该保存全局业务状态。

---

# 95. Stream Context

Streaming 请求建议单独维护：

```go
type StreamContext struct {
    RequestID string

    StartedAt time.Time

    InputTokens  int64
    OutputTokens int64

    BytesIn  int64
    BytesOut int64

    FirstByteAt  time.Time
    FirstTokenAt time.Time

    Status string
}
```

---

# 96. Backpressure

Streaming Proxy 必须考虑：

```text
Provider Output
      |
      v
Gateway
      |
      v
Client
```

如果：

```text
Provider > Client
```

必须有背压。

不能无限缓存。

建议：

```text
Bounded Buffer
Flow Control
Write Deadline
Cancellation
```

---

# 97. Memory Safety

AI 请求可能非常大。

禁止无上限：

```text
io.ReadAll(body)
```

尤其：

```text
large context
large tool schema
large images
large multimodal request
```

要使用：

```text
Max Request Body
Streaming Parse
Bounded Buffer
```

---

# 98. File / Multipart

如果以后支持：

```text
Image Upload
Audio Upload
File Upload
```

Protocol Parser 必须支持：

```text
Multipart
Streaming Upload
Binary Payload
```

不应该简单地：

```text
ReadAll
```

---

# 99. Multimodal

未来可能出现：

```text
Text
Image
Audio
Video
File
```

Usage 也需要扩展：

```text
Input Tokens
Output Tokens
Image Units
Audio Seconds
Video Units
File Units
```

因此 Usage 模型必须设计成可扩展结构。

---

# 100. 最终架构图

整个系统最终建议保持如下结构：

```text
                                      INTERNET
                                          |
                    +---------------------+---------------------+
                    |                     |                     |
                    v                     v                     v
             +-------------+       +-------------+       +-------------+
             |   Gateway   |       |   User API  |       |  Admin API  |
             |  DataPlane  |       |  Public API |       | Management  |
             +------+------+\      +------+------+\      +------+------+
                    |                    |                    |
                    |                    +---------+----------+
                    |                              |
                    |                        Internal RPC
                    |                              |
                    |                              v
                    |                  +------------------------+
                    |                  |     Business Plane     |
                    |                  |                        |
                    |                  | Auth                   |
                    |                  | User                   |
                    |                  | Billing                |
                    |                  | Quota                  |
                    |                  | Provider               |
                    |                  | Model                  |
                    |                  | Config                 |
                    |                  +-----------+------------+
                    |                              |
                    |                            Kratos
                    |                              |
                    |                    +---------+---------+
                    |                    |                   |
                    |                  Redis               MySQL
                    |                    |
                    |                   MQ
                    |
                    |
                    |    Protocol Proxy
                    |
                    +------------------+
                    |                  |
                    v                  v
             +-------------+    +-------------+
             | HTTP/SSE    |    | WebSocket   |
             +------+------+    +------+------+
                    |                  |
                    +--------+---------+
                             |
                             v
                      +-------------+
                      |    Router   |
                      +------+------+ 
                             |
                             v
                    +--------------------+
                    |   Provider Pool    |
                    +---------+----------+
                              |
              +---------------+---------------+
              |               |               |
              v               v               v
         +---------+     +---------+     +---------+
         | OpenAI  |     |Anthropic|     | Gemini  |
         +---------+     +---------+     +---------+

```

---

# 101. 核心数据流

## Request

```text
Client
  |
  v
Gateway
  |
  +-- Protocol Detection
  |
  +-- Authentication
  |
  +-- Request Inspection
  |
  +-- Route
  |
  +-- Provider Selection
  |
  +-- Forward
  |
  v
Provider
```

## Response

```text
Provider
  |
  v
Gateway
  |
  +-- Response Inspection
  |
  +-- Usage Accumulation
  |
  +-- Response Forward
  |
  v
Client
```

## Billing

```text
Usage
  |
  v
Usage Event
  |
  v
MQ
  |
  v
Billing Service
  |
  +-- Pricing
  +-- Balance
  +-- Quota
  +-- Ledger
```

---

# 102. 最终技术决策

## Gateway

采用：

```text
Go
```

核心运行时：

```text
Go Standard Library
+
成熟协议库
+
自研 Proxy Runtime
+
自研 Protocol Inspector
+
自研 Routing Engine
+
自研 Usage Metering
```

---

## Business Services

采用：

```text
Kratos
```

用于：

```text
gRPC
Service Discovery
Load Balancing
Middleware
Business RPC
```

---

## Gateway 不使用 Kratos Transport 作为核心

原因：

```text
Gateway 是 Proxy
而不是普通 RPC Service
```

---

# 103. 最核心的设计边界

最终系统遵循：

```text
                   CLIENT
                      |
                      v
              +---------------+
              | AI Gateway    |
              |               |
              | Proxy Runtime |
              | Protocol      |
              | Routing       |
              | Metering      |
              +-------+-------+
                      |
              原协议继续向上游
                      |
                      v
                 PROVIDER
```

与此同时：

```text
                    Gateway
                       |
                   Internal RPC
                       |
                       v
              +-------------------+
              | Business Services |
              |                   |
              | Auth              |
              | Billing           |
              | Quota             |
              | Provider          |
              | User              |
              | Config            |
              +---------+---------+
                        |
                      Kratos
                        |
                  Redis / MySQL / MQ
```

最终目标不是：

> “把所有东西做成 Kratos 微服务。”

而是：

> **把 Proxy Data Plane 和传统 Business Microservice 分开，各自使用最适合自己的技术模型。**

---

# 104. Codex 开发约束

后续使用 Codex 开发时，应遵循以下原则：

```text
1. 不要将 Gateway 改造成传统 Kratos Service。

2. 不要为了统一内部模型而强制转换 Provider Protocol。

3. 不要把 HTTP/SSE/WebSocket/gRPC 强制统一为单一 Transport。

4. Streaming 必须保持 Streaming。

5. Proxy Forwarding 与 Protocol Inspection 必须解耦。

6. Usage Parser 不应该直接操作 Billing Database。

7. Billing 通过 Usage Event 与 Gateway 解耦。

8. Gateway Data Plane 尽可能 Stateless。

9. Provider Routing 必须独立于 Protocol Parser。

10. Client -> Gateway 与 Gateway -> Provider 是两套独立的负载均衡体系。

11. Gateway -> Internal Business Service 可以使用 Kratos/gRPC。

12. 不要因为 Business Service 使用 Kratos，而让 Gateway Data Plane 受到 Kratos API/Transport 的限制。

13. 所有 Streaming 实现必须考虑 Backpressure、Cancellation、Timeout 和 Graceful Shutdown。

14. 所有 Billing 事件必须支持幂等。

15. 所有 Provider Failover 必须区分 Streaming 和 Non-Streaming。

16. Gateway 不允许无上限缓存完整 Request/Response Body。

17. 优先增量解析，而不是完整 Buffer 后解析。

18. 新增协议应该通过 Protocol Inspector / Adapter 扩展，而不是修改 Proxy Runtime 核心。

19. 新增 Provider 应尽量只影响 Provider Config、Protocol Parser、Usage Parser 和 Routing Policy。

20. 核心 Runtime 应保持协议无关。
```

---

# 105. 开发优先级

建议严格按照以下顺序：

```text
Phase 1
|
+-- Proxy Runtime
+-- HTTP/1.1
+-- SSE
+-- OpenAI-compatible
|
+-- Request Inspector
+-- Response Inspector
+-- Usage Meter
+-- Provider Router
+-- Basic LB
+-- Basic Health Check
|
v

Phase 2
|
+-- Anthropic
+-- Gemini
+-- WebSocket
+-- Rate Limit
+-- Quota
+-- Failover
|
v

Phase 3
|
+-- gRPC
+-- HTTP/2
+-- Advanced Routing
+-- Cost Based Routing
+-- Advanced Metering
|
v

Phase 4
|
+-- Realtime Protocol
+-- More Providers
+-- Advanced Streaming Recovery
+-- Global Routing
+-- Multi-Region
```

---

# 106. 架构总结

本项目不是：

```text
Traditional Microservice Gateway
```

而是：

```text
AI Protocol-aware Proxy Platform
```

核心架构：

```text
                 Public
                   |
        +----------+----------+
        |          |          |
      Gateway    User API   Admin API
        |
        |
        v
   Protocol Proxy
        |
        v
     Router
        |
        v
 Provider Pool
        |
        v
    AI Provider


Gateway
   |
   | Internal RPC
   v
Business Services
   |
   v
Kratos
   |
   +--- Redis
   +--- MySQL
   +--- MQ
```

最终原则：

```text
             Data Plane
                 |
        自研 Proxy Runtime
                 |
       Protocol + Streaming
                 |
        Routing + Metering
                 |
                 v
             Provider


             Business Plane
                 |
               Kratos
                 |
         Internal Microservices
                 |
          Billing / User / Auth
```

**Data Plane 追求协议自由、高性能、Streaming 和可观测性。**

**Business Plane 追求业务一致性、服务治理和微服务化。**

两者通过内部 RPC 连接，但不应该互相限制。

这个边界是整个系统最重要的架构决策。