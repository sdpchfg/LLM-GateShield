# API 说明

## 1. 聊天补全接口

路径：

- `POST /v1/chat/completions`

用途：

- 提供 OpenAI 兼容的聊天补全入口
- 在转发前执行鉴权、限流、输入策略、输入脱敏
- 在返回前执行输出策略、输出脱敏、审计和指标写入

认证：

- `Authorization: Bearer <api_key>`

## 2. 审计查询接口

路径：

- `GET /v1/audit/events`

用途：

- 查询网关已经记录的审计事件

认证：

- `Authorization: Bearer <api_key>`

权限规则：

- 仅 `is_admin: true` 的客户端可访问
- 普通业务客户端访问会返回 `403 forbidden`
- 管理员可以通过 `client_id`、`request_id`、`decision` 等字段过滤查询

支持的查询参数：

- `limit`：返回条数，默认 50，最大 200
- `offset`：分页偏移量，默认 0
- `client_id`
- `request_id`
- `provider`
- `model`
- `route`
- `decision`
- `from`：RFC3339 时间
- `to`：RFC3339 时间

示例：

```bash
curl -H "Authorization: Bearer change-admin-key" \
  "http://127.0.0.1:8080/v1/audit/events?client_id=demo-client&decision=allowed&limit=20&offset=0"
```

返回结构：

```json
{
  "items": [
    {
      "timestamp": "2026-04-24T09:00:00Z",
      "request_id": "req-1",
      "client_id": "demo-client",
      "provider": "openai-compatible",
      "model": "gpt-4o-mini",
      "route": "primary-openai",
      "decision": "allowed"
    }
  ],
  "count": 1,
  "limit": 20,
  "offset": 0
}
```

## 3. 审计导出接口

路径：

- `GET /v1/audit/events/export`

用途：

- 按与查询接口相同的过滤条件导出 CSV

权限：

- 仅 `is_admin: true` 的客户端可访问
- 普通业务客户端访问会返回 `403 forbidden`

示例：

```bash
curl -H "Authorization: Bearer change-admin-key" \
  "http://127.0.0.1:8080/v1/audit/events/export?client_id=demo-client&limit=100" \
  -o audit-events.csv
```

## 4. 配置版本查询接口

路径：

- `GET /v1/admin/config/version`

权限：

- 仅 `is_admin: true` 的客户端可访问

用途：

- 查看当前生效版本和上一个可回滚版本

## 5. 配置回滚接口

路径：

- `POST /v1/admin/config/rollback`

权限：

- 仅 `is_admin: true` 的客户端可访问

用途：

- 回滚到上一个成功加载的配置快照

说明：

- 这是内存级基础回滚，不会改写磁盘上的配置文件
- 如果服务重启，内存中的前一版本信息会丢失

## 6. 健康检查与指标

- `GET /healthz`
- `GET /readyz`
- `GET /metrics`
