# 审计模型

## 目的

审计记录用于问题回溯、安全取证、策略调试和合规查询。它不是 Prometheus 的替代品，而是补充。

## 当前代码中的事件字段

当前实现已经写入以下字段：

- `timestamp`
- `request_id`
- `client_id`
- `provider`
- `model`
- `route`
- `request_method`
- `request_path`
- `source_ip`
- `stream`
- `decision`
- `status_code`
- `upstream_status`
- `latency`
- `upstream_latency`
- `ttft`
- `average_itl`
- `tpot`
- `input_tokens`
- `output_tokens`
- `total_tokens`
- `matched_policies`
- `applied_redaction`
- `error_type`

## 当前支持的后端

- `memory`
- `postgres`

`memory` 适合本地开发和功能验证。  
`postgres` 适合 Linux 服务器或 Kubernetes 环境下的持续审计存储。

## PostgreSQL 表结构

如果配置 `audit.postgres.auto_create_table=true`，程序会自动创建如下表结构：

```sql
CREATE TABLE IF NOT EXISTS audit_events (
    id BIGSERIAL PRIMARY KEY,
    ts TIMESTAMPTZ NOT NULL,
    request_id TEXT NOT NULL,
    client_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    route TEXT NOT NULL,
    request_method TEXT NOT NULL,
    request_path TEXT NOT NULL,
    source_ip TEXT,
    stream BOOLEAN NOT NULL,
    decision TEXT NOT NULL,
    status_code INT NOT NULL,
    upstream_status_code INT,
    latency_ms DOUBLE PRECISION NOT NULL,
    upstream_latency_ms DOUBLE PRECISION,
    ttft_ms DOUBLE PRECISION,
    avg_itl_ms DOUBLE PRECISION,
    tpot_ms DOUBLE PRECISION,
    input_tokens BIGINT,
    output_tokens BIGINT,
    total_tokens BIGINT,
    matched_policies JSONB NOT NULL DEFAULT '[]'::jsonb,
    redactions JSONB NOT NULL DEFAULT '[]'::jsonb,
    error_type TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

## 数据处理原则

- 不保存原始 API Key
- 默认不保存原始 prompt 文本
- 审计里只保留必要元数据、策略命中、脱敏结果和性能信息
- 如果后续需要保存文本摘要，必须先做脱敏或哈希

## 推荐查询场景

- 查询某个客户端被哪些策略拦截
- 查询某个模型最近高延迟请求
- 查询某个 route 的上游错误
- 查询某个时间段的红线内容命中趋势
