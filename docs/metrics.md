# 指标字典

## 设计原则

- Prometheus 只存低基数数值型指标
- `request_id`、原始 prompt、原始错误文本不能进入标签
- 指标必须能服务于容量规划、故障定位、SLO 和安全治理
- `model` 标签使用客户端请求的对外模型名，不使用路由映射后的上游模型名，避免同一业务模型在指标中分裂

## 核心指标

### 流量类

- `llm_requests_total`
  - 类型：Counter
  - 标签：`client_id`、`provider`、`model`、`route`、`stream`、`status`
  - 含义：成功进入网关处理链的请求总数

- `llm_inflight_requests`
  - 类型：Gauge
  - 标签：`client_id`、`provider`、`model`、`route`
  - 含义：当前正在处理中的请求数

### 时延类

- `llm_request_latency_seconds`
  - 类型：Histogram
  - 标签：`client_id`、`provider`、`model`、`route`、`stream`、`status`
  - 含义：整次请求总耗时

- `llm_upstream_latency_seconds`
  - 类型：Histogram
  - 标签：`provider`、`model`、`route`、`stream`、`status`
  - 含义：上游调用耗时

- `llm_ttft_seconds`
  - 类型：Histogram
  - 标签：`provider`、`model`、`route`
  - 含义：首 token 或首响应字节时间

- `llm_itl_seconds`
  - 类型：Histogram
  - 标签：`provider`、`model`、`route`
  - 含义：平均 token 间隔

- `llm_tpot_seconds`
  - 类型：Histogram
  - 标签：`provider`、`model`、`route`
  - 含义：平均每个输出 token 耗时

- `llm_policy_eval_seconds`
  - 类型：Histogram
  - 标签：`stage`、`action`
  - 含义：输入或输出策略判断耗时

- `llm_redaction_seconds`
  - 类型：Histogram
  - 标签：`stage`
  - 含义：脱敏处理耗时

### Token 与吞吐类

- `llm_input_tokens_total`
  - 类型：Counter
  - 标签：`client_id`、`provider`、`model`、`route`

- `llm_output_tokens_total`
  - 类型：Counter
  - 标签：`client_id`、`provider`、`model`、`route`

- `llm_total_tokens_total`
  - 类型：Counter
  - 标签：`client_id`、`provider`、`model`、`route`

- `llm_output_tokens_per_second`
  - 类型：Histogram
  - 标签：`provider`、`model`、`route`

- `llm_total_tokens_per_second`
  - 类型：Histogram
  - 标签：`provider`、`model`、`route`

### 安全类

- `llm_auth_failures_total`
  - 类型：Counter
  - 标签：`reason`

- `llm_rate_limit_rejections_total`
  - 类型：Counter
  - 标签：`client_id`、`route`

- `llm_policy_hits_total`
  - 类型：Counter
  - 标签：`stage`、`policy_name`、`action`

- `llm_requests_blocked_total`
  - 类型：Counter
  - 标签：`stage`、`policy_name`

- `llm_redactions_total`
  - 类型：Counter
  - 标签：`stage`、`rule_name`

### 稳定性类

- `llm_upstream_errors_total`
  - 类型：Counter
  - 标签：`provider`、`model`、`error_type`、`status`

- `llm_upstream_retries_total`
  - 类型：Counter
  - 标签：`provider`、`model`、`route`、`reason`
  - 含义：上游重试次数

- `llm_circuit_open_rejections_total`
  - 类型：Counter
  - 标签：`provider`、`model`、`route`
  - 含义：因熔断器处于打开状态而被拒绝的请求数

## 标签约束

允许的低基数标签：

- `client_id`
- `provider`
- `model`
- `route`
- `stream`
- `status`
- `stage`
- `action`
- `policy_name`
- `reason`

明确禁止进入标签的字段：

- `request_id`
- `trace_id`
- `user_id`
- `prompt_hash`
- `raw_error`
- `ip`

## 首版推荐面板

- 按模型和客户端查看请求量
- P50/P95/P99 总耗时
- 不同模型的 TTFT
- 输出 tok/s
- 速率限制拒绝数
- 策略命中与拦截数
- 上游错误率
