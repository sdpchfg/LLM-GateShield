# Linux 部署说明

本项目允许在 Windows 开发，但默认运行目标是 Linux。下面的步骤以 Linux 服务器和 Docker/Kubernetes 为准。

## 1. 前置条件

Linux 服务器需要安装：

- Go 1.22+
- Docker 24+
- kubectl
- 可用的 Kubernetes 集群
- Prometheus 与 Grafana

可选依赖：

- PostgreSQL
- Loki

## 2. 在 Linux 上构建

把仓库拷贝或拉取到 Linux 服务器后执行：

```bash
cd /opt/LLM-GateShield
go mod tidy
go build -o bin/gateshield ./cmd/gateshield
```

说明：

- 当前 Windows 工作区没有 Go 和 Docker，所以这里必须在 Linux 上完成真实编译验证
- 如果 `go mod tidy` 或 `go build` 失败，应先在 Linux 上修复依赖或环境问题，再进入容器化步骤

## 3. 准备运行配置

复制示例配置：

```bash
mkdir -p /etc/llm-gateshield
cp configs/config.example.yaml /etc/llm-gateshield/config.yaml
```

你至少需要修改这些字段：

- `version`
- `security.clients`
- `providers.routes[].base_url`
- `providers.routes[].chat_completions_path`
- `providers.routes[].api_key`
- `providers.routes[].retry`
- `providers.routes[].circuit_breaker`
- `policies`
- `redaction`
- `audit.backend`
- `audit.postgres.dsn`（如果启用 PostgreSQL 审计）

## 4. 进程方式运行

```bash
export GATESHIELD_CONFIG=/etc/llm-gateshield/config.yaml
./bin/gateshield
```

默认接口：

- `http://0.0.0.0:8080/healthz`
- `http://0.0.0.0:8080/readyz`
- `http://0.0.0.0:8080/metrics`
- `http://0.0.0.0:8080/v1/chat/completions`
- `http://0.0.0.0:8080/v1/audit/events`
- `http://0.0.0.0:8080/v1/audit/events/export`
- `http://0.0.0.0:8080/v1/admin/config/version`
- `http://0.0.0.0:8080/v1/admin/config/rollback`

链路排查建议：

- 客户端可以主动传入 `X-Request-ID`
- 如果客户端没有传入，网关会自动生成一个新的请求 ID
- 网关会把该请求 ID 写入响应头、审计事件，并透传给上游模型服务

上游地址配置规则：

- `base_url` 只写协议、域名和公共前缀，不要写完整的 `/chat/completions`
- `chat_completions_path` 写聊天补全接口路径
- OpenAI 官方兼容接口通常使用 `base_url: https://api.openai.com` 和 `chat_completions_path: /v1/chat/completions`
- 智谱 BigModel 通常使用 `base_url: https://open.bigmodel.cn/api/paas/v4` 和 `chat_completions_path: /chat/completions`

## 5. 构建 Docker 镜像

```bash
docker build -f deployments/docker/Dockerfile -t llm-gateshield:0.1.0 .
```

## 6. 通过 Docker 运行

```bash
docker run -d \
  --name llm-gateshield \
  -p 8080:8080 \
  -v /etc/llm-gateshield/config.yaml:/app/config.yaml:ro \
  -e GATESHIELD_CONFIG=/app/config.yaml \
  llm-gateshield:0.1.0
```

## 7. 流式请求说明

当前首版对 `stream=true` 的处理方式是：

- 接受流式请求
- 增量接收上游 SSE
- 按分段窗口执行输出安全检查
- 通过安全检查后分段释放给客户端

这意味着首版比整段缓存后再回放更快，但仍不是完全透明透传。当前跨分段的脱敏规则能力有限，策略拦截以当前待释放窗口为主。

## 8. 部署到 Kubernetes

先创建命名空间：

```bash
kubectl apply -f deployments/k8s/namespace.yaml
```

把运行配置做成 Secret：

```bash
kubectl -n llm-gateshield create secret generic llm-gateshield-config \
  --from-file=config.yaml=/etc/llm-gateshield/config.yaml
```

应用清单：

```bash
kubectl apply -f deployments/k8s/deployment.yaml
kubectl apply -f deployments/k8s/service.yaml
kubectl apply -f deployments/k8s/servicemonitor.yaml
kubectl apply -f deployments/k8s/prometheusrule.yaml
```

如果集群没有 Prometheus Operator，可以跳过 `servicemonitor.yaml`，改为在 Prometheus 中手工配置抓取目标。

## 9. PostgreSQL 初始化

如果你准备使用 PostgreSQL 审计，建议先执行仓库中的 SQL：

```bash
psql "postgres://postgres:postgres@127.0.0.1:5432/llm_gateshield?sslmode=disable" -f deployments/postgres/001_init_audit.sql
psql "postgres://postgres:postgres@127.0.0.1:5432/llm_gateshield?sslmode=disable" -f deployments/postgres/002_audit_indexes.sql
```

说明：

- `001_init_audit.sql` 用于初始化审计表
- `002_audit_indexes.sql` 用于补充常用查询索引
- 如果你保留 `audit.postgres.auto_create_table=true`，程序可以建表，但索引仍建议手工执行

## 10. Prometheus 抓取示例

```yaml
scrape_configs:
  - job_name: llm-gateshield
    static_configs:
      - targets:
          - llm-gateshield.llm-gateshield.svc.cluster.local:8080
    metrics_path: /metrics
```

## 11. Grafana

仓库已提供仪表盘模板：

- [docs/grafana-dashboard.json](grafana-dashboard.json)

告警规则清单：

- [deployments/k8s/prometheusrule.yaml](../deployments/k8s/prometheusrule.yaml)

导入后建议先检查这些面板：

- 请求量
- P95 延迟
- TTFT
- 输出 tok/s
- 策略命中数
- 限流拒绝数
- 上游错误数

## 12. 热更新说明

当前热更新基于配置文件修改时间轮询。

已支持热更新的配置：

- `version`
- `security`
- `providers`
- `policies`
- `redaction`

当前需要重启服务才会生效的配置：

- `server.listen_address`
- `server.read_timeout`
- `server.write_timeout`
- `server.idle_timeout`
- `audit.backend`
- `audit.postgres.*`

基础回滚说明：

- 每次成功热更新后，内存中会保留上一个成功版本
- 可通过 `POST /v1/admin/config/rollback` 回滚
- 这是单步回滚，不是无限历史版本库
- 热更新和回滚都会写入系统级审计记录，便于后续追踪配置变更

## 13. 生产环境加固建议

- 放在 Ingress 或上层 API Gateway 后面
- 用 Secret 或 Vault 管理密钥
- 配置 CPU/内存 requests 与 limits
- 配置 liveness/readiness 探针
- 配置日志采集
- 配置 TLS
- 配置 NetworkPolicy
- 对 PostgreSQL 做备份与保留策略
