# 策略模型

## 设计目标

策略用于在不修改核心代码的前提下，新增过滤主题、调整作用范围和改变处理动作。

## 对象拆分

### Rule

Rule 定义“怎么匹配内容”。

字段：

- `name`：规则名称
- `type`：`keyword` 或 `regex`
- `pattern`：关键词或正则表达式
- `case_sensitive`：是否大小写敏感

### Policy

Policy 定义“命中规则后做什么，以及对谁生效”。

字段：

- `name`：策略名称
- `enabled`：是否启用
- `action`：当前生产建议使用 `block`；`redact/review/allow` 当前主要用于命中记录和后续扩展
- `match_mode`：`any` 或 `all`
- `message`：命中后返回或记录的说明
- `applies_to_clients`：作用客户端列表
- `applies_to_models`：作用模型列表
- `rules`：规则列表

作用域规则：

- 省略 `applies_to_clients` 表示对所有客户端生效
- 省略 `applies_to_models` 表示对所有模型生效
- 也可以显式写 `*` 表示全部生效
- 如果写了具体客户端或模型，配置校验会要求它必须存在，避免策略静默失效

客户端模型权限：

- `security.clients[].allowed_models` 支持具体模型名
- `security.clients[].allowed_models` 也支持 `*`，表示允许访问所有已配置路由模型
- 普通业务客户端建议精确列出允许访问的模型
- 只用于审计和管理接口的管理员客户端可以使用 `*`，避免新增模型时因管理客户端模型列表未同步而启动失败

### Redaction Rule

Redaction Rule 独立于 Policy，用于定义文本替换。

字段：

- `name`：脱敏规则名称
- `pattern`：正则表达式
- `replace_with`：替换后的文本

## 当前执行语义

1. 根据输入或输出阶段选择策略集合
2. 根据 `applies_to_clients` 和 `applies_to_models` 做作用域过滤
3. 按顺序执行策略
4. `block` 立即拦截
5. `redact/review/allow` 当前主要用于命中记录和后续扩展
6. 实际文本替换由 `redaction.input` 和 `redaction.output` 完成

## 示例：对所有模型拦截指定关键词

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
      rules:
        - name: drug-trade-keyword
          type: keyword
          pattern: 贩毒
        - name: drug-production-keyword
          type: keyword
          pattern: 制毒
```

说明：上面的策略没有写 `applies_to_models`，因此会对 `demo-client` 可访问的所有模型生效，包括 `glm-4.5-air`。

## 示例：只对指定模型生效

```yaml
policies:
  input:
    - name: only-one-model-block
      enabled: true
      action: block
      match_mode: any
      message: 请求内容命中安全策略
      applies_to_models:
        - glm-4.5-air
      rules:
        - name: test-keyword
          type: keyword
          pattern: 测试拦截词
```

## 示例：显式对全部客户端和全部模型生效

```yaml
policies:
  input:
    - name: global-input-block
      enabled: true
      action: block
      match_mode: any
      message: 请求内容命中全局安全策略
      applies_to_clients:
        - "*"
      applies_to_models:
        - "*"
      rules:
        - name: global-keyword
          type: keyword
          pattern: 高危测试词
```

## 迭代方向

- 词典规则
- 分类器规则
- 外部审核接口
- 策略版本化与灰度发布
