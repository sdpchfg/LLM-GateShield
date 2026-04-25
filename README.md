# LLM-GateShield

LLM-GateShield 是一个面向大模型 API 调用链路的统一网关，目标是把“大模型可观测”和“大模型防火墙”合并到同一个 OpenAI 兼容入口中。

该项目后续会在“大模型防火墙”层面接入负责相关工作模型，目前该版本无接入大模型防火墙。

它适合部署在业务系统和上游大模型服务之间，统一完成鉴权、限流、审计、脱敏、策略拦截、上游转发、Prometheus 指标采集和 Grafana 展示。

## 项目定位

很多团队在使用通用大模型 API 或本地部署大模型时，会遇到这些问题：

- 模型响应慢，但缺少 TTFT、ITL、TPOT、token/s 等可量化指标
- 不同模型、不同客户端、不同上游供应商缺少统一监控
- API Key 分散在业务系统中，权限边界不清晰
- Prompt 和模型输出缺少安全检查、审计和脱敏
- 想新增敏感词、策略或模型路由时，需要改业务代码

LLM-GateShield 的作用是提供一个统一入口：

```text
业务客户端
  -> LLM-GateShield
  -> 安全治理、审计、指标采集、路由转发
  -> OpenAI 兼容上游模型服务
```

## 核心功能

### OpenAI 兼容代理

- 提供 `POST /v1/chat/completions`
- 支持非流式请求
- 支持基础流式 SSE 请求
- 支持 OpenAI 兼容上游
- 支持自定义 `base_url` 和 `chat_completions_path`
- 支持模型映射，例如把外部模型名映射到上游真实模型名

### 大模型调用指标

已暴露 Prometheus 指标，包括：

- 请求总量
- 当前并发请求数
- 总延迟 `Latency`
- 上游延迟
- 首 token 时间 `TTFT`
- 平均 token 间隔 `ITL`
- 每输出 token 耗时 `TPOT`
- 输入 tokens
- 输出 tokens
- 总 tokens
- 输出 tok/s
- 总 tok/s
- 鉴权失败次数
- 限流拒绝次数
- 策略命中次数
- 策略拦截次数
- 脱敏次数
- 上游错误次数
- 上游重试次数
- 熔断打开拒绝次数

### 大模型防火墙

请求进入上游模型前会执行：

- 客户端 API Key 鉴权
- 客户端模型权限校验
- 基于客户端的限流
- 请求体大小限制
- 输入策略检查
- 输入脱敏
- 请求 ID 生成或透传

上游模型返回后会执行：

- 输出策略检查
- 输出脱敏
- token 和性能指标采集
- 审计写入
- 安全化错误返回

### 策略系统

首版支持：

- `keyword` 关键词规则
- `regex` 正则规则
- `block` 拦截动作
- 输入阶段策略
- 输出阶段策略
- 客户端作用域
- 模型作用域
- `*` 通配作用域
- 配置热更新
- 配置作用域防呆校验

示例：

```yaml
policies:
  input:
    - name: drug-content-input-block
      enabled: true
      action: block
      match_mode: any
      message: 请求内容命中安全策略
      applies_to_clients:
        - demo-client
      applies_to_models:
        - "*"
      rules:
        - name: drug-trade-keyword
          type: keyword
          pattern: 贩毒
        - name: drug-production-keyword
          type: keyword
          pattern: 制毒
```

### 审计能力

审计记录包括：

- `request_id`
- `client_id`
- `provider`
- `model`
- `route`
- 请求路径
- 来源 IP
- 是否流式
- 决策结果
- HTTP 状态码
- 上游状态码
- 延迟信息
- token 信息
- 命中的策略
- 应用的脱敏规则
- 错误类型

审计后端：

- `memory`：适合本地开发和快速验证
- `postgres`：适合生产持久化

管理接口：

- `GET /v1/audit/events`
- `GET /v1/audit/events/export`
- `GET /v1/admin/config/version`
- `POST /v1/admin/config/rollback`

上述管理接口仅允许 `is_admin: true` 的客户端访问。

