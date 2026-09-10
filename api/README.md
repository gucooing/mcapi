# 公共协议

业务协议按领域放在本目录，生成结果写入 `api/gen/<domain>/`。

当前只实现底层框架，尚未定义新的业务 RPC。内部存活检查使用 gRPC 标准 Health 服务，不额外定义业务健康接口。旧版管理员和通用 business 契约已移除。应用部署配置仍由各自 `apps/<application>/conf` 下的独立 Proto 模块管理。