### 可观测展示

仓库提供：

- Prometheus 指标定义
- Grafana Dashboard 模板
- Kubernetes `ServiceMonitor`
- Kubernetes `PrometheusRule`

Grafana 模板文件：

- `docs/grafana-dashboard.json`

Prometheus 告警规则：

- `deployments/k8s/prometheusrule.yaml`

## 适用场景

LLM-GateShield 适合以下场景：

- 公司内部统一大模型 API 出口
- 多业务团队共享同一批上游模型 API
- 本地部署大模型的 API 监控与治理
- 大模型调用性能压测和容量规划
- Prompt 输入安全治理
- 模型输出安全治理
- 敏感信息脱敏
- 大模型调用审计和合规追踪
- 对接多个 OpenAI 兼容供应商
- 在业务系统前增加一层可观测、安全、可演进的代理网关

不适合的场景：

- 需要完整 API 管理平台、计费平台或多租户控制台
- 需要分布式限流、全局配额或复杂计费
- 需要非 OpenAI 兼容协议的完整适配
- 需要高阶语义审核模型或多模态审核能力

## 技术栈

- 语言：Go 1.22+
- 协议：HTTP / OpenAI Compatible API
- 指标：Prometheus
- 可视化：Grafana
- 审计存储：Memory / PostgreSQL
- 部署：Docker / Kubernetes

## 目录结构

```text
cmd/gateshield              程序入口
internal/config             配置加载、校验、热更新
internal/gateway            网关主链路、上游转发、审计 API
internal/metrics            Prometheus 指标定义
internal/policy             策略引擎
internal/security           鉴权、限流、脱敏
internal/audit              审计模型和存储后端
internal/server             HTTP 路由与服务
configs                     示例配置
deployments/docker          Docker 构建文件
deployments/k8s             Kubernetes 清单
deployments/postgres        PostgreSQL 初始化脚本
docs                        架构、API、指标、审计、策略和部署文档
```

## 部署环境要求

最低要求：

- Linux 服务器
- Docker 24+
- 可访问上游 OpenAI 兼容模型服务

构建要求：

- Go 1.22+
- 或使用 `golang:1.22-alpine` Docker 镜像构建

可选组件：

- Prometheus
- Grafana
- PostgreSQL
- Kubernetes
- Prometheus Operator

## 快速开始：Docker

### 1. 准备配置

```bash
mkdir -p /etc/llm-gateshield
cp configs/config.example.yaml /etc/llm-gateshield/config.yaml
```

编辑配置：

```bash
vi /etc/llm-gateshield/config.yaml
```

至少修改：

- `security.clients[].api_key`
- `providers.routes[].base_url`
- `providers.routes[].chat_completions_path`
- `providers.routes[].api_key`
- `providers.routes[].model_map`
- `security.clients[].allowed_models`
- `policies`
- `redaction`

OpenAI 官方示例：

```yaml
providers:
  default_route: primary-openai
  routes:
    - name: primary-openai
      provider: openai-compatible
      base_url: https://api.openai.com
      chat_completions_path: /v1/chat/completions
      api_key: replace-with-upstream-key
      model_map:
        gpt-4o-mini: gpt-4o-mini
```

智谱 BigModel 示例：

```yaml
providers:
  default_route: bigmodel
  routes:
    - name: bigmodel
      provider: openai-compatible
      base_url: https://open.bigmodel.cn/api/paas/v4
      chat_completions_path: /chat/completions
      api_key: replace-with-bigmodel-key
      model_map:
        glm-4.5-air: glm-4.5-air
```

说明：

- `security.clients[].api_key` 是客户端访问 LLM-GateShield 的网关密钥，可以自定义
- `providers.routes[].api_key` 是访问真实上游模型服务的密钥
- 不要把真实上游 API Key 提交到 GitHub

### 2. 构建镜像

默认构建：

```bash
docker build -f deployments/docker/Dockerfile -t llm-gateshield:0.1.0 .
```

国内网络环境可以指定 Go 代理：

```bash
docker build \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f deployments/docker/Dockerfile \
  -t llm-gateshield:0.1.0 .
```

### 3. 启动服务

```bash
docker run -d \
  --name llm-gateshield \
  --restart unless-stopped \
  -p 8080:8080 \
  -v /etc/llm-gateshield/config.yaml:/app/config.yaml:ro \
  -e GATESHIELD_CONFIG=/app/config.yaml \
  llm-gateshield:0.1.0
```

### 4. 健康检查

```bash
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
```

### 5. 测试请求

```bash
curl -i http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer your-client-api-key" \
  -H "Content-Type: application/json" \
  -H "X-Request-ID: demo-001" \
  -d '{
    "model": "gpt-4o-mini",
    "stream": false,
    "messages": [
      {
        "role": "user",
        "content": "你好，请用一句话介绍你自己"
      }
    ]
  }'
```

## Prometheus 和 Grafana

Prometheus 抓取示例：

```yaml
scrape_configs:
  - job_name: llm-gateshield
    metrics_path: /metrics
    static_configs:
      - targets:
          - llm-gateshield:8080
```

Grafana 导入：

```text
Dashboards -> New -> Import -> Upload JSON file
```

选择：

```text
docs/grafana-dashboard.json
```

导入时选择已经配置好的 Prometheus 数据源。

## Kubernetes

仓库提供基础清单：

```bash
kubectl apply -f deployments/k8s/namespace.yaml

kubectl -n llm-gateshield create secret generic llm-gateshield-config \
  --from-file=config.yaml=/etc/llm-gateshield/config.yaml

kubectl apply -f deployments/k8s/deployment.yaml
kubectl apply -f deployments/k8s/service.yaml
kubectl apply -f deployments/k8s/servicemonitor.yaml
kubectl apply -f deployments/k8s/prometheusrule.yaml
```

如果集群没有 Prometheus Operator，可以跳过 `servicemonitor.yaml`，改为手工配置 Prometheus 抓取。

## 配置热更新

支持热更新：

- `version`
- `security`
- `providers`
- `policies`
- `redaction`

需要重启才生效：

- `server.listen_address`
- `server.read_timeout`
- `server.write_timeout`
- `server.idle_timeout`
- `audit.backend`
- `audit.postgres.*`

配置热更新成功和回滚操作都会写入系统级审计记录。

## 生产使用建议

- 使用强随机值作为客户端 API Key
- 使用 Secret、Vault 或 KMS 管理上游 API Key
- 不要把真实 API Key 提交到仓库
- 将服务部署在 HTTPS 入口后面
- 为 Kubernetes 配置资源 requests 和 limits
- 生产审计建议使用 PostgreSQL
- 为 PostgreSQL 配置备份和保留策略
- 为 Prometheus 配置告警规则
- 根据业务容量调整限流、超时、重试和熔断参数
- 管理接口只给管理员客户端使用

## 当前边界

首版重点是可落地的网关、防火墙和监控闭环，以下能力暂未实现或只是基础版本：

- 限流为单实例内存限流，不是分布式限流
- 流式输出采用分段检查和分段释放，不是完全透明透传
- 策略引擎当前主要支持关键词和正则
- `redact/review/allow` 策略动作当前主要用于命中记录和后续扩展
- 没有内置 Web 管理控制台
- 没有内置多租户计费
- 没有内置语义审核模型

## 文档

- [架构设计](docs/architecture.md)
- [API 说明](docs/api.md)
- [指标字典](docs/metrics.md)
- [审计模型](docs/audit-schema.md)
- [策略模型](docs/policy-model.md)
- [Linux 部署说明](docs/deployment-linux.md)
- [Grafana Dashboard](docs/grafana-dashboard.json)

## 版本状态

当前版本定位为第一个可部署验证版本，适合用于：

- 本地部署验证
- 内部测试环境
- 小规模业务试点
- 开源社区早期版本

进入生产前，建议完成真实 Linux 环境下的 `go test ./...`、容器构建、压测、上游故障演练和审计持久化验证。
