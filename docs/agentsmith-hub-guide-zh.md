# 🛡️ AgentSmith-HUB 完整指南

AgentSmith-HUB 规则引擎是一个强大的实时数据处理引擎，它能够：
 - 🔍 **实时检测**：从数据流中识别威胁和异常
 - 🔄 **数据转换**：对数据进行加工和丰富化
 - 📊 **统计分析**：进行阈值检测和频率分析
 - 📖 **插件支持**：支持自定义插件
 - 🚨 **自动响应**：触发告警和自动化操作

### 核心理念：灵活的执行顺序

规则引擎采用**灵活的执行顺序**，操作按照在XML中的出现顺序执行，让你可以根据具体需求自由组合各种操作。

## 📋 第一部分：核心组件语法

### 1.1 INPUT 语法说明

INPUT 定义了数据输入源，支持多种数据源类型。

#### 支持的数据源类型

##### Kafka 
```yaml
type: kafka
kafka:
  brokers:
    - "localhost:9092"
    - "localhost:9093"
  topic: "security_events"
  group: "agentsmith_consumer"
  offset_reset: "earliest"
  compression: "snappy"  # 可选：none, snappy, gzip
  balancer: "RangeAndCooperativeSticky" # 可选：消费者平衡策略（详见下方平衡器选项说明）
  # SASL 认证（可选）
  sasl:
    enable: true
    mechanism: "plain"
    username: "your_username"
    password: "your_password"
  # TLS 配置（可选）
  tls:
    enable: true
    ca_file: "/path/to/ca.pem"
    cert_file: "/path/to/cert.pem"
    key_file: "/path/to/key.pem"
```

消费者组优先从已提交的位点续读。没有已提交的位点时，`offset_reset` 默认为 `earliest`，从最早可用的消息开始。选择 `latest` 只接收新消息。为兼容旧配置，`none` 与 `earliest` 行为相同。

如果删除并重建同名 Topic，支持 Topic ID 的集群可能返回 `UNKNOWN_TOPIC_ID`。确认新 Topic 和消费组位点后，重启受影响的项目以重新连接。检查输出日志，确认是否有发送失败的消息需要补发。

###### Kafka 消费者平衡器选项

`balancer` 字段配置消费者组内分区如何分配给消费者。这是一个高级配置，影响性能和重平衡期间的分区移动：

- **`RangeAndCooperativeSticky`**（推荐）：结合Range和CooperativeSticky平衡器。提供均衡的分区分布，重平衡时干扰最小。适合大多数使用场景。

- **`RangeAndRoundRobin`**：结合Range和RoundRobin平衡器。分布均匀但重平衡时可能导致更多分区移动。

- **`StickyAndCooperativeSticky`**：结合Sticky和CooperativeSticky平衡器。最小化分区重分配，同时支持协作重平衡。

- **`RoundRobinAndCooperativeSticky`**：结合RoundRobin和CooperativeSticky平衡器。均匀分布，支持协作重平衡。

- **`CooperativeSticky`**：仅使用协作粘性平衡器。重平衡时分区移动最少，但要求所有消费者都支持协作重平衡。

- **`Sticky`**：使用传统粘性平衡器。最小化分区重分配，但使用停止世界的重平衡方式。

- **`Range`**：使用范围平衡器。分配连续的分区范围，但可能导致分布不均。

- **`RoundRobin`**：使用轮询平衡器。均匀分配分区，但可能导致不必要的分区移动。

**何时配置**：仅在遇到分区重平衡性能问题或对分区分配策略有特定需求时才修改此设置。未配置时使用Kafka的默认平衡器选择。

##### 阿里云SLS 
```yaml
type: aliyun_sls
aliyun_sls:
  endpoint: "cn-hangzhou.log.aliyuncs.com"
  access_key_id: "YOUR_ACCESS_KEY_ID"
  access_key_secret: "YOUR_ACCESS_KEY_SECRET"
  project: "your_project_name"
  logstore: "your_logstore_name"
  consumer_group_name: "your_consumer_group"
  consumer_name: "your_consumer_name"
  cursor_position: "end"  # begin, end, 或具体时间戳
  cursor_start_time: 1640995200000  # Unix时间戳（毫秒）
  query: "* | where attack_type_name != 'null'"  # 可选的查询过滤条件
```

##### Kafka Azure 
```yaml
type: kafka_azure
kafka:
  brokers:
    - "your-namespace.servicebus.windows.net:9093"
  topic: "your_topic"
  group: "your_consumer_group"
  sasl:
    enable: true
    mechanism: "plain"
    username: "$ConnectionString"
    password: "your_connection_string"
  tls:
    enable: true
```

##### Kafka AWS 
```yaml
type: kafka_aws
kafka:
  brokers:
    - "your-cluster.amazonaws.com:9092"
  topic: "your_topic"
  group: "your_consumer_group"
  sasl:
    enable: true
    mechanism: "aws_msk_iam"
    aws_region: "us-east-1"
  tls:
    enable: true
```

#### Grok 模式支持

INPUT 组件支持 Grok 模式解析日志数据。如果配置了 `grok_pattern`，输入组件将解析由 `grok_field` 指定的字段；若未设置 `grok_field`，则默认解析 `message` 字段。如果未配置 `grok_pattern`，数据将按 JSON 格式处理。

##### Grok 模式配置
```yaml
type: kafka
kafka:
  brokers:
    - "localhost:9092"
  topic: "log-topic"
  group: "grok-test-group"
  offset_reset: "earliest"

# Grok 模式解析日志数据
grok_pattern: "%{COMBINEDAPACHELOG}"
grok_field: content  # 可选：指定解析的字段；不设置则默认为 "message"
```

##### 常用 Grok 模式

**预定义模式：**
- `%{COMBINEDAPACHELOG}` - Apache 组合日志格式
- `%{IP:client} %{WORD:method} %{URIPATHPARAM:request} %{NUMBER:bytes} %{NUMBER:duration}` - 简单 HTTP 日志格式
- `%{TIMESTAMP_ISO8601:timestamp} %{LOGLEVEL:level} %{GREEDYDATA:message}` - 带 ISO8601 时间戳的标准日志格式

**自定义正则表达式：**
```yaml
# 自定义时间戳格式
grok_pattern: "(?<timestamp>\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}Z) (?<client_ip>\\d+\\.\\d+\\.\\d+\\.\\d+) (?<method>GET|POST|PUT|DELETE) (?<path>/[a-zA-Z0-9/_-]*)"

# 自定义日志格式
grok_pattern: "(?<timestamp>\\d{4}-\\d{2}-\\d{2} \\d{2}:\\d{2}:\\d{2}) (?<level>\\w+) (?<message>.*)"
```

**数据流程：**
```
输入数据 (map[string]interface{})
↓
检查是否配置了 grok_pattern
↓
如果配置了：解析目标字段（若设置 grok_field 则解析其值，否则解析 message）并将结果合并到原始数据中
如果未配置：保持原始数据不变
↓
传递给下游（JSON 格式）
```

### 1.2 OUTPUT 语法说明

OUTPUT 定义了数据处理结果的输出目标。

#### 支持的输出类型

##### Print 输出（控制台打印）
```yaml
type: print
```

##### Kafka 
```yaml
type: kafka
kafka:
  brokers:
    - "localhost:9092"
    - "localhost:9093"
  topic: "processed_events"
  key: "user_id"  # 可选：指定消息key字段
  compression: "snappy"  # 可选：none, snappy, gzip
  idempotent: true  # 可选：启用幂等生产者（详见下方幂等配置说明）
  # SASL 认证（可选）
  sasl:
    enable: true
    mechanism: "plain"
    username: "your_username"
    password: "your_password"
  # TLS 配置（可选）
  tls:
    enable: true
    ca_file: "/path/to/ca.pem"
    cert_file: "/path/to/cert.pem"
    key_file: "/path/to/key.pem"
```

###### Kafka 生产者幂等配置

`idempotent` 字段控制Kafka生产者是否使用幂等写入来防止消息重复：

- **`true`**（默认，推荐）：启用幂等生产者。保证精确一次传递语义，即使在网络故障或重试期间也能防止重复消息。这是大多数使用场景的最安全选项。

- **`false`**：禁用幂等生产者。仅在以下情况下使用此设置：
  - 您的Kafka集群缺少所需的ACL权限（IdempotentWrite权限），且无法更新权限
  - 您使用的是不支持幂等生产者的旧版Kafka
  - 您有与幂等行为冲突的特定需求

**何时配置**：仅在遇到与IdempotentWrite相关的ACL权限错误或有特定兼容性要求时才设置为 `false`。默认的 `true` 值提供更好的数据一致性保证。

##### Elasticsearch 
```yaml
type: elasticsearch
elasticsearch:
  hosts:
    - "http://localhost:9200"
    - "https://localhost:9201"
  index: "security-events-{YYYY.MM.DD}"  # 支持时间模式
  # Elasticsearch 服务器版本：v7、v8、v9（可选，默认：自动探测 → 失败时回退 v8）
  # version: "v9"
  batch_size: 1000  # 批量写入大小
  flush_dur: "5s"   # 刷新间隔
  # 认证配置（可选）
  auth:
    type: basic  # basic, api_key, bearer
    username: "elastic"
    password: "password"
    # 或者使用API Key
    # api_key: "your-api-key"
    # 或者使用Bearer Token
    # token: "your-bearer-token"
```

**Elasticsearch 版本选择（v7/v8/v9）：**
- 当未配置 `version` 时，AgentSmith HUB 会尝试从 ES 根接口自动探测集群主版本，并选择对应客户端（v7/v8/v9）。
- 如果探测失败（如经过代理），会回退为使用 v8 客户端。
- 当你需要严格控制版本（混合环境、兼容性限制等）时，可以显式配置 `version: "v7" | "v8" | "v9"`。

**支持的索引名称时间模式：**
- `{YYYY}` - 完整年份 (例如: 2024)
- `{YY}` - 短年份 (例如: 24)
- `{MM}` - 月份 (例如: 01-12)
- `{DD}` - 日期 (例如: 01-31)
- `{HH}` - 小时 (例如: 00-23)
- `{mm}` - 分钟 (例如: 00-59)
- `{ss}` - 秒 (例如: 00-59)
- `{YYYY.MM.DD}` - 点分隔日期 (例如: 2024.01.15)
- `{YYYY-MM-DD}` - 横线分隔日期 (例如: 2024-01-15)
- `{YYYY/MM/DD}` - 斜线分隔日期 (例如: 2024/01/15)
- `{YYYY_MM_DD}` - 下划线分隔日期 (例如: 2024_01_15)
- `{YYYY.MM}` - 年月点分隔 (例如: 2024.01)
- `{YYYY-MM}` - 年月横线分隔 (例如: 2024-01)
- `{YYYY/MM}` - 年月斜线分隔 (例如: 2024/01)
- `{YYYY_MM}` - 年月下划线分隔 (例如: 2024_01)

**示例：**
```yaml
index: "logs-{YYYY.MM.DD}"        # logs-2024.01.15
index: "events-{YYYY-MM-DD}"      # events-2024-01-15
index: "alerts-{YYYY_MM_DD}"      # alerts-2024_01_15
index: "metrics-{YYYY.MM}"        # metrics-2024.01
index: "hourly-{YYYY.MM.DD}-{HH}" # hourly-2024.01.15-14
```

##### ClickHouse
```yaml
type: clickhouse
clickhouse:
  hosts:
    - "http://localhost:8123"
  database: "default"
  table: "security_events"
  batch_size: 1000  # 批量写入大小（默认：1000）
  flush_dur: "3s"   # 刷新间隔（默认：3s）
  # 认证配置（可选）
  auth:
    username: "default"
    password: "password"
  # TLS 配置（可选）
  tls:
    enable: true
    insecure_skip_verify: false
    ca_file: "/path/to/ca.pem"
    cert_file: "/path/to/client-cert.pem"
    key_file: "/path/to/client-key.pem"
```

**说明：**
- 使用 ClickHouse HTTP 接口进行数据写入（默认端口：8123，HTTPS：8443）
- 数据以 `JSONEachRow` 格式写入，ClickHouse 自动处理类型转换
- 支持多个 hosts 进行负载均衡（轮询方式）
- 目标表需要在 ClickHouse 中预先创建
- 使用 HTTPS 时，hosts 中使用 `https://` 前缀并启用 TLS 配置

### 1.3 PROJECT 语法说明

PROJECT 定义了项目的整体配置，使用简单的箭头语法来描述数据流。

#### 基本语法
```yaml
content: |
  INPUT.输入组件名 -> RULESET.规则集名
  RULESET.规则集名 -> OUTPUT.输出组件名
```

#### 项目配置示例

```yaml
content: |
  INPUT.kafka -> RULESET.security_rules
  RULESET.security_rules -> OUTPUT.elasticsearch
```

#### 复杂数据流示例

```yaml
content: |
  # 主数据流
  INPUT.kafka -> RULESET.exclude
  RULESET.exclude -> RULESET.threat_detection
  RULESET.threat_detection -> RULESET.compliance_check
  RULESET.compliance_check -> OUTPUT.elasticsearch
  
  # 告警流
  RULESET.threat_detection -> OUTPUT.alert_kafka
  
  # 日志流
  RULESET.compliance_check -> OUTPUT.print
```

#### 数据流规则说明

**基本规则**：
 - 1.使用 `->` 箭头表示数据流向
 - 2.组件引用格式：`类型.组件名`
 - 3.支持的类型：`INPUT`、`RULESET`、`AGENT`、`OUTPUT`
 - 4.每行一个数据流定义
 - 5.支持注释（以 `#` 开头）

**数据流特点**：
 - 1.数据按箭头方向流动
 - 2.一个组件可以有多个下游组件
 - 3.支持分支和合并
 - 4.白名单规则集通常放在最前面

**实际项目示例**：

```yaml
content: |
  # 网络安全监控项目
  # 数据从Kafka流入，经过多层规则处理，最终输出到不同目标
  
  INPUT.security_kafka -> RULESET.exclude
  RULESET.exclude -> RULESET.threat_detection
  RULESET.threat_detection -> RULESET.behavior_analysis
  RULESET.behavior_analysis -> OUTPUT.security_es
  
  # 高威胁事件单独告警
  RULESET.threat_detection -> OUTPUT.alert_kafka
  
  # 调试信息打印
  RULESET.behavior_analysis -> OUTPUT.debug_print
```

### 1.4 AGENT 语法说明

AGENT 是数据管道中基于 LLM 的处理组件。**每条消息独立处理**：Agent 将事件发给 LLM（可选使用 tools/skills），解析 LLM 输出后，按 agent id 合并到事件的统一 `llm` 映射下，再转发到下游。仅当 HUB 配置了 LLM API 时，Agent 相关能力（侧栏、仪表盘、测试）才会展示。

#### 配置说明

```yaml
model: gpt-6-luna                  # LLM 模型名称（OpenAI 兼容）
max_tokens: 256                    # 单次 LLM 输出最大 token 数（若只输出少量字段可设小）
token_limit_param: auto            # max_tokens | max_completion_tokens | auto

system_prompt: |                   # 发送给 LLM 的系统提示词
  你是安全分析员。仅输出分析字段的 JSON（如 llm_confidence、llm_analysis），这些字段会自动合并回原始事件。

skills: []                         # 挂载的 Skill 组件 ID 列表
tools: []                          # 插件工具："all" 或名称列表；用 [] 可避免下发大量工具定义

max_rounds: 1                      # 模型总轮数，单轮适合无工具任务
timeout: 30s                       # 单条消息处理超时（如 30s、1m）
concurrency: 1                     # 每个 Agent 节点同时处理的事件数上限

# 可选：支持“思考/推理”参数的模型可启用
reasoning_mode: auto               # disabled | enabled | auto（默认: disabled）
reasoning_budget_tokens: 2048      # 可选：推理预算 token

# 可选：长期记忆，推荐使用 YAML 数组
memory_notes:
  - 输出 JSON 字段保持稳定、简短，避免冗余长文本。
  - 对 CI 内网扫描流量默认降权，除非出现横向移动特征。
```

#### 字段参考

| 字段 | 必填 | 说明 |
|------|------|------|
| `model` | 否 | LLM 模型标识。默认使用 HUB 的 `llm_model`，未配置时使用 `gpt-6-luna`。 |
| `temperature` | 否 | 采样温度。省略时使用模型服务商的默认值。 |
| `max_tokens` | 否 | LLM **输出**最大 token 数。默认 `4096`。 |
| `token_limit_param` | 否 | Chat Completions 请求中的 token 上限字段。省略时，GPT-6 使用 `max_completion_tokens`，其他模型使用 `max_tokens`。设为 `auto` 后也会按名称识别 GPT-5、GPT-4.1 和 OpenAI o 系列。 |
| `system_prompt` | **是** | 发给 LLM 的系统指令。建议让 LLM 只输出少量 JSON 字段，由框架合并到事件中。 |
| `skills` | 否 | Skill ID 列表，为 Agent 提供工具和知识。 |
| `tools` | 否 | `"all"` 暴露所有插件为工具；`[]` 或名称列表可限制。不需要工具时用 `[]` 可降低延迟。 |
| `max_rounds` | 否 | 每条事件的模型轮数上限，含最终输出和纠错，默认 `5`。 |
| `writable_rulesets` | 否 | 限制 `addRule` 可写的 Ruleset ID，精确匹配。省略时沿用原工具权限，`[]` 禁用写入。 |
| `allow_auto_apply` | 否 | 默认 `true`。设为 `false` 时，省略 `autoApply` 仅暂存，显式请求直接发布会被拒绝。 |
| `force_final` | 否 | 默认 `true`，启用工具时预留最后一轮只输出 JSON。设为 `false` 可恢复最后一轮仍提供工具的行为。 |
| `tool_timeout` | 否 | 单次工具调用时限（含排队），如 `5s`。省略时沿用事件剩余时间。 |
| `tool_concurrency` | 否 | 同一事件同一轮的只读工具并发上限，范围 1–32，默认 `1`。 |
| `read_only_tools` | 否 | 可并行、可复用的只读插件 ID，默认空。仍需在 `tools` 中授权。 |
| `max_tool_result_bytes` | 否 | 每条工具回复的 UTF-8 字节上限，超出时截断并标记，默认 `0` 不限。 |
| `max_context_bytes` | 否 | 序列化后 `messages` 的字节上限，不计工具定义。默认 `0` 不限。 |
| `max_total_tokens` | 否 | 按模型服务返回的用量累计单条事件的 token，默认 `0` 不限。 |
| `max_retries` | 否 | 单轮模型请求失败后的额外尝试次数，范围 0–3，默认 `1`。 |
| `output_schema` | 否 | 用 JSON Schema 在本地校验模型返回的单个 JSON 对象。默认关闭，禁止从外部加载引用。 |
| `concurrency` | 否 | 每个 HUB 实例上，单个 Agent 节点同时处理的事件数上限。须为正整数，默认 `1`。设为更高值时，事件可能不按输入顺序到达下游。 |
| `timeout` | 否 | 单条事件总时限，含模型、重试和工具调用，默认 `60s`。 |
| `reasoning_mode` | 否 | 推理开关：`disabled`（默认）、`enabled`、`auto`（是否发送 provider/model 特定推理参数）。 |
| `reasoning_budget_tokens` | 否 | 推理预算 token（仅对兼容的 provider/model 生效）。 |
| `memory_notes` | 否 | 长期指导信息，会并入有效 system prompt。也可以通过 Memory 工作流（自动 Memory Agent）自动追加/更新。推荐 YAML 字符串数组；兼容旧版多行字符串。 |

发布并发数变更时，HUB 等待旧节点处理完成再切换。如果热更新在 30 秒内未完成，运行中的节点继续使用原配置。已保存的并发数会在 Project 下次启动时加载。

#### 工作原理

1. **每条事件单独处理**（无批次聚合）。
2. Agent 将事件以 JSON 形式与 `system_prompt` 及（若配置）skills/plugins 的工具定义一并发送给 LLM。
3. LLM 可直接返回 JSON，或在 **ReAct 循环**中调用工具，最多 `max_rounds` 轮。
4. LLM 输出的 JSON 会合并到事件的 **`msg["llm"][agentId]`** 下，因此同一流中多个 Agent 不会互相覆盖。框架还会在该映射中写入 `agent`（agent id）和 `processing_time_ms`（毫秒）。
5. 调用失败、超时或超出预算时，错误写入 `msg["llm"][agentId]["error"]`，事件仍会转发。

#### 带工具的事件研判

```yaml
system_prompt: |
  Review the event. Return a JSON object with verdict and evidence.
  Use unknown if the available evidence is insufficient.
tools: [getConfig, base64Decode]
read_only_tools: [getConfig, base64Decode]
tool_concurrency: 2
tool_timeout: 5s
max_rounds: 5
timeout: 60s
max_tool_result_bytes: 8192
max_context_bytes: 65536
max_total_tokens: 16384
output_schema:
  type: object
  required: [verdict, evidence]
  properties:
    verdict: {type: string, enum: [allow, review, unknown]}
    evidence: {type: string}
  additionalProperties: false
```

- **轮次**。默认最后一轮只做研判。`max_rounds: 1` 时没有工具轮，查询后再总结至少需要两轮。若一轮只有重复请求或连续出现相同错误，下一轮提前总结。JSON 解析或校验失败时，剩余轮次内最多纠正一次，纠错阶段禁用工具。未配置 Schema 时仍兼容带说明文字、代码围栏的 JSON 和对象数组的首项。
- **工具**。仅执行当前 Agent 发布给模型的工具。知识型 Skill 与声明为只读的插件可并行，按请求顺序回填结果。同一事件内相同工具和参数的成功查询可复用。其他插件串行执行、清空查询缓存，重复的同参操作会跳过。禁止把 `addRule`、`suppress`、`suppressOnce` 标为只读。自定义插件需自行确认无副作用。
- **超时与重试**。单个工具超时后跳过尚未开始的批次，下一轮用已有证据总结。内置 HTTP 工具会取消请求，旧插件可继续运行并占用执行名额直至返回，写入结果需核实。仅模型请求遇到临时网络错误或 HTTP 429、500、502、503、504 时退避重试，遵守 `Retry-After`，不重放工具。单独测试 Agent 时沿用 5 分钟总时限。
- **预算**。上下文超限时按整轮删除最早的工具调用和回复，保留系统提示、原事件和最近一次交互。仍超限则返回错误。启用 token 预算后，每次成功响应须提供用量，剩余额度会限制下轮输出。输入用量在请求后才可知，因此最后一次请求可能超额。工具内部调用不计入预算。
- **排查**。Agent Logs 和单独测试的 Trace 展示模型上报的输入、输出、缓存和总 token，以及重试、复用、截断和最终轮原因。缓存命中已计入输入。生产日志省略重复的模型输入，单独测试可看消息详情。

#### LLM 结果结构

每个 Agent 的 LLM 相关数据都放在按 agent 维度的单一映射中：

- **顶层**：`msg["llm"]` 为映射，键为 **agent id**，值为该 Agent 的结果映射。
- **单 Agent 映射**（如 `msg["llm"]["alert_reviewer"]`）包含：
  - LLM 返回的字段（如 `llm_confidence`、`llm_analysis`）。
  - `agent`：产生该结果的 agent id。
  - `processing_time_ms`：处理耗时（毫秒）。
  - 可选控制字段（由 LLM 输出决定）：
    - `_no_forward`：布尔值。为 `true` 时，这条消息不会再被转发到下游组件（仅本 Agent 内部消费）。
    - `_no_oridata`：布尔值。为 `true` 时，下游只能看到合并后的 `llm` 区块，原始事件字段会被去除。

单 Agent 示例：

```json
"llm": {
  "alert_reviewer": {
    "llm_confidence": 0.15,
    "llm_analysis": "典型误报：CI 脚本，无外联。",
    "agent": "alert_reviewer",
    "processing_time_ms": 3245.6
  }
}
```

管道中存在多个 Agent 时，每个 Agent 在 `msg["llm"]` 下各占一个键，互不冲突。

#### 在 Project 中使用

在 Project 中像其他组件一样引用 Agent：

```yaml
content: |
  INPUT.kafka_alerts -> AGENT.alert_reviewer
  AGENT.alert_reviewer -> OUTPUT.enriched_alerts
```

与 Ruleset 链式组合：

```yaml
content: |
  INPUT.kafka -> RULESET.prefilter
  RULESET.prefilter -> AGENT.analyzer
  AGENT.analyzer -> RULESET.post_process
  RULESET.post_process -> OUTPUT.elasticsearch
```

#### 仪表盘与统计

- **仪表盘**（在配置 LLM 后）：Agent 总览展示总数/运行/停止、**今日调用次数**、**今日平均延迟**，含汇总与按 Agent 维度。
- **当日统计**：仅按 Agent 维度存储当日调用次数与延迟，不跨日持久化。

#### 测试

Agent 支持与 Ruleset 相同的测试流程：打开 Agent 组件，点击测试按钮或使用 **Cmd+D**，填写输入 JSON 后执行。测试会启动临时 Agent 并返回完整事件（原始数据 + `llm` 块），便于核对合并结果。

#### Memory Notes（长期记忆）说明

`memory_notes` 用于沉淀稳定、可复用的长期指导，不是 `system_prompt` 的替代，而是“这个 Agent 学到的经验”。

- 备注：`memory_notes` 也可以通过 HUB 的 Memory 工作流（如自动 Memory Agent）基于审阅/运行日志生成并自动追加（或在替换模式下覆盖）。
- 适合写可长期复用的规则：误报/真报判定线索、输出格式约束、置信度口径等。
- 不建议写一次性事件细节（这类信息应放在评论或工单）。
- 推荐使用 YAML 数组：

```yaml
memory_notes:
  - 对常见 CI 扫描流量默认判定为低风险，除非出现异常外联或横向移动证据。
  - 当 llm_confidence >= 0.7 时，必须给出一句可审计证据说明。
```

为兼容历史配置，旧版多行字符串仍可读取；新配置建议统一用数组格式，便于维护和合并。

#### Memory 工作流（UI / API / 集群）

- **UI 路径**：`Agent Tools Logs` 支持用户评论、从日志生成记忆、提交记忆。
- **API 路径**：可通过 memory 相关接口更新/生成并自动提交组件变更。
- **集群注意**：memory 写入与生成必须在 **leader** 节点执行，follower 会拒绝这类写操作。

![Memory](png/Memory.png)

#### 示例：告警审核 Agent

```yaml
model: gpt-6-luna
max_tokens: 256

system_prompt: |
  你是资深 SOC 分析员。对给定安全告警仅输出一个 JSON，包含 2 个字段：
  {"llm_confidence": <0-1 浮点数>, "llm_analysis": "<简短原因>"}
  评分：0-0.2 误报，0.2-0.5 可能误报，0.5-0.7 不确定，0.7-1 可能/确定真实告警。
  仅输出该 2 字段 JSON，不要其他内容。

skills: []
tools: []
max_rounds: 1
timeout: 30s
```

### 1.5 SKILL 语法说明

SKILL 是一个可复用的能力模块，Agent 可以引用 Skill 来获得工具和知识。Skill 采用**渐进披露**模式 —— LLM 预先看到工具描述，但只在需要时才获取完整内容。

Skill 通过 YAML 的 `content` 提供参考内容。操作能力由 Agent 的 `tools` 中授权的插件提供。

#### 知识型 Skill（content）

```yaml
description: |
  对该 Skill 提供内容的简短描述。
  LLM 在工具描述中会看到这段文字。

content: |
  当 LLM 调用 get_reference 时返回的完整参考内容。
  可以任意长 —— 不会包含在初始提示词中。
  仅在 LLM 明确请求时才加载。
```

| 字段 | 必填 | 说明 |
|------|------|------|
| `description` | 否 | 简短描述，作为工具描述展示给 LLM。 |
| `content` | **是** | 完整知识内容，通过 `get_reference` 按需返回。 |

**工作原理：** 该 Skill 注册一个 `get_reference` 工具，以 `description` 字段作为工具描述。当 Agent 的 LLM 判断需要这些知识时，主动调用该工具获取完整 `content`。这保持了初始上下文精简，同时使深度知识按需可用。

#### 示例：Ruleset 编写知识型 Skill

```yaml
description: |
  AgentSmith-HUB Ruleset authoring expert. Provides complete knowledge
  of HUB rules engine syntax, semantics, and best practices.

content: |
  You are an AgentSmith-HUB Ruleset Expert...
  ## 1. Ruleset Structure
  ...
  （完整参考内容）
```

#### 示例：挂载 Skills 的 Agent

```yaml
model: gpt-4o
temperature: 0.2
max_tokens: 4096

system_prompt: |
  You are a security rules engineer for AgentSmith-HUB.
  When asked to create or modify detection rules, use your skills
  to reference the rules engine syntax and interact with rulesets.

skills:
  - hub_ruleset_expert     # knowledge skill: 规则引擎参考知识

tools: [getConfig, addRule]
read_only_tools: [getConfig]
writable_rulesets: [review_rules]
allow_auto_apply: false
max_rounds: 10
timeout: 60s
```

此配置只允许向已存在的 `review_rules` 新增规则，并要求人工发布。`getConfig` 返回本节点已加载的原始配置，可能含敏感字段。只授权确有需要的插件。

**写入行为**

- `addRule(rulesetId, ruleContent, autoApply)` 校验单条 XML 及合并后的 Ruleset。旧配置未设限制时，`autoApply` 默认 `true`，可显式传布尔值 `false` 暂存。已有草稿或磁盘修改未加载时拒绝写入。
- Agent、Project、Ruleset 和内置插件测试只校验 `addRule`，返回 `preview`，不写入文件。`pending` 需要人工发布。`already_added` 返回已存在的规则 ID。
- `applied` 表示 Leader 已保存并发布集群指令。`runtime: queued` 表示已安排异步刷新，仍需在运行节点确认生效。若发布失败或超时，先核对正式配置、操作历史和集群状态，避免重复提交。
- Leader 本机直接执行。Follower 从 Redis 获取 Leader 的实际 API 地址和专用凭证，单次转发。升级时先升级 Leader，确保节点间 API 和 Redis 仅在可信网络可达。Agent YAML 和提示词无需填写 HUB Token。

#### Skills / Tools 实操建议

- 默认建议先用 `tools: []`，只按需开放必要插件，降低延迟和误调用概率。
- 仅在通用助手型 Agent（例如规则编写 Copilot）中使用 `tools: all`。

#### Skills / Tools 调用排查

- 工具不触发：在 `system_prompt` 明确“何时必须调用某工具”。
- 工具调用过多时，在 Trace 中查看相同参数、工具错误和最终轮原因，再收紧提示词和工具授权。
- 调错插件：把 `tools` 从 `all` 改为明确白名单。
- 集群下写操作失败：确认请求命中 leader，而不是 follower。

## 🔧 第二部分：基本操作指南

### 2.0 快速体验（Docker Compose）

安装 Docker Compose v2 后，在仓库目录中运行。Compose 会拉取预构建的 HUB、Redis 和单节点 Kafka 镜像。

```bash
docker compose up -d &&
  docker wait "$(docker compose ps -aq demo-start)"
```

`docker wait` 输出 `0` 即表示初始化完成。

打开 <http://127.0.0.1>，用 `demo-token` 登录，也可以通过 `HUB_TOKEN` 自定义 Token。首次启动会创建 `hub-demo-logs` 和 `hub-demo-out`，写入 6 条样例并启动 `demo` 项目。演示规则会分类 SSH 登录事件，并把 `message` 中的 IPv4 地址遮盖成 `[IP]`。

```bash
docker compose logs hub
./demo/produce.sh 50
```

UI、API 和 Kafka 默认只监听本机。通过 `HUB_HTTP_PORT`、`HUB_API_PORT`、`HUB_KAFKA_PORT` 修改宿主机端口。运行 `docker compose down` 后，配置、Redis 状态和 Kafka 数据仍会保留。需要清空并重置演示时使用 `docker compose down -v`。

默认 HUB 镜像为 `ghcr.io/ebwi11/agentsmith-hub:latest`。常驻使用可将 `HUB_IMAGE` 设为已发布的固定版本。开发者可以用 `docker compose -f compose.yaml -f compose.dev.yaml up -d --build` 从源码构建。

#### 从首页升级 HUB

在主节点的 **Overview** 点击版本号，确认后升级所有需要更新的在线节点。两种架构的安装包和 SHA-256 文件全部上传后，首页才提示新版本。已是最新版本时显示 **Latest**。首页每 2 分钟检查一次版本，后端缓存 2 分钟。安装包上传期间每分钟复查，升级过程中每 2 秒刷新进度。升级结束后首页自动完整刷新一次。

只能升级到最新发布的版本。升级前和升级中，**What's changed** 按从新到旧的顺序列出从在线节点最旧版本到目标版本的全部提交，包含跳过的中间版本。点击短哈希查看提交，点击版本范围查看完整差异。获取列表失败不会影响升级。

- 适用于 Linux amd64、arm64 的官方发布包。旧版需先手动部署一次带该功能的版本。每个节点需要独立且可写的安装目录、足够的临时空间、可访问 GitHub，并共享受信任的集群 Redis。容器请拉取新镜像并重建。
- 各节点按自身架构下载安装包，核对 SHA-256、包内版本和程序 `-version`。跳过已是目标版本的节点。安装包仅在下载校验和解压时占用磁盘，成功后自动清理临时目录。按顺序重启从节点，等待心跳和配置同步，再重启主节点。期间节点会短暂停止处理，离线节点上线后需另行升级。
- 停机时先停止输入，等待队列、Ruleset 和 Agent 任务排空，再刷新并关闭输出。默认最多等待 300 秒，提前完成就退出。每 15 秒在 `hub.log` 记录一次 `Shutdown in progress`，包含阶段、耗时及排空阶段仍有积压的组件和数量。检查 `Shutdown completed` 的 `drained` 字段。排空失败或超时会中止本次升级，尝试重启旧版本。输入位点可能已提交，超时、强杀或写入失败仍可能丢失在途数据。
- 新版 `stop.sh`、Compose 和 Kubernetes 示例默认等待 330 秒。调整 `HUB_SHUTDOWN_TIMEOUT`（如 `10m`）时，外层停止时间也要留足余量。原地升级保留旧脚本，首次升级仍由旧进程负责退出。旧脚本可显式使用 `./stop.sh --timeout 330 --no-force`（对应默认 300 秒预算）。
- 只替换程序、`lib/librure.so`、`web/` 和 `VERSION`。保留配置、令牌和本地修改的启动脚本。升级前备份配置，期间避免编辑或发布配置。
- 新程序启动失败或 90 秒内未绑定 API 时，临时守护进程尝试恢复本机旧文件并重启。任一节点失败即停止后续升级，已升级节点保留新版本。断电或进程被整体终止时需检查安装目录中的 `.hub-upgrade-*/previous/` 并手动恢复。
- 在 **Operations History → HUB Upgrade** 查进度、节点、任务 ID 和失败原因。主节点另存 `logs/upgrades.jsonl`，无需 cron。

升级旧版后若出现 `unknown checklist condition reference`，在主节点检查报错规则。`condition` 中的 ID 区分大小写，可以引用同一 `<checklist>` 的 check、threshold 或单检查项 iterator 结果，也可以按 ID 引用同一规则下直属的 check、threshold 或单检查项 iterator；写在另一个 `<checklist>` 里的元素不能跨 `<checklist>` 引用。报错信息会说明具体原因（ID 属于另一个 `<checklist>`、同一 ID 被多个节点暴露、iterator 含多个 `<check>` 等）。修正后发布，核对各节点项目状态。若提示 `Waiting for configuration sync`，先恢复同步再从首页升级。

### 2.1 临时文件和正式文件

当点击+（新建组件）或者双击组件后（编辑已有组件）会进入针对组件的编辑模式，需要注意在编辑模式下保存（点击 Save 或者使用 Cmd+S 快捷键），都不会直接保存为正式组件，而是会通过临时文件的方式进行保存，如果需要成为真正可以被使用的组件，需要在 Setting -> Push Changes 进行配置 Review 后进行 Apply。

提交变更后 HUB 会自动重启受影响的 Project。

![PushChanges](png/PushChanges.png)

### 2.2 从本地文件读取配置

组件配置也可以直接放置到 HUB 的 Config 文件夹内，放置后也需要在 Setting -> Load Local Components 进行配置 Review 后进行 Load。

提交变更后 HUB 会自动重启受影响的 Project。

![LoadLocalComponents](png/LoadLocalComponents.png)

### 2.3 灵活使用测试和查看 Sample Data

Output、Ruleset、Plugin、Agent 和 Project 均支持测试。按 Cmd+D 可打开测试编辑器。

已保存的 Ruleset 和 Project 停止时也可以测试。Project 测试使用编辑器中的拓扑，按 ID 测试时优先读取待发布的项目配置。引用的组件也优先使用待发布配置。选择一个 Input 后，可以提交 JSON 对象或事件数组。数组中的事件按顺序通过同一个临时项目，弹窗在本地收集并展示到达各 Output 的消息。

Ruleset 和 Project 测试会在时限内等待已触发的 CEP 缺席窗口。出现超时提示时，当前结果可能不完整。
![PluginTest.png](png/PluginTest.png)
![RulesetTest.png](png/RulesetTest.png)
![ProjectTest.png](png/ProjectTest.png)

每个运行的组件会采集 Sample Data，我们可以通过组件菜单选择 “View Sample Data” 或者在 Project 流转图中对组件进行右键点击查看 Sample Data。Sample Data 每6分钟采样一条，一共保存100条数据。
![SampleData](png/SampleData.png)


### 2.4 其他功能

- 所有组件编辑都支持智能补全、提示；
![EditRuleset.png](png/EditRuleset.png)
- 所有组件编辑的时候都支持语法的 Verify，在 Save 按钮左侧；Input 和 Output 组件支持 Connect Check；
![ConnectCheck.png](png/ConnectCheck.png)
- 搜索框不仅支持搜索配置名，也支持搜索配置内具体配置；
![Search.png](png/Search.png)
- Setting 支持查看 HUB 和 Pluin 的报错，在Error Logs 内查看；Setting 的 Operations History 支持查看历史的配置提交、Project 操作、集群内部指令下发等。
![Errors.png](png/Errors.png)
![OperationsHistory.png](png/OperationsHistory.png)

### 2.5 认证与登录（OIDC 单点登录）

AgentSmith-HUB 支持两种认证方式：

- 传统 Token：在请求头携带 `token: <your-token>`（保留兼容）；
- OIDC（OpenID Connect）：浏览器完成登录后使用 Bearer ID Token，后端验证后放行。

后端公开 `GET /auth/config` 供前端在运行时获取 OIDC 配置；前端在启用 OIDC 时，登录页会显示“Use Single Sign-On”按钮，回调路径默认 `/oidc/callback`。

#### 后端配置（config.yaml）

```yaml
oidc_enabled: true
oidc_issuer: "https://your-idp/realms/your-realm"   # Issuer（可为 OIDC 发现端点对应的 Issuer）
oidc_client_id: "agentsmith-web"                    # 在 IdP 中注册的客户端 ID
oidc_redirect_uri: "https://hub.example.com/oidc/callback"  # 必须在 IdP 客户端允许列表中
oidc_username_claim: "preferred_username"           # 可选，默认优先 preferred_username，否则 email
oidc_allowed_users: ["alice@example.com", "bob"]    # 可选，限制允许访问的用户名（为空表示禁止任何人登录）
oidc_scope: "openid profile email"                   # 可选，默认为 openid profile email

# 可选：启用内置 llmCall 插件，用于单次 LLM 调用（兼容 OpenAI 接口）
llm_api_key: "sk-..."           # 配置后才会注册 llmCall 插件
llm_base_url: "https://api.openai.com/v1"   # 可选，默认如上
```

也可通过环境变量覆盖（优先级更高）：

```bash
OIDC_ENABLED=true
OIDC_ISSUER=https://your-idp/realms/your-realm
OIDC_CLIENT_ID=agentsmith-web
OIDC_REDIRECT_URI=https://hub.example.com/oidc/callback
OIDC_USERNAME_CLAIM=preferred_username
OIDC_ALLOWED_USERS=alice@example.com,bob
OIDC_SCOPE="openid profile email"
```

注意：

- `oidc_enabled: true` 时必须同时配置 `oidc_issuer`、`oidc_client_id`、`oidc_redirect_uri`；
- `oidc_redirect_uri` 必须与 IdP 客户端配置完全一致；如 Hub 位于反向代理/子路径下，请据实设置完整回调地址（例如 `https://hub.example.com/subpath/oidc/callback`），并在 IdP 端放行；
- 用户名判定优先使用 `preferred_username`，找不到则使用 `email`；可通过 `oidc_username_claim` 显式指定；
- 如配置了 `oidc_allowed_users`，仅名单内用户可访问；为空表示禁止任何人登录；
- 传统 Token 方式仍受支持，脚本集成可继续使用 `token` 请求头。

前端说明：前端默认从后端 `GET /auth/config` 动态获取 OIDC 配置，一般无需在前端写死;

回调路由：`/oidc/callback`

### 2.6 启用 AI 功能（LLM 配置）

AgentSmith-HUB 的 AI 功能（Agent 组件、`llmCall` 内置插件、Agent 仪表盘）默认**不启用**，需要在 `config.yaml` 中配置 LLM API 密钥后才能使用。

#### 配置方式

在 `config.yaml` 中添加以下字段：

```yaml
# 必填：API Key，配置后 AI 功能全部启用
llm_api_key: "sk-..."

# 可选：API Base URL，兼容所有 OpenAI 格式接口
# 不填默认使用 https://api.openai.com/v1
llm_base_url: "https://api.openai.com/v1"

# 可选：Agent 和 llm_call 未指定模型时使用的全局默认值
llm_model: "gpt-6-luna"
```

也可以通过环境变量覆盖（优先级高于 config.yaml）：

```bash
LLM_API_KEY=sk-...
LLM_BASE_URL=https://api.openai.com/v1
LLM_MODEL=gpt-6-luna
```

HUB 通过 Chat Completions 调用 GPT-6 Luna 时会发送 `reasoning_effort: none`，以支持 Agent 调用函数工具并保留输出 token 预算。已有配置若显式指定 `gpt-4o-mini`，请更新 `model` 或 `llm_model`。如果 Agent 也显式指定了 `token_limit_param: max_tokens`，切换到 Luna 时请改为 `auto` 或 `max_completion_tokens`。

#### 支持的 LLM 提供商

所有兼容 OpenAI Chat Completions 格式（`/v1/chat/completions`）的服务均可接入：

| 提供商 | llm_base_url |
|--------|-------------|
| OpenAI | `https://api.openai.com/v1`（默认，可不填） |
| Azure OpenAI | `https://<resource>.openai.azure.com/openai/deployments/<deployment>` |
| Anthropic (Claude) | `https://api.anthropic.com/v1`（需兼容层） |
| 阿里云百炼 | `https://dashscope.aliyuncs.com/compatible-mode/v1` |
| DeepSeek | `https://api.deepseek.com/v1` |
| 本地 Ollama | `http://localhost:11434/v1` |
| 其他兼容代理 | 填写对应 Base URL 即可 |

#### 配置后解锁的功能

| 功能 | 说明 |
|------|------|
| **Agent 组件** | 侧栏显示 Agent 类型，可创建、编辑、测试 Agent |
| **Agent 仪表盘** | 展示今日调用次数、平均延迟等统计信息 |
| **`llmCall` 内置插件** | 在 Ruleset 中可直接调用 LLM 进行单次推理 |
| **Memory 工作流** | Agent 工具日志支持生成和提交记忆笔记 |

#### 集群行为

在多节点部署中，只需在 **leader 节点**的 `config.yaml` 中配置 LLM 参数。Leader 启动时会将配置写入 Redis，其余 follower 节点启动时从 Redis 读取，无需在每个节点单独配置。

> **注意**：`llm_api_key` 为空时，AI 相关 UI 入口（Agent 侧栏、仪表盘）将自动隐藏，`llmCall` 插件也不会注册。确认配置生效的最简方式是重启 HUB 后在侧栏查看是否出现 Agent 选项。


## 📚 第三部分：RULESET 语法详解

### 3.1 你的第一个规则

假设我们有这样的数据流入：
```json
{
  "event_type": "login",
  "username": "admin",
  "source_ip": "192.168.1.100",
  "timestamp": 1699999999
}
```

最简单的规则：检测admin登录
```xml
<root author="beginner">
    <rule id="detect_admin_login" name="检测管理员登录">
        <!-- 独立的check，不需要checklist包装 -->
        <check type="EQU" field="username">admin</check>
        
        <!-- 添加标记 -->
        <append field="alert">admin login detected</append>
    </rule>
</root>
```

#### 🔍 语法详解：`<check>` 标签

`<check>` 是规则引擎中最基础的检查单元，用于对数据进行条件判断。

**基本语法：**
```xml
<check type="检查类型" field="字段名">比较值</check>
```

**属性说明：**
- `type`（必需）：指定检查类型，如 `EQU`（相等）、`INCL`（包含）、`REGEX`（正则匹配）等
- `field`（必需）：要检查的数据字段路径
- 标签内容：用于比较的值

**工作原理：**
- 规则引擎从输入数据中提取 `field` 指定的字段值
- 使用 `type` 指定的比较方式，将字段值与标签内容进行比较
- 返回 true 或 false 的检查结果

#### 🔍 语法详解：`<append>` 标签

`<append>` 用于向数据中添加新字段或修改现有字段。

**基本语法：**
```xml
<append field="字段名">要添加的值</append>
```

**属性说明：**
- `field`（必需）：要添加或修改的字段名;
- `type`（可选）：当值为 "PLUGIN" 时，表示使用插件生成值。

**工作原理：**
当规则匹配成功后，`<append>` 操作会执行，向数据中添加指定的字段和值。

输出数据将变成：
```json
{
  "event_type": "login",
  "username": "admin", 
  "source_ip": "192.168.1.100",
  "timestamp": 1699999999,
  "alert": "admin login detected"  // 新添加的字段
}
```

### 3.2 添加更多检查条件

输入数据：
```json
{
  "event_type": "login",
  "username": "admin",
  "source_ip": "192.168.1.100",
  "login_time": 23,  // 23点（晚上11点）
  "failed_attempts": 5
}
```

检测异常时间的admin登录：
```xml
<root author="learner">
    <rule id="suspicious_admin_login" name="可疑管理员登录">
        <!-- 灵活顺序：先检查用户名 -->
        <check type="EQU" field="username">admin</check>
        
        <!-- 再检查时间（深夜） -->
        <check type="MT" field="login_time">22</check>  <!-- 大于22点 -->
        
        <!-- 或者检查失败次数 -->
        <check type="MT" field="failed_attempts">3</check>
        
        <!-- 所有check默认是AND关系，全部满足才继续 -->
        
        <!-- 添加告警信息 -->
        <append field="risk_level">high</append>
        <append field="alert_reason">admin login at unusual time</append>
        
        <!-- 触发告警插件（假设已配置好） -->
        <plugin>send_security_alert(_$ORIDATA)</plugin>
    </rule>
</root>
```

#### 💡 重要概念：多条件检查的默认逻辑

当一个规则中有多个 `<check>` 标签时：
- 默认使用 **AND** 逻辑：所有检查都必须通过，规则才匹配;
- 检查按顺序执行：如果某个检查失败，后续检查不会执行（短路求值）;
- 这种设计提高了性能：尽早失败，避免不必要的检查。

在上面的例子中，三个检查条件必须**全部满足**：
- username 等于 "admin" ;
- login_time 大于 22（晚上10点后）;
- failed_attempts 大于 3。

#### 🔍 语法详解：`<plugin>` 标签

`<plugin>` 用于执行自定义操作，通常用于响应动作。

**基本语法：**
```xml
<plugin>插件名称(参数1, 参数2, ...)</plugin>
```

**特点：**
- 执行操作但不返回值到数据中;
- 通常用于外部动作：发送告警、执行阻断、记录日志等;
- 只在规则匹配成功后执行。

**与 `<append type="PLUGIN">` 的区别：**
- `<plugin>`：执行操作，不返回值;
- `<append type="PLUGIN">`：执行插件并将返回值添加到数据中。

### 3.3 使用动态值

输入数据：
```json
{
  "event_type": "transaction",
  "amount": 10000,
  "user": {
    "id": "user123",
    "daily_limit": 5000,
    "vip_level": "gold"
  }
}
```

检测超过用户限额的交易：
```xml
<root author="dynamic_learner">
    <rule id="over_limit_transaction" name="超限交易检测">
        <!-- 动态比较：交易金额 > 用户日限额 -->
        <check type="MT" field="amount">_$user.daily_limit</check>
        
        <!-- 使用插件计算超出比例（假设有自定义插件） -->
        <append type="PLUGIN" field="over_ratio">
            calculate_ratio(amount, user.daily_limit)
        </append>
        
        <!-- 根据VIP等级添加不同处理 -->
        <check type="EQU" field="user.vip_level">gold</check>
        <append field="action">notify_vip_service</append>
    </rule>
</root>
```

#### 🔍 语法详解：动态引用（_$ 前缀）

`_$` 前缀用于动态引用数据中的其他字段值，而不是使用静态的字符串。

**语法格式：**
- `_$字段名`：引用单个字段（插件内使用不需要遵循该语法）;
- `_$父字段.子字段`：引用嵌套字段（插件内使用不需要遵循该语法）;
- `_$ORIDATA`：引用整个原始数据对象（插件内使用也需要遵循该语法）。

**工作原理：**
- 当规则引擎遇到 `_$` 前缀时，会将其识别为动态引用；但是在插件中要应用检测数据内数据时，不需要使用该前缀，直接使用该字段即可；
- 从当前处理的数据中提取对应字段的值；
- 使用提取的值进行比较或处理。

**在上面的例子中：**
- check 中 `_$user.daily_limit` 从数据中提取 `user.daily_limit` 的值（5000）；
- plugin 中 `amount` 提取 `amount` 字段的值（10000）；`user.daily_limit` 从数据中提取 `user.daily_limit` 的值（5000）；
- 动态比较：10000 > 5000，条件满足。

**常见用法：**
```xml
<!-- 动态比较两个字段 -->
<check type="NEQ" field="current_user">login_user</check>

<!-- 在 append 中使用动态值 -->
<append field="username">_$username</append>

<!-- 在插件参数中使用 -->
<plugin>blockIP(malicious_ip, block_duration)</plugin>
```

**静态文本中的模板插值（新功能）：**

现在可以在单个静态字符串中使用多个变量插值，用于创建动态描述或消息：

```xml
<!-- 内嵌变量插值 -->
<append field="description">检测到从 _$src 到 _$dst 的扫描行为</append>

<!-- 带数组访问 -->
<append field="alert">用户 _$user.id 访问了 _$items.#0.path</append>

<!-- 转义字面量 _$ -->
<append field="msg">价格是 \$100，字段：\_$field</append>
```

**行为说明：**
- 如果字段存在：替换为实际值
- 如果字段不存在：保留占位符（例如 `_$unknown` 保持不变）
- 使用 `\_$` 转义：输出字面量 `_$` 而不进行替换

**_$ORIDATA 的使用：**
`_$ORIDATA` 代表整个原始数据对象，常用于：
- 将完整数据传递给插件进行复杂处理；
- 生成包含所有信息的告警；
- 数据备份或归档。

```xml
<!-- 将整个数据对象发送给分析插件 -->
<append type="PLUGIN" field="risk_analysis">analyzeFullData(_$ORIDATA)</append>

<!-- 生成完整告警 -->
<plugin>sendAlert(_$ORIDATA, "HIGH_RISK")</plugin>
```

## 📊 第四部分：数据处理进阶

### 4.1 灵活的执行顺序

规则引擎的一大特点是灵活的执行顺序：

```xml
<rule id="flexible_way" name="灵活处理示例">
    <!-- 可以先添加时间戳 -->
    <append type="PLUGIN" field="check_time">now()</append>
    
    <!-- 然后进行检查 -->
    <check type="EQU" field="event_type">security_event</check>
    
    <!-- 统计阈值可以放在任何位置 -->
   <threshold group_by="source_ip" range="5m">10</threshold>
    
    <!-- 继续其他检查（假设有自定义插件） -->
    <check type="PLUGIN">is_working_hours(check_time)</check>
    
    <!-- 最后处理 -->
    <append field="processed">true</append>
</rule>
```

#### 💡 重要概念：执行顺序的意义

**为什么执行顺序很重要？**

- **数据增强**：可以先添加字段，然后基于新字段做检查
- **性能优化**：将快速检查放在前面，复杂操作放在后面
- **条件处理**：某些操作可能依赖前面操作的结果

**执行流程：**
- 规则引擎按照 XML 中标签的出现顺序执行检查和数据处理。
- `DETECTION` 规则遇到失败的检查时结束该规则。`EXCLUDE` 规则继续执行数据处理，检查全部通过时丢弃事件。

#### 🔍 语法详解：`<threshold>` 标签

`<threshold>` 用于检测在指定时间窗口内事件发生的频率。

**基本语法：**
```xml
<threshold group_by="分组字段" range="时间范围">阈值</threshold>
```

**属性说明：**
- `group_by`（必需）：按哪个字段分组统计，可以多个字段用逗号分隔；
- `range`（必需）：时间窗口，支持 s(秒)、m(分)、h(时)、d(天)；
- `value`（必需）：触发阈值，达到这个数量时检查通过。

**工作原理：**
- 按 `group_by` 字段对事件分组（如按 source_ip 分组）；
- 在 `range` 指定的滑动时间窗口内统计每组的事件数量；
- 当某组的统计值达到 `value` 时，该检查通过。

**在上面的例子中：**
- 按 source_ip 分组；
- 统计 5 分钟内的事件数；
- 如果某个 IP 在 5 分钟内触发 10 次，则阈值检查通过。

### 4.2 复杂的嵌套数据处理

输入数据：
```json
{
  "request": {
    "method": "POST",
    "url": "https://api.example.com/transfer",
    "headers": {
      "user-agent": "Mozilla/5.0...",
      "authorization": "Bearer token123"
    },
    "body": {
      "from_account": "ACC001",
      "to_account": "ACC999",
      "amount": 50000,
      "metadata": {
        "source": "mobile_app",
        "geo": {
          "country": "CN",
          "city": "Shanghai"
        }
      }
    }
  },
  "timestamp": 1700000000
}
```

处理嵌套数据的规则：
```xml
<root type="DETECTION" author="advanced">
    <rule id="complex_transaction_check" name="复杂交易检测">
        <!-- 检查基本条件 -->
        <check type="EQU" field="request.method">POST</check>
        <check type="INCL" field="request.url">transfer</check>
        
        <!-- 检查金额 -->
        <check type="MT" field="request.body.amount">10000</check>
        
        <!-- 添加地理位置标记 -->
        <append field="geo_risk">_$request.body.metadata.geo.country</append>
        
        <!-- 基于地理位置的阈值检测 -->
        <threshold group_by="request.body.from_account,request.body.metadata.geo.country" 
                   range="1h">3</threshold>
        
        <!-- 使用插件进行深度分析（假设有自定义插件） -->
        <check type="PLUGIN">analyze_transfer_risk(request.body)</check>
        
        <!-- 提取和处理user-agent -->
        <append type="PLUGIN" field="client_info">parseUA(request.headers.user-agent)</append>
        
        <!-- 清理敏感信息 -->
        <del>request.headers.authorization</del>
    </rule>
</root>
```

#### 🔍 语法详解：`<del>` 标签

`<del>` 用于从数据中删除指定的字段。

**基本语法：**
```xml
<del>字段1,字段2,字段3</del>
```

**特点：**
- 使用逗号分隔多个字段；
- 支持嵌套字段路径：`user.password,session.token`；
- 如果字段不存在，不会报错，静默忽略；
- 只在规则匹配成功后执行。

**使用场景：**
- 删除敏感信息（密码、token、密钥等）；
- 清理临时字段；
- 减少数据体积，避免传输不必要的信息。

**在上面的例子中：**
- `request.headers.authorization` 包含敏感的认证信息；
- 使用 `<del>` 在数据处理后删除该字段；
- 确保敏感信息不会被存储或传输。

#### 🔍 语法详解：`<iterator>` 标签

`<iterator>` 用于对数组/列表中的每个元素执行一组检查，支持两种判定方式：`ANY`（任意一个元素匹配即通过）和 `ALL`（所有元素都必须匹配）。

规则的 `<checklist>` 可以引用其中 `<iterator>` 唯一一个 `<check>` 的 ID。该 ID 代表整个数组的 `ANY` 或 `ALL` 结果。下例中，事件标记为高风险或任一条目为高风险即可命中。

```xml
<checklist condition="high_risk or risky_item">
    <check id="high_risk" type="EQU" field="risk">high</check>
    <iterator type="ANY" field="items" variable="item">
        <check id="risky_item" type="EQU" field="item.risk">high</check>
    </iterator>
</checklist>
```

只有迭代器内仅含一个 check 时，外层才能引用它。未被引用的迭代器仍是独立的必过条件。

`<iterator>` 也可以写在 `<checklist>` 之外，作为规则的直属节点，再由 `condition` 按内部唯一 `<check>` 的 ID 引用；两种写法等价，与规则中的先后顺序无关。写在某个 `<checklist>` 内的 `<iterator>` 属于该 `<checklist>`，不能被其他 `<checklist>` 引用。`<iterator>` 不能嵌套 `<iterator>`。

**基本语法：**
```xml
<iterator type="ANY|ALL" field="数组字段路径" variable="迭代变量名">
    <!-- 可包含：check / threshold / checklist -->
    <check ...>...</check>
    <threshold ...>...</threshold>
    <checklist condition="...">
        <check id="..." ...>...</check>
        <!-- 也可包含 threshold -->
    </checklist>
</iterator>
```

**属性说明：**
- `type`（必需）：`ANY` 或 `ALL`
- `field`（必需）：要迭代的数组字段路径；支持：
  - 原生数组：`[]interface{}`、`[]string`、`[]map[string]interface{}`
  - JSON 字符串且内容为数组（会自动解析）
- `variable`（必需）：迭代变量名，用于在内部访问当前元素
  - 命名规则：以字母或下划线开头，只能包含字母、数字、下划线
  - 不可与内部前缀或保留名冲突（如：`_$`、`ORIDATA` 等）

**执行语义：**
- 迭代上下文：在 `<iterator>` 内执行时，默认上下文被替换为仅包含迭代变量的新上下文： `{variable: 当前元素}`。
  - 在内部 `<check>`/`<threshold>`/`<checklist>` 的 `field` 中通过迭代变量访问当前元素，如：`variable.name`、`variable._ip`、`variable.value`。
- `ANY`：任意元素使内部检查整体通过，则迭代返回 true；
- `ALL`：所有元素都满足内部检查，迭代才返回 true。

**示例1：字符串数组（任意一个为公网IP）**
```json
{"ips": ["1.2.3.4", "10.0.0.1", "8.8.8.8"]}
```
```xml
<rule id="ip_any_public" name="任意公网IP">
    <iterator type="ANY" field="ips" variable="_ip">
        <check type="PLUGIN">!isPrivateIP(_ip)</check>
    </iterator>
</rule>
```

**示例2：对象数组（全部进程都不为浏览器）**
```json
{"processes": [{"name":"powershell.exe","cmd":"..."},{"name":"svchost.exe","cmd":"..."}]}
```
```xml
<rule id="no_browser" name="进程白名单">
    <iterator type="ALL" field="processes" variable="proc">
        <check type="NI" field="proc.name" logic="AND" delimiter="|">chrome.exe|firefox.exe</check>
        <checklist condition="a or b">
            <check id="a" type="INCL" field="proc.name">powershell</check>
            <check id="b" type="INCL" field="proc.cmd">-EncodedCommand</check>
        </checklist>
    </iterator>
</rule>
```

**示例3：JSON 字符串数组（全部以 .com 结尾）**
```json
{"targets": "[\"example.com\", \"test.com\"]"}
```
```xml
<rule id="domains_all_com" name="域名后缀检查">
    <iterator type="ALL" field="targets" variable="_domain">
        <check type="END" field="_domain">.com</check>
    </iterator>
</rule>
```
### 4.3 条件组合逻辑（checklist）

输入数据：
```json
{
  "event_type": "file_upload",
  "filename": "document.exe",
  "size": 1048576,
  "source": "email_attachment",
  "sender": "unknown@suspicious.com",
  "hash": "a1b2c3d4..."
}
```

使用条件组合的规则：
```xml
<root author="logic_master">
    <rule id="malware_detection" name="恶意软件检测">
        <!-- 方式1：使用独立check（默认AND关系） -->
        <check type="END" field="filename">.exe</check>
        <check type="MT" field="size">1000000</check>  <!-- 大于1MB -->
        
        <!-- 方式2：使用checklist进行复杂逻辑组合 -->
        <checklist condition="suspicious_file and (email_threat or unknown_hash)">
            <check id="suspicious_file" type="INCL" field="filename" logic="OR" delimiter="|">
                .exe|.dll|.scr|.bat
            </check>
            <check id="email_threat" type="INCL" field="sender">suspicious.com</check>
            <check id="unknown_hash" type="PLUGIN">
                is_known_malware(hash)
            </check>
</checklist>
        
        <!-- 丰富化数据 -->
        <append type="PLUGIN" field="virus_scan">virusTotal(hash)</append>
        <append field="threat_level">high</append>
        
        <!-- 自动响应（假设有自定义插件） -->
        <plugin>quarantine_file(filename)</plugin>
        <plugin>notify_security_team(_$ORIDATA)</plugin>
    </rule>
</root>
```

#### 🔍 语法详解：`<checklist>` 标签

`<checklist>` 允许你使用自定义的逻辑表达式组合多个检查条件。

**基本语法：**
```xml
<checklist condition="逻辑表达式">
    <check id="标识符1" ...>...</check>
    <check id="标识符2" ...>...</check>
</checklist>
```

**属性说明：**
- `condition`（必需）：使用检查节点的 `id` 构建的逻辑表达式

**逻辑表达式语法：**
- 使用 `and`、`or` 连接条件；
- 使用 `()` 分组，控制优先级；
- 使用 `not` 取反；
- 只能使用小写的逻辑操作符。

**示例表达式：**
- `a and b and c`：所有条件都满足；
- `a or b or c`：任一条件满足；
- `(a or b) and not c`：a或b满足，且c不满足；
- `a and (b or (c and d))`：复杂嵌套条件。

规则直属的 `<threshold id="rapid_creation">` 可以写在 `<checklist>` 前后，供 `condition="excessive_permissions and rapid_creation"` 引用。阈值在第一个引用它的 checklist 执行时计数，多个 checklist 共享同一事件的结果。未引用的阈值仍按原顺序独立判断。同名时优先使用 checklist 内的 ID。

条件先查找当前 checklist 内的 ID，再查找规则直属节点。其他 checklist 的同名 ID 不参与解析。未被引用的 iterator 仍是独立的必过步骤，内部 check 可重名。引用有歧义的 ID 会报错。

在 `DETECTION` 规则中，前置步骤失败时，后面的 checklist 不会执行。执行到 checklist 时，其中的条件操作数都会求值，所以即使整个条件为假，阈值也可能已经计数。要让阈值只统计通过某项检查的事件，请将该检查作为独立步骤放在计数之前。

`<checklist>` 可以直接包含 `<check>`、`<threshold>` 和 `<iterator>`。`<iterator>` 可以直接包含 `<check>`、`<threshold>` 和 `<checklist>`。iterator 或 sequence event 内部的 checklist 只支持本地 check 和 threshold。

**升级时的计数状态** 单阈值规则沿用原 Redis 键。旧版多阈值规则的历史计数无法可靠拆分，升级后会重新计数。多阈值规则按声明隔离计数，建议为每个阈值设置唯一 ID。调整阈值顺序不会把计数转给其他 ID。在多阈值规则中修改阈值配置，或在单阈值和多阈值之间切换会改变计数键。

引用解析的完整规则：

| 被引用元素 | 同一 `<checklist>` 内 | 规则直属，按 ID | 另一个 `<checklist>` 内 |
|---|---|---|---|
| `<check>` | 可引用 | 可引用（成为操作数） | 不可引用 |
| `<threshold>` | 可引用 | 可引用（成为操作数，可被多个 checklist 共享） | 不可引用 |
| `<iterator>` | 仅当其内只有一个 `<check>` | 同上 | 不可引用 |

`<checklist>` 不能嵌套 `<checklist>`，遇到会直接报错而不是忽略其中一层。

**在checklist中使用threshold的示例：**
```xml
<checklist condition="suspicious_activity and high_frequency">
    <check id="suspicious_activity" type="INCL" field="command">powershell|cmd|wmic</check>
    <threshold id="high_frequency" group_by="source_ip" range="5m">10</threshold>
</checklist>
```
- 检查命令是否包含可疑关键词
- 同时检查源IP在5分钟内是否触发超过10次
- 两个条件都满足时，checklist通过

**工作原理：**
- 执行所有带 `id` 的检查节点和阈值节点，记录每个节点的结果（true/false）
- 将结果代入 `condition` 表达式计算最终结果
- 如果最终结果为 true，则 checklist 通过

**支持节点类型：**
- `<check>` 节点：执行字段检查、正则匹配、插件调用等
- `<threshold>` 节点：执行阈值检测，支持计数、求和、分类统计等模式

#### 🔍 语法详解：多值匹配（logic 和 delimiter）

当需要检查一个字段是否匹配多个值时，可以使用多值匹配语法。

**基本语法：**
```xml
<check type="类型" field="字段" logic="OR|AND" delimiter="分隔符">
    值1分隔符值2分隔符值3
</check>
```

**属性说明：**
- `logic`："OR" 或 "AND"，指定多个值之间的逻辑关系；
- `delimiter`：分隔符，用于分割多个值。

**工作原理：**
- 使用 `delimiter` 将标签内容分割成多个值
- 对每个值分别进行检查
- 根据 `logic` 决定最终结果：
   - `logic="OR"`：任一值匹配即返回 true
   - `logic="AND"`：所有值都匹配才返回 true

**在上面的例子中：**
```xml
<check id="suspicious_file" type="INCL" field="filename" logic="OR" delimiter="|">
    .exe|.dll|.scr|.bat
</check>
```
- 检查 filename 是否包含 .exe、.dll、.scr 或 .bat；
- 使用 OR 逻辑：任一扩展名匹配即可；
- 使用 | 作为分隔符。

### 4.4 CEP：复杂事件处理（CEP）

`<sequence>` 元素用于在时间窗口内检测多个事件的有序模式。与单事件匹配不同，序列检测通过共享字段关联不同事件，并检查时间顺序。

**建议：** CEP 规则较多或吞吐较高时，优先使用 `local_cache="true"`。引擎会把序列 key/state 放在内存，把事件快照 value 存在本地 Pebble 磁盘中，通常能更好地平衡性能与内存占用。

**典型应用场景：**

| 场景 | 模式 | 描述 |
|------|------|------|
| 暴力破解后横向移动 | `brute -> login_success -> rdp` | 多次登录失败，然后成功，接着 RDP 会话 |
| 登录未做 MFA | `login -> !mfa` | 登录后未进行 MFA 验证 |
| 登录后数据外泄 | `login -> exfil` | 登录后出现大文件传输 |
| 攻击链检测 | `recon -> exploit -> persist -> exfil` | 完整杀伤链检测 |

#### 基本结构

```xml
<rule id="rule_id" name="规则名称">
    <!-- 可选：前置过滤（应用于每个入站事件） -->
    <check type="..." field="...">value</check>

    <!-- 序列检测 -->
    <sequence within="时间窗口" group_by="字段" local_cache="true|false">
        <event id="事件ID" event_time="时间字段" group_by="字段">
            <!-- 事件匹配条件：check / checklist / threshold -->
        </event>

        <event id="事件ID" event_time="时间字段">
            <!-- 事件匹配条件 -->
        </event>

        <condition>表达式</condition>
    </sequence>

    <!-- 可选：序列完成后的操作 -->
    <append field="...">value</append>
</rule>
```

#### 元素参考

**`<sequence>` 属性：**

| 属性 | 必填 | 描述 |
|------|------|------|
| `within` | 是 | 时间窗口（如 `30s`、`5m`、`1h`、`1d`） |
| `group_by` | 除非每个事件都已设置 | 序列关联字段，多个用逗号分隔。所有字段均须存在且非空。 |
| `local_cache` | 否 | `true` 使用本地缓存（内存 key/state + Pebble 磁盘 value 快照，推荐），`false` 使用 Redis |

**`<event>` 属性：**

| 属性 | 必填 | 描述 |
|------|------|------|
| `id` | 是 | 唯一标识符，在 `<condition>` 中引用 |
| `event_time` | 否 | 包含事件时间戳的字段名 |
| `group_by` | 序列未设置时必填 | 序列级 `group_by` 优先。所有关联字段均须存在且非空。 |

设置 `group_by="tenant,user"` 后，缺少任一字段的事件都不会推进序列。事件内的 `checklist` 阈值对同一条匹配事件最多计数一次。

**升级提示**  同一条规则内的多个序列、同一规则集中 ID 互为前缀的序列规则（如 `r` 和 `r1`）会重新累计 Redis 窗口。关联值中含有 `|` 或 ASCII 单元分隔符时，对应的阈值和序列也会重新累计。

**`<condition>` 操作符：**

| 操作符 | 含义 | 示例 |
|--------|------|------|
| `->` | 序列（A 后接 B） | `a -> b` |
| `and` | 同一事件满足两个条件 | `a and b` |
| `or` | 同一事件满足其一 | `a or b` |
| `!` | 缺席（不能出现） | `a -> !b` |
| `()` | 分组 | `a -> (b or c)` |

#### 示例 1：基本序列

```xml
<rule id="login_then_exfil" name="登录后数据外泄">
    <sequence within="10m" group_by="source_ip" local_cache="true">
        <event id="login" event_time="timestamp">
            <check type="EQU" field="event_type">login</check>
            <check type="EQU" field="result">success</check>
        </event>
        <event id="exfil" event_time="timestamp">
            <check type="EQU" field="event_type">file_transfer</check>
            <check type="INCL" field="direction">outbound</check>
        </event>
        <condition>login -> exfil</condition>
    </sequence>
    <append field="alert_type">post_login_data_exfiltration</append>
</rule>
```

#### 示例 2：缺席检测（登录未做 MFA）

```xml
<rule id="login_no_mfa" name="登录后未验证MFA">
    <sequence within="2m" group_by="user_id">
        <event id="login">
            <check type="EQU" field="event_type">login</check>
        </event>
        <event id="mfa">
            <check type="EQU" field="event_type">mfa_verify</check>
        </event>
        <condition>login -> !mfa</condition>
    </sequence>
    <append field="alert_type">missing_mfa</append>
</rule>
```

当登录发生后 2 分钟内没有 MFA 验证时触发。

#### 示例 3：多数据源关联

当事件来自不同数据源且字段名不同时：

```xml
<rule id="multi_source" name="防火墙拦截后认证绕过">
    <sequence within="5m">
        <event id="fw_block" group_by="src_ip" event_time="fw_timestamp">
            <check type="EQU" field="action">block</check>
        </event>
        <event id="auth_success" group_by="client_ip" event_time="auth_time">
            <check type="EQU" field="event_type">authentication</check>
            <check type="EQU" field="result">success</check>
        </event>
        <condition>fw_block -> auth_success</condition>
    </sequence>
</rule>
```

引擎按位置映射进行关联：`fw_block.src_ip` 对应 `auth_success.client_ip`。

#### 示例 4：分支模式（OR）

```xml
<rule id="login_suspicious" name="登录后可疑活动">
    <sequence within="15m" group_by="user_id" local_cache="true">
        <event id="login">
            <check type="EQU" field="event_type">login</check>
        </event>
        <event id="priv_esc">
            <check type="EQU" field="event_type">privilege_escalation</check>
        </event>
        <event id="data_access">
            <check type="EQU" field="event_type">sensitive_data_access</check>
        </event>
        <condition>login -> (priv_esc or data_access)</condition>
    </sequence>
</rule>
```

#### 示例 5：在 stage 中用 `<checklist>` 表达嵌套逻辑（OR/NOT）

下面的 stage 使用 `<checklist>` 在同一事件阶段内表达 OR/NOT（而不是只用 `and` 做包装）：

```xml
<rule id="failed_admin_or_root_then_exfil" name="失败的（admin|root）登录且无 MFA，然后数据外泄">
    <sequence within="10m" group_by="user_id" local_cache="true">
        <event id="login">
            <checklist condition="is_login and (failed or denied) and (admin or root) and not mfa">
                <check id="is_login" type="EQU" field="event_type">login</check>
                <check id="failed" type="EQU" field="result">failed</check>
                <check id="denied" type="EQU" field="result">denied</check>
                <check id="admin" type="EQU" field="role">admin</check>
                <check id="root" type="EQU" field="role">root</check>
                <!-- 如果该字段存在且为 true，则 checklist 条件为 false -->
                <check id="mfa" type="EQU" field="mfa">true</check>
            </checklist>
        </event>

        <event id="exfil">
            <check type="EQU" field="event_type">file_transfer</check>
            <check type="INCL" field="direction">outbound</check>
        </event>

        <condition>login -> exfil</condition>
    </sequence>

    <append field="alert_type">login_to_exfil_no_mfa</append>
    <append field="user_from_login">_$#login.user_id</append>
</rule>
```

#### 示例 6：缺席检测与“缺失 stage”字段可用性

当使用缺席条件如 `login -> !mfa` 时，缺席 stage（`mfa`）不会把快照写入最终输出。
因此在序列完成后的操作中 `_$#mfa.*` 不可用；应改用“已出现 stage”里的数据。

```xml
<rule id="login_no_mfa" name="登录后未验证 MFA">
    <sequence within="2m" group_by="user_id" local_cache="true">
        <event id="login">
            <check type="EQU" field="event_type">login</check>
        </event>
        <event id="mfa">
            <check type="EQU" field="event_type">mfa_verify</check>
        </event>
        <condition>login -> !mfa</condition>
    </sequence>

    <append field="alert_type">missing_mfa</append>
    <append field="user_from_login">_$#login.user_id</append>
</rule>
```

#### 跨事件字段引用

序列完成后，可以通过 `_$#event_id.field` 语法访问之前事件的字段：

```xml
<append field="initial_login_ip">_$#login.source_ip</append>
<append field="exfil_dest">_$dest_ip</append>  <!-- 当前事件字段 -->
```

#### Sequence Context（`_@`）引用

在 `<sequence>` 内，`_@` 用于读取序列级上下文：

- 读取：`_@path.to.key`
- 写入：在 `<event>` 内使用 `<append field="_@path.to.key">...</append>`

示例：

```xml
<sequence within="10m" group_by="user_id" local_cache="true">
    <event id="download">
        <check type="EQU" field="event_type">download</check>
        <append field="_@file.current">_$file_path</append>
    </event>
    <event id="exec">
        <check type="EQU" field="event_type">exec</check>
        <check type="EQU" field="file_path">_@file.current</check>
    </event>
    <condition>download -> exec</condition>
</sequence>
```

#### 事件时间与乱序处理

在每个事件定义上指定 `event_time`，可以读取日志时间戳并对乱序到达的事件排序。省略配置、字段缺失或时间戳无法解析时，使用 HUB 处理时间。

```xml
<event id="login" event_time="timestamp">
    <!-- 从匹配的事件中读取 timestamp 字段 -->
</event>
```

支持 Unix 时间戳（秒或毫秒）、ISO 8601 和 RFC 3339 等格式。

匹配阶段的时间戳必须严格递增。从日志字段读到的首尾时间跨度不得超过 `within`，回退到处理时间的时间戳仍用于判断顺序。日志时间戳超出窗口的事件归在缺席检查范围之外。状态过期与末尾缺席确认使用 HUB 的处理时钟，晚到事件需要在序列状态仍可用时参与匹配。

#### 测试包含多条事件的序列

在规则集测试编辑器中粘贴一个 JSON 数组，或在一次测试 API 请求中把数组传给 `data` 或 `datas`。每次测试请求使用独立的序列状态。

```json
[
  {"job_id": "job-1", "step": "start", "timestamp": "2026-12-07T10:00:00Z"},
  {"job_id": "job-1", "step": "finish", "timestamp": "2026-12-07T10:00:20Z"}
]
```

#### 序列完成时的运行观测与输出字段

序列检测会在内部维护状态，直到 `<sequence>` 条件满足为止；在此期间，规则引擎不会把输出发给下游组件。只有当序列完成时（包括 `a -> !b` 这类缺席检测），引擎才会构建最终的富化结果，然后执行序列后的操作。

当序列完成时，向下游发出的 payload 会包含：
- `_sequence_events`：`map[event_id] -> raw data`，覆盖该序列每个匹配阶段
- `_sequence_condition`：编译后的条件表达式（例如原始 `a -> b` 表达式）
- 序列完成后的跨事件字段引用：使用 `_$#event_id.field`（引擎在执行期间使用 `#<event_id>` 快照），但内部的 `#<event_id>` 键会在输出前被移除

如果序列通过缺席完成（例如 `login -> !mfa`），序列后只运行数据处理操作（`append`、`modify`、`mask`、`del`、`plugin`）。

## 🔧 第五部分：高级特性详解

### 5.1 阈值检测的三种模式

`<threshold>` 标签不仅可以简单计数，还支持三种强大的统计模式：

- **默认模式（计数）**：统计事件发生次数
- **SUM 模式**：对指定字段求和
- **CLASSIFY 模式**：统计不同值的数量（去重计数）

#### 场景1：登录失败次数统计（默认计数）

输入数据流：
```json
// 10:00
{"event": "login_failed", "user": "john", "ip": "1.2.3.4"}
// 10:01
{"event": "login_failed", "user": "john", "ip": "1.2.3.4"}
// 10:02
{"event": "login_failed", "user": "john", "ip": "1.2.3.4"}
// 10:03
{"event": "login_failed", "user": "john", "ip": "1.2.3.4"}
// 10:04
{"event": "login_failed", "user": "john", "ip": "1.2.3.4"}
```

规则：
```xml
<rule id="brute_force_detection" name="暴力破解检测">
    <check type="EQU" field="event">login_failed</check>
    
    <!-- 5分钟内同一用户和IP失败5次 -->
   <threshold group_by="user,ip" range="5m">5</threshold>
    
    <append field="alert_type">brute_force_attempt</append>
    <plugin>block_ip(ip, 3600)</plugin>  <!-- 封禁1小时 -->
</rule>
```

#### 场景2：交易金额统计（SUM模式）

输入数据流：
```json
// 今天的交易
{"event": "transfer", "user": "alice", "amount": 5000}
{"event": "transfer", "user": "alice", "amount": 8000}
{"event": "transfer", "user": "alice", "amount": 40000}  // 累计53000，触发！
```

规则：
```xml
<rule id="daily_limit_check" name="日限额检测">
    <check type="EQU" field="event">transfer</check>
    
    <!-- 24小时内累计金额超过50000 -->
    <threshold group_by="user" range="24h" count_type="SUM" 
               count_field="amount">50000</threshold>
    
    <append field="action">freeze_account</append>
</rule>
```

#### 🔍 高级语法：threshold 的 SUM 模式

**属性说明：**
- `count_type="SUM"`：启用求和模式；
- `count_field`（必需）：要求和的字段名；
- `value`：当累计和达到此值时触发。

**工作原理：**
- 按 `group_by` 分组
- 在时间窗口内累加 `count_field` 的值
- 当累计值达到 `value` 时触发

#### 场景3：访问资源统计（CLASSIFY模式）

输入数据流：
```json
{"user": "bob", "action": "download", "file_id": "doc001"}
{"user": "bob", "action": "download", "file_id": "doc002"}
{"user": "bob", "action": "download", "file_id": "doc003"}
// ... 访问了26个不同文件
```

规则：
```xml
<rule id="data_exfiltration_check" name="数据外泄检测">
    <check type="EQU" field="action">download</check>
    
    <!-- 1小时内访问超过25个不同文件 -->
    <threshold group_by="user" range="1h" count_type="CLASSIFY" 
               count_field="file_id">25</threshold>
    
    <append field="risk_score">high</append>
    <plugin>alert_dlp_team(_$ORIDATA)</plugin>
</rule>
```

#### 🔍 高级语法：threshold 的 CLASSIFY 模式

**属性说明：**
- `count_type="CLASSIFY"`：启用去重计数模式；
- `count_field`（必需）：要统计不同值的字段；
- `value`：当不同值数量达到此值时触发。

**工作原理：**
- 按 `group_by` 分组
- 在时间窗口内收集 `count_field` 的所有不同值
- 当不同值的数量达到 `value` 时触发

**使用场景：**
- 检测扫描行为（访问多个不同端口/IP）；
- 数据外泄检测（访问多个不同文件）；
- 异常行为检测（使用多个不同账号）。

### 5.2 内置插件系统

AgentSmith-HUB 提供了丰富的内置插件，无需额外开发即可使用。

#### 🧩 内置插件完整列表

##### 检查类插件（返回bool）

| 插件名 | 功能 | 参数 | 示例 |
|--------|------|------|------|
| `isPrivateIP` | 检查IP是否为私有地址 | ip (string) | `isPrivateIP(source_ip)` |
| `cidrMatch` | 检查IP是否在CIDR范围内 | ip (string), cidr (string) | `cidrMatch(client_ip, "192.168.1.0/24")` |
| `geoMatch` | 检查IP所属国家 | ip (string), countryISO (string) | `geoMatch(source_ip, "US")` |
| `base64OffsetContains` | 按三种字节偏移搜索 Base64 片段，区分大小写 | text, needle, 可选 format 和 charset | `base64OffsetContains(message, "marker", "std", "wide")` |
| `suppressOnce` | 告警抑制 | key (any), windowSec (int), ruleid (string, optional) | `suppressOnce(alert_key, 300, "rule_001")` |
| `suppress` | 告警抑制(新版) | window (int or string), keyParts(...any) | `suppress(300, "rule_001", source_ip, destination_ip)`  `suppress("5m", "rule_001", source_ip, destination_ip, host_id)` |

##### 数据处理插件（返回各种类型）

#### 时间处理插件
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `now` | 获取当前时间戳 | 可选：format (unix/ms/rfc3339) | `now()` |
| `dayOfWeek` | 获取星期几 (0-6, 0=周日) | 可选：timestamp (int64) | `dayOfWeek()` |
| `hourOfDay` | 获取小时 (0-23) | 可选：timestamp (int64) | `hourOfDay()` |
| `tsToDate` | 时间戳转RFC3339格式 | timestamp (int64) | `tsToDate(timestamp)` |
| `parseTimestamp` | 解析日期文本并返回 Unix 秒。格式未指定时区时按 UTC 解析 | text (string), Go 时间格式 (string), 可选秒偏移量 (integer) | `parseTimestamp(event_time, "2006-01-02 15:04:05", 3600)` |

#### 编码和哈希插件
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `base64Encode` | Base64 编码，可先转换字符集 | input, 可选 format 和 charset | `base64Encode(data, "rawurl")` |
| `base64Decode` | 解码完整的 Base64 值，可将结果转换为 UTF-8 文本 | input, 可选 format 和 charset | `base64Decode(encoded_data, "std", "utf16le")` |
| `hashMD5` | MD5哈希 | input (string) | `hashMD5(data)` |
| `hashSHA1` | SHA1哈希 | input (string) | `hashSHA1(data)` |
| `hashSHA256` | SHA256哈希 | input (string) | `hashSHA256(data)` |

`format` 默认为 `std`，使用标准字母表和填充。`rawstd` 使用标准字母表且无填充，`url` 使用 URL-safe 字母表和填充，`rawurl` 使用 URL-safe 字母表且无填充。

`charset` 默认为 `utf8`，Base64 操作直接处理字符串的字节。`utf16le` 和 `wide` 表示 UTF-16LE，`utf16be` 表示 UTF-16BE。`utf16` 编码时添加 UTF-16LE BOM，解码时根据 BOM 识别字节序。`base64OffsetContains` 在整段日志文本中搜索匹配片段，`needle` 转成目标字符集后至少需要两个字节。

```xml
<check type="PLUGIN">base64OffsetContains(message, "marker", "std", "wide")</check>
<append type="PLUGIN" field="decoded_payload">base64Decode(payload, "rawurl", "utf16le")</append>
```

#### URL解析插件
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `extractDomain` | 从URL提取域名 | urlOrHost (string) | `extractDomain(url)` |
| `extractTLD` | 提取顶级域名 | domain (string) | `extractTLD(domain)` |
| `extractSubdomain` | 提取子域名 | host (string) | `extractSubdomain(host)` |

#### 字符串处理插件
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `replace` | 字符串替换 | input (string), old (string), new (string) | `replace(text, "old", "new")` |
| `regexExtract` | 正则提取 | input (string), pattern (string) | `regexExtract(text, "\\d+")` |
| `regexReplace` | 正则替换 | input (string), pattern (string), replacement (string) | `regexReplace(text, "\\d+", "NUMBER")` |

#### 数据解析插件
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `parseJSON` | 解析JSON字符串 | jsonString (string) | `parseJSON(json_data)` |
| `parseUA` | 解析User-Agent | userAgent (string) | `parseUA(user_agent)` |
| `parseURI` | 解析URI字符串为JSON对象，包含路径、查询参数等组件 | uri (string) | `parseURI(uri_string)` |

#### 威胁情报插件
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `virusTotal` | VirusTotal查询 | hash (string), apiKey (string, optional) | `virusTotal(file_hash)` |
| `shodan` | Shodan查询 | ip (string), apiKey (string, optional) | `shodan(ip_address)` |
| `threatBook` | 微步在线查询 | queryValue (string), queryType (string), apiKey (string, optional) | `threatBook(ip, "ip")` |

#### LLM 插件（可选内置）
| 插件 | 功能 | 参数 | 示例 |
|------|------|------|------|
| `llmCall` | 单次 LLM 调用（兼容 OpenAI 的接口） | systemPrompt (string, 必填), userMessage (string, 可选), model (string, 可选), maxTokens (int, 可选) | `llmCall("你是摘要助手。", "请用一句话概括。")` |

**说明：** 仅在 `config.yaml` 中配置了 `llm_api_key` 时才会注册 `llmCall` 插件。API Key 与 Base URL 从 config 读取，不作为插件参数。配置示例：

```yaml
llm_api_key: "sk-..."           # 必填，用于启用 llmCall
llm_base_url: "https://api.openai.com/v1"   # 可选，默认为 OpenAI
```

**注意插件参数格式**：
- 当引用数据中的字段时，无需使用 `_$` 前缀，直接使用字段名：`source_ip`
- 当完整引用全部原始数据时：`_$ORIDATA`
- 当使用静态值时，直接使用字符串（带引号）：`"192.168.1.0/24"`
- 当使用数字时，不需要引号：`300`

## 第六部分：Ruleset 最佳实践

### 6.1 复杂逻辑组合

```xml
<rule id="complex_plugin_usage" name="Complex Plugin Usage">
    <!-- 使用checklist组合多个条件 -->
    <checklist condition="(private_ip or suspicious_country) and not excluded">
  <check id="private_ip" type="PLUGIN">isPrivateIP(source_ip)</check>
  <check id="suspicious_country" type="PLUGIN">geoMatch(source_ip, "CN")</check>
  <check id="excluded" type="PLUGIN">cidrMatch(source_ip, "10.0.0.0/8")</check>
</checklist>
    
    <!-- 数据富化 -->
    <append type="PLUGIN" field="threat_intel">virusTotal(file_hash)</append>
    <append type="PLUGIN" field="geo_info">shodan(source_ip)</append>
    
    <!-- 时间相关处理 -->
    <append type="PLUGIN" field="hour">hourOfDay()</append>
    <check type="PLUGIN">hourOfDay() > 22</check>
</rule>
```

### 6.2 告警抑制示例
旧版：
```xml
<rule id="suppression_example" name="Alert Suppression">
    <check type="EQU" field="event_type">login_failed</check>
    <check type="PLUGIN">suppressOnce(source_ip, 300, "login_brute_force")</check>
    <append field="alert_type">brute_force</append>
</rule>
```
新版：
```xml
<rule id="suppression_example" name="Alert Suppression">
    <check type="EQU" field="event_type">login_failed</check>
    <check type="PLUGIN">suppress(300, "login_brute_force", source_ip)</check>
    <append field="alert_type">brute_force</append>
</rule>
<rule id="suppression_example" name="Alert Suppression">
    <check type="EQU" field="event_type">login_failed</check>
    <check type="PLUGIN">suppress("5m", "login_brute_force", source_ip, host_id)</check>
    <append field="alert_type">brute_force</append>
</rule>
```

### 6.3 数据转换示例

```xml
<rule id="data_transformation" name="Data Transformation">
    <check type="EQU" field="content_type">json</check>
    
    <!-- 解析JSON并提取字段 -->
    <append type="PLUGIN" field="parsed_data">parseJSON(raw_content)</append>
    <append field="user_id">parsed_data.user.id</append>
    
    <!-- 编码处理 -->
    <append type="PLUGIN" field="encoded">base64Encode(sensitive_data)</append>
    
    <!-- 哈希计算 -->
    <append type="PLUGIN" field="content_hash">hashSHA256(raw_content)</append>
</rule>
```

#### 内置插件使用示例

##### 网络安全场景

输入数据：
```json
{
  "event_type": "network_connection",
  "source_ip": "10.0.0.100",
  "dest_ip": "185.220.101.45",
  "dest_port": 443,
  "bytes_sent": 1024000,
  "connection_duration": 3600
}
```

使用内置插件的规则：
```xml
<rule id="suspicious_connection" name="可疑连接检测">
    <!-- 检查是否为外部连接 -->
    <check type="PLUGIN">isPrivateIP(source_ip)</check>  <!-- 源是内网 -->
    <check type="PLUGIN">!isPrivateIP(dest_ip)</check>  <!-- 目标是外网 -->
    
    <!-- 检查地理位置 -->
    <append type="PLUGIN" field="dest_country">geoMatch(dest_ip)</append>
    
    <!-- 添加时间戳 -->
    <append type="PLUGIN" field="detection_time">now()</append>
    <append type="PLUGIN" field="detection_hour">hourOfDay()</append>
    
    <!-- 计算数据外泄风险 -->
    <check type="MT" field="bytes_sent">1000000</check>  <!-- 大于1MB -->
    
    <!-- 生成告警 -->
    <append field="alert_type">potential_data_exfiltration</append>
    
    <!-- 查询威胁情报（如果有配置） -->
    <append type="PLUGIN" field="threat_intel">threatBook(dest_ip, "ip")</append>
</rule>
```

##### 威胁情报检测场景

展示灵活执行顺序的优势：先检查基础条件，再查询威胁情报，最后基于结果决策。

输入数据：
```json
{
  "event_type": "network_traffic",
  "datatype": "external_connection",
  "source_ip": "192.168.1.100",
  "dest_ip": "45.142.120.181",
  "dest_port": 443,
  "protocol": "tcp",
  "bytes_sent": 5000,
  "timestamp": 1700000000
}
```

威胁情报检测规则：
```xml
<rule id="threat_intel_detection" name="威胁情报检测">
    <!-- 第1步：检查数据类型，快速过滤 -->
    <check type="EQU" field="datatype">external_connection</check>
   
    <!-- 第2步：确认目标IP是公网地址 -->
    <check type="PLUGIN">!isPrivateIP(dest_ip)</check>

    <!-- 第3步：查询威胁情报，增强数据 -->
    <append type="PLUGIN" field="threat_intel">threatBook(dest_ip, "ip")</append>
    
    <!-- 第4步：解析威胁情报结果 -->
    <append type="PLUGIN" field="threat_level">
        parseJSON(threat_intel)
    </append>
    
    <!-- 第5步：基于威胁等级进行判断 -->
    <checklist condition="high_threat or (medium_threat and has_data_transfer)">
        <check id="high_threat" type="EQU" field="threat_level">high</check>
        <check id="medium_threat" type="EQU" field="threat_level">medium</check>
        <check id="has_data_transfer" type="MT" field="bytes_sent">1000</check>
    </checklist>
    
    <!-- 第6步：丰富告警信息 -->
    <append field="alert_title">Malicious IP Communication Detected</append>
    <append type="PLUGIN" field="ip_reputation">
        parseJSON(threat_intel.reputation_score)
    </append>
    <append type="PLUGIN" field="threat_tags">
        parseJSON(threat_intel.tags)
    </append>
    
    <!-- 第7步：生成详细告警（假设有自定义插件） -->
    <plugin>generateThreatAlert(_$ORIDATA, threat_intel)</plugin>
</rule>
```

#### 💡 关键优势展示

这个示例展示了灵活执行顺序的几个关键优势：

- **性能优化**：先执行快速检查（datatype），避免对所有数据查询威胁情报；
- **逐步增强**：先确认是公网IP，再查询威胁情报，避免无效查询；
- **动态决策**：基于威胁情报的返回结果动态调整后续处理；
- **条件响应**：只对高威胁等级执行响应操作；
- **数据利用**：充分利用威胁情报返回的丰富数据。

如果使用固定执行顺序，就无法实现这种"先查询情报，再基于结果决策"的灵活处理方式。

##### 日志分析场景

输入数据：
```json
{
  "timestamp": 1700000000,
  "log_level": "ERROR",
  "message": "Failed login attempt",
  "user_agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64)...",
  "request_body": "{\"username\":\"admin\",\"password\":\"***\"}",
  "stack_trace": "java.lang.Exception: Authentication failed\n\tat com.example..."
}
```

日志处理规则：
```xml
<rule id="log_analysis" name="错误日志分析">
    <check type="EQU" field="log_level">ERROR</check>
    
    <!-- 解析JSON数据 -->
    <append type="PLUGIN" field="parsed_body">parseJSON(request_body)</append>
    
    <!-- 解析User-Agent -->
    <append type="PLUGIN" field="browser_info">parseUA(user_agent)</append>
    
    <!-- 解析URI以提取路径和查询参数 -->
    <append type="PLUGIN" field="uri_info">parseURI(request_uri)</append>
    <append field="api_path">uri_info.path</append>
    <append field="query_params">uri_info.query</append>
    
    <!-- 提取错误信息 -->
    <append type="PLUGIN" field="error_type">
        regexExtract(stack_trace, "([A-Za-z.]+Exception)")
    </append>
    
    <!-- 时间处理 -->
    <append type="PLUGIN" field="readable_time">tsToDate(timestamp)</append>
    <append type="PLUGIN" field="hour">hourOfDay(timestamp)</append>
    
    <!-- 覆盖消息中的密码片段 -->
    <mask field="message" pattern='("password"\s*:\s*")[^"]*'>$1[REDACTED]</mask>
    
    <!-- 告警抑制：同类错误5分钟只报一次 -->
    <check type="PLUGIN">suppressOnce(error_type, 300, "error_log_analysis")</check>
    
    <!-- 生成告警（假设有自定义插件） -->
    <plugin>sendToElasticsearch(_$ORIDATA)</plugin>
</rule>
```

##### URI解析用于API分析（Kubernetes审计示例）

`parseURI` 插件特别适用于分析API请求，例如Kubernetes审计日志：

输入数据：
```json
{
  "requestURI": "/api/v1/namespaces/java-prod/pods/prod-maenginecore-5546b58ff-hv8r8/exec?stdin=false&stdout=true&stderr=true&tty=false&container=maenginecore&command=sh&command=-c&command=locale+-a"
}
```

规则示例：
```xml
<rule id="k8s_api_analysis" name="Kubernetes API请求分析">
    <!-- 解析URI以提取结构化信息 -->
    <append type="PLUGIN" field="uri_parsed">parseURI(requestURI)</append>
    
    <!-- 提取路径段用于分析 -->
    <append field="api_version">uri_parsed.pathSegments.1</append>
    <append field="resource_type">uri_parsed.pathSegments.2</append>
    <append field="namespace">uri_parsed.pathSegments.3</append>
    <append field="resource_name">uri_parsed.pathSegments.5</append>
    <append field="action">uri_parsed.pathSegments.6</append>
    
    <!-- 提取查询参数 -->
    <append field="container_name">uri_parsed.query.container</append>
    <append field="commands">uri_parsed.query.command</append>
    
    <!-- 检查可疑的exec操作 -->
    <checklist condition="exec_action and suspicious_container">
        <check id="exec_action" type="EQU" field="action">exec</check>
        <check id="suspicious_container" type="NEQ" field="container_name">expected-container</check>
    </checklist>
</rule>
```

`parseURI` 插件返回的JSON对象包含以下结构：
- `path`: 完整路径字符串
- `pathSegments`: 路径段数组（例如：`["api", "v1", "namespaces", ...]`）
- `query`: 查询参数映射（单个值作为字符串，多个值作为数组）
- `rawQuery`: 原始查询字符串
- `scheme`, `host`, `hostname`, `port`: 如果URI中包含这些信息
- `fragment`, `user`: 如果URI中包含这些信息

##### 数据脱敏和安全处理

```xml
<root type="EXCLUDE" name="外发脱敏">
  <rule id="data_masking">
    <mask field="request.headers.authorization"/>
    <mask field="url" pattern="(?i)([?&amp;]token=)[^&amp;#\s]+">$1[REDACTED]</mask>
    <mask field="phone_number" pattern="^(\d{3})\d{4}(\d{4})$">$1****$2</mask>
    <del>raw_sensitive_data</del>
  </rule>
</root>
```

将该 Ruleset 放在发往外部系统的分支上。原始归档分支可以使用另一条路由。若原文还保存在 `raw_log`、其他字段或 CEP 的 `_sequence_events` 中，需要对这些路径单独脱敏或删除。

#### ⚠️ 告警抑制最佳实践

告警抑制插件可以防止同一告警在短时间内重复触发。

##### suppressOnce(旧版抑制插件)

**为什么需要 ruleid 参数？**

如果不使用 `ruleid` 参数，不同规则对同一key的抑制会相互影响：

```xml
<!-- 规则A：网络威胁检测 -->
<rule id="network_threat">
    <check type="PLUGIN">suppressOnce(source_ip, 300)</check>
</rule>

<!-- 规则B：登录异常检测 -->  
<rule id="login_anomaly">
    <check type="PLUGIN">suppressOnce(source_ip, 300)</check>
</rule>
```

**问题**：规则A触发后，规则B对同一IP也会被抑制！

**正确用法**：使用 `ruleid` 参数隔离不同规则：

```xml
<!-- 规则A：网络威胁检测 -->
<rule id="network_threat">
    <check type="PLUGIN">suppressOnce(source_ip, 300, "network_threat")</check>
</rule>

<!-- 规则B：登录异常检测 -->  
<rule id="login_anomaly">
    <check type="PLUGIN">suppressOnce(source_ip, 300, "login_anomaly")</check>
</rule>
```
##### suppress(新版抑制插件)

在新版本抑制插件中，时间窗口被放在了第一个参数，并同时支持通过传入字符串或整数的形式进行设置，例如：
- 字符串：5m, 1h, 24h
- 整数：300, 3600, 86400

同时，考虑到众多场景下会使用不只一个数据字段作为抑制的Key，插件在第二个参数及之后支持传入任意多个字段，这些字段在抑制时会被拼接成一个Key，从而满足上述使用需求。

值得注意的是，与旧版本插件相同，如果不希望不同规则对同一Key的抑制相互影响，需要在第二个参数及之后传入告警的唯一标识作为Key的一部分。
### 6.4 排除规则集

排除用于过滤掉不需要处理的数据（ruleset type 为 EXCLUDE）。排除的特殊行为：
- 当排除规则匹配时，数据被"不允许通过"（即被过滤掉，不再继续处理，数据将被丢弃）；
- 当所有排除规则都不匹配时，数据继续传递给后续处理。

```xml
<root type="EXCLUDE" name="security_exclude" author="security_team">
    <!-- 排除规则1：信任的IP -->
    <rule id="trusted_ips">
        <check type="INCL" field="source_ip" logic="OR" delimiter="|">
            10.0.0.1|10.0.0.2|10.0.0.3
        </check>
        <append field="excluded">true</append>
    </rule>
    
    <!-- 排除规则2：已知的良性进程 -->
    <rule id="benign_processes">
        <check type="INCL" field="process_name" logic="OR" delimiter="|">
            chrome.exe|firefox.exe|explorer.exe
        </check>
        <!-- 可以添加多个检查条件，全部满足才会被排除过滤 -->
        <check type="PLUGIN">isPrivateIP(source_ip)</check>
    </rule>
    
    <!-- 排除规则3：内部测试流量 -->
    <rule id="test_traffic">
        <check type="INCL" field="user_agent">internal-testing-bot</check>
        <check type="PLUGIN">cidrMatch(source_ip, "192.168.100.0/24")</check>
    </rule>
</root>
```

## 🚨 第七部分：实战案例集

### 7.1 案例1：APT攻击检测

完整的APT攻击检测规则集（使用内置插件和假设的自定义插件）：

```xml
<root type="DETECTION" name="apt_detection_suite" author="threat_hunting_team">
    <!-- 规则1：PowerShell Empire检测 -->
    <rule id="powershell_empire" name="PowerShell Empire C2检测">
        <!-- 灵活顺序：先enrichment再检测 -->
        <append type="PLUGIN" field="decoded_cmd">base64Decode(command_line)</append>
        
        <!-- 检查进程名 -->
        <check type="INCL" field="process_name">powershell</check>
        
        <!-- 检测Empire特征 -->
        <check type="INCL" field="decoded_cmd" logic="OR" delimiter="|">
            System.Net.WebClient|DownloadString|IEX|Invoke-Expression
        </check>
        
        <!-- 检测编码命令 -->
        <check type="INCL" field="command_line">-EncodedCommand</check>
        
        <!-- 网络连接检测 -->
       <threshold group_by="hostname" range="10m">3</threshold>
        
        <!-- 威胁情报查询 -->
        <append type="PLUGIN" field="c2_url">
            regexExtract(decoded_cmd, "https?://[^\\s]+")
        </append>
        
        <!-- 生成IoC -->
        <append field="ioc_type">powershell_empire_c2</append>
        <append type="PLUGIN" field="ioc_hash">hashSHA256(decoded_cmd)</append>
        
        <!-- 自动响应（假设有自定义插件） -->
        <plugin>isolateHost(hostname)</plugin>
        <plugin>extractAndShareIoCs(_$ORIDATA)</plugin>
    </rule>
    
    <!-- 规则2：横向移动检测 -->
    <rule id="lateral_movement" name="横向移动检测">
        <!-- 多种横向移动技术检测 -->
        <checklist condition="(wmi_exec or psexec or rdp_brute) and not internal_scan">
            <!-- WMI执行 -->
            <check id="wmi_exec" type="INCL" field="process_name">wmic.exe</check>
            <!-- PsExec -->
            <check id="psexec" type="INCL" field="service_name">PSEXESVC</check>
            <!-- RDP暴力破解 -->
            <check id="rdp_brute" type="EQU" field="event_id">4625</check>
            <!-- 排除内部扫描 -->
            <check id="internal_scan" type="PLUGIN">
                isPrivateIP(source_ip)
            </check>
</checklist>
        
        <!-- 时间窗口检测 -->
       <threshold group_by="source_ip,dest_ip" range="30m">5</threshold>
        
        <!-- 风险评分（假设有自定义插件） -->
        <append type="PLUGIN" field="risk_score">
            calculateLateralMovementRisk(ORIDATA)
        </append>
        
        <plugin>updateAttackGraph(source_ip, dest_ip)</plugin>
    </rule>
    
    <!-- 规则3：数据外泄检测 -->
    <rule id="data_exfiltration" name="数据外泄检测">
        <!-- 先检查是否为敏感数据访问 -->
        <check type="INCL" field="file_path" logic="OR" delimiter="|">
            /etc/passwd|/etc/shadow|.ssh/|.aws/credentials
        </check>

       <!-- 检查外联行为 -->
       <check type="PLUGIN">!isPrivateIP(dest_ip)</check>
       
        <!-- 异常传输检测 -->
        <threshold group_by="source_ip" range="1h" count_type="SUM" 
                   count_field="bytes_sent">1073741824</threshold>  <!-- 1GB -->
        
        <!-- DNS隧道检测（假设有自定义插件） -->
        <checklist condition="dns_tunnel_check">
            <check id="dns_tunnel_check" type="PLUGIN">
                detectDNSTunnel(dns_queries)
            </check>
        </checklist>
        
        <!-- 生成告警 -->
        <append field="alert_severity">critical</append>
        <append type="PLUGIN" field="data_classification">
            classifyData(file_path)
        </append>
        
        <plugin>blockDataTransfer(source_ip, dest_ip)</plugin>
        <plugin>triggerIncidentResponse(_$ORIDATA)</plugin>
    </rule>
</root>
```

### 7.2 案例2：金融欺诈实时检测

```xml
<root type="DETECTION" name="fraud_detection_system" author="risk_team">
    <!-- 规则1：账户接管检测 -->
    <rule id="account_takeover" name="账户接管检测">
        <!-- 实时设备指纹（假设有自定义插件） -->
        <append type="PLUGIN" field="device_fingerprint">
            generateFingerprint(user_agent, screen_resolution, timezone)
        </append>
        
        <!-- 检查设备变更（假设有自定义插件） -->
        <check type="PLUGIN">
            isNewDevice(user_id, device_fingerprint)
        </check>
        
        <!-- 地理位置异常（假设有自定义插件） -->
        <append type="PLUGIN" field="geo_distance">
            calculateGeoDistance(user_id, current_ip, last_ip)
        </append>
        <check type="MT" field="geo_distance">500</check>  <!-- 500km -->
        
        <!-- 行为模式分析（假设有自定义插件） -->
        <append type="PLUGIN" field="behavior_score">
            analyzeBehaviorPattern(user_id, recent_actions)
        </append>
        
        <!-- 交易速度检测 -->
       <threshold group_by="user_id" range="10m">5</threshold>
        
        <!-- 风险决策（假设有自定义插件） -->
        <append type="PLUGIN" field="risk_decision">
            makeRiskDecision(behavior_score, geo_distance, device_fingerprint)
        </append>
        
        <!-- 实时干预（假设有自定义插件） -->
        <plugin>requireMFA(user_id, transaction_id)</plugin>
        <plugin>notifyUser(user_id, "suspicious_activity")</plugin>
    </rule>
    
    <!-- 规则2：洗钱行为检测 -->
    <rule id="money_laundering" name="洗钱行为检测">
        <!-- 分散-聚合模式（假设有自定义插件） -->
        <checklist condition="structuring or layering or integration">
            <!-- 结构化拆分 -->
            <check id="structuring" type="PLUGIN">
                detectStructuring(user_id, transaction_history)
            </check>
            <!-- 分层处理 -->
            <check id="layering" type="PLUGIN">
                detectLayering(account_network, transaction_flow)
            </check>
            <!-- 整合阶段 -->
            <check id="integration" type="PLUGIN">
                detectIntegration(merchant_category, transaction_pattern)
            </check>
        </checklist>
        
        <!-- 关联分析（假设有自定义插件） -->
        <append type="PLUGIN" field="network_risk">
            analyzeAccountNetwork(user_id, connected_accounts)
        </append>
        
        <!-- 累计金额监控 -->
        <threshold group_by="account_cluster" range="7d" count_type="SUM"
                   count_field="amount">1000000</threshold>
        
        <!-- 合规报告（假设有自定义插件） -->
        <append type="PLUGIN" field="sar_report">
            generateSAR(_$ORIDATA)  <!-- Suspicious Activity Report -->
        </append>
        
        <plugin>freezeAccountCluster(account_cluster)</plugin>
        <plugin>notifyCompliance(sar_report)</plugin>
    </rule>
</root>
```

### 7.3 案例3：零信任安全架构

```xml
<root type="DETECTION" name="zero_trust_security" author="security_architect">
    <!-- 规则1：持续身份验证 -->
    <rule id="continuous_auth" name="持续身份验证">
        <!-- 每次请求都验证 -->
        <check type="NOTNULL" field="auth_token"></check>
        
        <!-- 验证token有效性（假设有自定义插件） -->
        <check type="PLUGIN">validateToken(auth_token)</check>
        
        <!-- 上下文感知（假设有自定义插件） -->
        <append type="PLUGIN" field="trust_score">
            calculateTrustScore(
                user_id,
                device_trust,
                network_location,
                behavior_baseline,
                time_of_access
            )
        </append>
        
        <!-- 动态权限调整 -->
        <checklist condition="low_trust or anomaly_detected">
            <check id="low_trust" type="LT" field="trust_score">0.7</check>
            <check id="anomaly_detected" type="PLUGIN">
                detectAnomaly(current_behavior, baseline_behavior)
            </check>
    </checklist>
        
        <!-- 微分段策略（假设有自定义插件） -->
        <append type="PLUGIN" field="allowed_resources">
            applyMicroSegmentation(trust_score, requested_resource)
        </append>
        
        <!-- 实时策略执行（假设有自定义插件） -->
        <plugin>enforcePolicy(user_id, allowed_resources)</plugin>
        <plugin>logZeroTrustDecision(_$ORIDATA)</plugin>
</rule>
    
    <!-- 规则2：设备信任评估 -->
    <rule id="device_trust" name="设备信任评估">
        <!-- 设备健康检查（假设有自定义插件） -->
        <append type="PLUGIN" field="device_health">
            checkDeviceHealth(device_id)
        </append>
        
        <!-- 合规性验证（假设有自定义插件） -->
        <checklist condition="patch_level and antivirus and encryption and mdm_enrolled">
            <check id="patch_level" type="PLUGIN">
                isPatchCurrent(os_version, patch_level)
            </check>
            <check id="antivirus" type="PLUGIN">
                isAntivirusActive(av_status)
            </check>
            <check id="encryption" type="PLUGIN">
                isDiskEncrypted(device_id)
            </check>
            <check id="mdm_enrolled" type="PLUGIN">
                isMDMEnrolled(device_id)
            </check>
    </checklist>
        
        <!-- 证书验证（假设有自定义插件） -->
        <check type="PLUGIN">
            validateDeviceCertificate(device_cert)
        </check>
        
        <!-- 信任评分（假设有自定义插件） -->
        <append type="PLUGIN" field="device_trust_score">
            calculateDeviceTrust(_$ORIDATA)
        </append>
        
        <!-- 访问决策（假设有自定义插件） -->
        <plugin>applyDevicePolicy(device_id, device_trust_score)</plugin>
</rule>
</root>
```

## 📖 第八部分：语法参考手册

### 8.1 规则集结构

#### 根元素 `<root>`
```xml
<root type="DETECTION|EXCLUDE" name="规则集名称" author="作者">
    <!-- 规则列表 -->
</root>
```

| 属性 | 必需 | 说明                                           | 默认值 |
|------|------|----------------------------------------------|--------|
| type | 否 | 规则集类型，DETECTION 类型为命中向后传递，EXCLUDE 为命中不向后传递 | DETECTION |
| name | 否 | 规则集名称                                        | - |
| author | 否 | 作者信息                                         | - |

#### 规则元素 `<rule>`
```xml
<rule id="唯一标识符" name="规则描述">
    <!-- 操作列表：按出现顺序执行 -->
</rule>
```

| 属性 | 必需 | 说明 |
|------|------|------|
| id | 是 | 规则唯一标识符 |
| name | 否 | 规则可读描述 |

#### 多个规则的关系

当一个规则集包含多个 `<rule>` 元素时，它们具有 **OR关系**：

**核心概念：**
- **独立评估**：每个规则都独立地对输入数据进行评估；
- **OR逻辑**：如果任何一个规则匹配，就会生成一条数据记录并向下游传递；
- **多重匹配**：多个规则可以匹配同一条数据，生成多条记录；
- **无顺序依赖**：规则之间不依赖彼此的处理结果。

**执行流程：**
- **并行评估**：规则集中的所有规则都对相同的输入数据进行评估；
- **匹配检测**：每个匹配的规则都会生成一条独立的数据记录；
- **数据生成**：每个匹配的规则都会创建自己的输出，包含特定的数据增强；
- **下游流动**：所有生成的记录都会传递给数据流中的下一个组件。

**示例：**
```xml
<root type="DETECTION" name="多规则示例">
    <!-- 规则1：检测管理员登录 -->
    <rule id="admin_login">
        <check type="EQU" field="username">admin</check>
        <append field="alert_type">admin_login</append>
        <append field="severity">high</append>
    </rule>
    
    <!-- 规则2：检测登录失败 -->
    <rule id="failed_login">
        <check type="EQU" field="result">failure</check>
        <append field="alert_type">failed_login</append>
        <append field="severity">medium</append>
    </rule>
    
    <!-- 规则3：检测异常时间访问 -->
    <rule id="unusual_time">
        <check type="MT" field="hour">22</check>
        <append field="alert_type">unusual_time</append>
        <append field="severity">low</append>
    </rule>
</root>
```

**输入数据：**
```json
{"username": "admin", "result": "success", "hour": 23}
```

**输出：**
- 规则1匹配 → 生成：`{"username": "admin", "result": "success", "hour": 23, "alert_type": "admin_login", "severity": "high"}`
- 规则3匹配 → 生成：`{"username": "admin", "result": "success", "hour": 23, "alert_type": "unusual_time", "severity": "low"}`

**关键要点：**
- **独立处理**：每个规则都独立处理原始输入数据；
- **多重输出**：一条输入可以生成多条输出记录；
- **无数据共享**：规则之间无法共享数据修改；
- **性能**：所有规则都会被评估，因此规则顺序不影响性能。

### 8.2 检查操作

#### 独立检查 `<check>`
```xml
<check type="类型" field="字段名" logic="OR|AND" delimiter="分隔符">
    值
</check>
```

| 属性 | 必需 | 说明 | 适用场景 |
|------|------|------|----------|
| type | 是 | 检查类型 | 所有 |
| field | 条件 | 字段名（PLUGIN类型可选） | 非PLUGIN类型必需 |
| logic | 否 | 多值逻辑 | 使用分隔符时 |
| delimiter | 条件 | 值分隔符 | 使用logic时必需 |
| id | 条件 | 节点标识符 | 在checklist中使用condition时必需 |

#### 检查列表 `<checklist>`
```xml
<checklist condition="逻辑表达式">
    <check id="a" ...>...</check>
    <check id="b" ...>...</check>
</checklist>
```

| 属性 | 必需 | 说明 |
|------|------|------|
| condition | 否 | 逻辑表达式（如：`a and (b or c)`） |

### 8.3 检查类型完整列表

#### 字符串匹配类
| 类型 | 说明 | 大小写 | 示例 |
|------|------|--------|------|
| EQU | 完全相等 | 不敏感 | `<check type="EQU" field="status">active</check>` |
| NEQ | 完全不等 | 不敏感 | `<check type="NEQ" field="status">inactive</check>` |
| INCL | 包含子串 | 敏感 | `<check type="INCL" field="message">error</check>` |
| NI | 不包含子串 | 敏感 | `<check type="NI" field="message">success</check>` |
| START | 开头匹配 | 敏感 | `<check type="START" field="path">/admin</check>` |
| END | 结尾匹配 | 敏感 | `<check type="END" field="file">.exe</check>` |
| NSTART | 开头不匹配 | 敏感 | `<check type="NSTART" field="path">/public</check>` |
| NEND | 结尾不匹配 | 敏感 | `<check type="NEND" field="file">.txt</check>` |

#### 大小写忽略类
| 类型 | 说明 | 示例 |
|------|------|------|
| NCS_EQU | 忽略大小写相等 | `<check type="NCS_EQU" field="protocol">HTTP</check>` |
| NCS_NEQ | 忽略大小写不等 | `<check type="NCS_NEQ" field="method">get</check>` |
| NCS_INCL | 忽略大小写包含 | `<check type="NCS_INCL" field="header">Content-Type</check>` |
| NCS_NI | 忽略大小写不包含 | `<check type="NCS_NI" field="useragent">bot</check>` |
| NCS_START | 忽略大小写开头 | `<check type="NCS_START" field="domain">WWW.</check>` |
| NCS_END | 忽略大小写结尾 | `<check type="NCS_END" field="email">.COM</check>` |
| NCS_NSTART | 忽略大小写开头不匹配 | `<check type="NCS_NSTART" field="url">HTTP://</check>` |
| NCS_NEND | 忽略大小写结尾不匹配 | `<check type="NCS_NEND" field="filename">.EXE</check>` |

#### 数值比较类
| 类型 | 说明 | 示例 |
|------|------|------|
| MT | 大于 | `<check type="MT" field="score">80</check>` |
| LT | 小于 | `<check type="LT" field="age">18</check>` |

#### 空值检查类
| 类型 | 说明 | 示例 |
|------|------|------|
| ISNULL | 字段为空 | `<check type="ISNULL" field="optional_field"></check>` |
| NOTNULL | 字段非空 | `<check type="NOTNULL" field="required_field"></check>` |

#### 高级匹配类
| 类型 | 说明 | 示例 |
|------|------|------|
| REGEX | 正则表达式 | `<check type="REGEX" field="ip">^\d+\.\d+\.\d+\.\d+$</check>` |
| PLUGIN | 插件函数（支持 `!` 取反） | `<check type="PLUGIN">isValidEmail(email)</check>` |

### 8.4 频率检测

#### 阈值检测 `<threshold>`
```xml
<threshold group_by="字段1,字段2" range="时间范围"
           count_type="SUM|CLASSIFY" count_field="统计字段" local_cache="true|false">阈值</threshold>
```

| 属性 | 必需 | 说明 | 示例 |
|------|------|------|------|
| group_by | 是 | 分组字段 | `source_ip,user_id` |
| range | 是 | 时间范围 | `5m`, `1h`, `24h` |
| value | 是 | 阈值 | `10` |
| count_type | 否 | 计数类型 | 默认：计数，`SUM`：求和，`CLASSIFY`：去重计数 |
| count_field | 条件 | 统计字段 | 使用SUM/CLASSIFY时必需 |
| local_cache | 否 | 使用本地缓存 | `true` 或 `false` |

### 8.5 数据处理操作

#### 字段追加 `<append>`
```xml
<append field="字段名" type="PLUGIN">值或插件调用</append>
```

| 属性 | 必需 | 说明 |
|------|------|------|
| field | 是 | 要添加的字段名 |
| type | 否 | 追加类型（`PLUGIN`表示插件调用） |

#### 字段删除 `<del>`
```xml
<del>字段1,字段2,字段3</del>
```

#### 插件执行 `<plugin>`
```xml
<plugin>插件函数(参数1, 参数2)</plugin>
```

#### 字段修改 `<modify>`
```xml
<modify field="字段名">值</modify>
```

- 用于更新已有字段，或替换整条记录。
- 通过可选的 `type` 属性支持两种模式：
  - 空（字面量赋值，默认）：将标签体文本赋值给 `field`
  - `PLUGIN`：执行插件并使用其返回值设置`field`或者替换整条记录(当field未指定时)。

语法（PLUGIN 模式）：
```xml
<!-- 将插件返回值赋给某个字段 -->
<modify type="PLUGIN" field="risk_score">calculateRisk(amount, user.daily_limit)</modify>

<!-- 用插件返回的整对象替换当前记录 -->
<modify type="PLUGIN">transformRecord(_$ORIDATA)</modify>
```

#### 字段掩码 `<mask>`

`<mask>` 直接写在 `<rule>` 下，按 XML 顺序覆盖当前输出事件中的已有字段。`field` 为必填对象路径，嵌套字段用点分隔，字段名里的字面点写作 `\.`。标签正文是替换文本，省略或留空时使用 `[REDACTED]`。

- 省略 `pattern` 时覆盖整个值。提供 `pattern` 时使用 Go 的 RE2 正则替换字符串里的所有匹配，支持 `$1` 和 `${name}` 捕获组。正则在发布前校验。
- 缺失字段和 `null` 保持原样。使用 `pattern` 时，未匹配的字符串保持原样，非字符串值整体替换为 `[REDACTED]`。若嵌套路径中途遇到字符串、数组等非对象值，则整体覆盖该值。
- `EXCLUDE` 中包含 `<mask>` 且没有检查条件的规则会处理并放行事件。掩码结果会供同一 Ruleset 的后续规则使用。带条件的 `EXCLUDE` 规则仍然在条件全部通过时丢弃事件。

### 8.6 字段访问语法

#### 基本访问
- **直接字段**：`field_name`
- **嵌套字段**：`parent.child.grandchild`
- **数组索引**：`array.#0.field`（访问第一个元素）

#### 动态引用（_$前缀）
- **字段引用**：`_$field_name`
- **嵌套引用**：`_$parent.child.field`
- **原始数据**：`_$ORIDATA`
- **数组索引**：`_$array.#0.field`（访问第一个元素）

#### 示例对比
```xml
<!-- 静态值 -->
<check type="EQU" field="status">active</check>

<!-- 动态值 -->
<check type="EQU" field="status">_$expected_status</check>

<!-- 嵌套字段 -->
<check type="EQU" field="user.profile.role">admin</check>

<!-- 动态嵌套 -->
<check type="EQU" field="current_level">_$config.min_level</check>
```

### 8.7 性能优化建议

#### 操作顺序优化
```xml
<!-- 推荐：高性能操作在前 -->
<rule id="optimized">
    <check type="NOTNULL" field="required"></check>     <!-- 最快 -->
    <check type="EQU" field="type">target</check>       <!-- 快 -->
    <check type="INCL" field="message">keyword</check>  <!-- 中等 -->
    <check type="REGEX" field="data">pattern</check>    <!-- 慢 -->
    <check type="PLUGIN">complex_check()</check>        <!-- 最慢 -->
</rule>
```

#### 阈值配置优化
```xml
<!-- 使用本地缓存提升性能 -->
<threshold group_by="user_id" range="5m" local_cache="true">10</threshold>

<!-- 避免过大的时间窗口 -->
<threshold group_by="ip" range="1h">1000</threshold>  <!-- 不要超过24h -->
```

### 8.8 常见错误和解决方案

#### XML语法错误
```xml
<!-- 错误：特殊字符未转义 -->
<check type="INCL" field="xml"><tag>value</tag></check>

<!-- 正确：使用CDATA -->
<check type="INCL" field="xml"><![CDATA[<tag>value</tag>]]></check>
```

#### 逻辑错误
```xml
<!-- 错误：condition中引用不存在的id -->
<checklist condition="a and b">
    <check type="EQU" field="status">active</check>  <!-- 缺少id -->
</checklist>

<!-- 正确 -->
<checklist condition="a and b">
    <check id="a" type="EQU" field="status">active</check>
    <check id="b" type="NOTNULL" field="user"></check>
</checklist>
```

#### 性能问题
```xml
<!-- 问题：在大量数据上直接使用插件 -->
<rule id="slow">
    <check type="PLUGIN">expensive_check(_$ORIDATA)</check>
</rule>

<!-- 优化：先过滤后处理 -->
<rule id="fast">
    <check type="EQU" field="type">target</check>
    <check type="PLUGIN">expensive_check(_$ORIDATA)</check>
</rule>
```

### 8.9 调试技巧

#### 1. 使用append跟踪执行流程
```xml
<rule id="debug_flow">
    <append field="_debug_step1">check started</append>
    <check type="EQU" field="type">target</check>
    
    <append field="_debug_step2">check passed</append>
    <threshold group_by="user" range="5m" value="10"/>
    
    <append field="_debug_step3">threshold passed</append>
    <!-- 最终数据会包含所有debug字段，显示执行流程 -->
</rule>
```

#### 2. 测试单个规则
创建只包含待测试规则的规则集：
```xml
<root type="DETECTION" name="test_single_rule">
    <rule id="test_rule">
        <!-- 你的测试规则 -->
    </rule>
</root>
```

#### 3. 验证字段访问
使用append验证字段是否正确获取：
```xml
<rule id="verify_fields">
    <append field="debug_nested">_$user.profile.settings.theme</append>
    <append field="debug_array">_$items.0.name</append>
    <!-- 检查输出中的debug字段值 -->
</rule>
```

### 8.10 迭代器 `<iterator>`

#### 基本语法
```xml
<iterator type="ANY|ALL" field="数组字段路径" variable="迭代变量名">
    <!-- 内部可包含：check / threshold / checklist -->
    ...
</iterator>
```

#### 属性
| 属性 | 必需 | 说明 |
|------|------|------|
| type | 是 | 迭代判定方式：`ANY` 任意一个元素匹配即通过；`ALL` 所有元素匹配才通过 |
| field | 是 | 要迭代的数组字段路径，支持原生数组或 JSON 字符串数组 |
| variable | 是 | 迭代变量名；以字母或下划线开头，只能包含字母、数字、下划线；不可与内部前缀或保留名（如 `_$`、`ORIDATA`）冲突 |

#### 迭代上下文与字段访问
- 在迭代体内，默认上下文仅包含 `{variable: 当前元素}`；
- 在子节点（`<check>`/`<threshold>`/`<checklist>`）中通过迭代变量访问当前元素：
  - 当前元素为对象：`proc.name`、`item.value`
  - 当前元素为标量（如字符串）：直接使用变量名：`_ip`

#### 数据类型支持
- `[]interface{}`、`[]string`、`[]map[string]interface{}`
- 字符串类型但内容为 JSON 数组（自动解析）

#### 结果判定
- `ANY`：找到任意一个元素使内部检查整体通过 → 返回 true；
- `ALL`：全部元素都通过内部检查 → 返回 true；否则返回 false。

#### 示例
```xml
<iterator type="ANY" field="ips" variable="_ip">
    <check type="PLUGIN">!isPrivateIP(_ip)</check>
</iterator>
```

## 第九部分：自定义插件开发

### 9.1 插件分类

#### 按运行方式分类
- **本地插件（Local Plugin）**：编译到程序中的内置插件，性能最高
- **Yaegi插件（Yaegi Plugin）**：使用Yaegi解释器运行的动态插件，**支持有状态和init函数**

#### 按返回类型分类
- **检查类插件（Check Node Plugin）**：返回 `(bool, error)`，用于 `<check type="PLUGIN">`、`<append type="PLUGIN">` 和 `<plugin>` 中
- **数据处理插件（Other Plugin）**：返回 `(interface{}, bool, error)`，用于 `<append type="PLUGIN">` 和 `<plugin>` 中，如果第二个参数返回false，那么将不会执行 Append 动作

### 9.2 插件语法

#### 基本语法
```xml
<!-- 检查类插件 -->
<check type="PLUGIN">pluginName(param1, param2, ...)</check>

<!-- 数据处理插件 -->
<append type="PLUGIN" field="field_name">pluginName(param1, param2, ...)</append>

<!-- 执行操作插件 -->
<plugin>pluginName(param1, param2, ...)</plugin>
```

#### 参数类型
- **字符串**：`"value"` 或 `'value'`
- **数字**：`123` 或 `123.45`
- **布尔值**：`true` 或 `false`
- **字段引用**：`field_name` 或 `parent.child.field`
- **原始数据**：`_$ORIDATA`（唯一需要_$前缀的）

#### 否定语法
检查类插件支持否定前缀：
```xml
<check type="PLUGIN">!isPrivateIP(source_ip)</check>
```

### 9.3 插件函数签名

#### 检查类插件
```go
package plugin

import (
    "errors"
    "fmt"
)

// Eval 函数必须返回 (bool, error)
func Eval(args ...interface{}) (bool, error) {
    if len(args) == 0 {
        return false, errors.New("plugin requires at least one argument")
    }
    
    // 参数处理
    data := args[0]
    
    // 插件逻辑
    if someCondition {
        return true, nil
    }
    
    return false, nil
}
```

#### 数据处理插件
```go
package plugin

import (
    "errors"
    "fmt"
)

// Eval 函数必须返回 (interface{}, bool, error)
func Eval(args ...interface{}) (interface{}, bool, error) {
    if len(args) == 0 {
        return nil, false, errors.New("plugin requires at least one argument")
    }
    
    // 参数处理
    input := args[0]
    
    // 数据处理逻辑
    result := processData(input)
    
    return result, true, nil
}
```

### 9.4 Yaegi插件的有状态特性

HUB 使用 Yaegi v2。加载时需要可写的临时目录。校验不会执行全局变量初始化或 `init()`，手动测试会执行两者，也可能写入 Redis 或调用外部服务。升级前请查看[迁移说明与性能对比](yaegi-v2-migration.md)。

插件可通过 `flag.Lookup("config_root")` 读取 HUB 启动时指定的配置目录。每个插件使用独立副本，修改该参数不会影响 HUB 或其他插件。

#### 状态保持机制
```go
// Yaegi插件支持全局变量和init函数
var (
    cache = make(map[string]interface{})
    cacheMutex sync.RWMutex
    lastUpdate time.Time
)

// init函数在插件加载时执行
func init() {
    // 初始化缓存
    refreshCache()
}

// 有状态的Eval函数
func Eval(key string) (interface{}, bool, error) {
    cacheMutex.RLock()
    if value, exists := cache[key]; exists {
        cacheMutex.RUnlock()
        return value, true, nil
    }
    cacheMutex.RUnlock()
    
    // 计算并缓存结果
    result := computeResult(key)
    cacheMutex.Lock()
    cache[key] = result
    cacheMutex.Unlock()
    
    return result, true, nil
}
```

### 9.5 Yaegi 插件 Hub Redis API

Yaegi 自定义插件可以通过受控 API 使用 HUB 已初始化的 Redis 连接。插件不能直接 import `AgentSmith-HUB/common` 或第三方 Redis 客户端；如需 Redis，请使用下面的内置 import：

```go
import hubredis "AgentSmith-HUB/pluginapi/redis"
```

所有 Redis key 都会自动加上插件命名空间前缀：

```text
plugin:<插件名>:<key>
```

例如插件 `riskCache` 调用 `hubredis.Set("user:alice", "high", 3600)`，实际写入的 Redis key 是 `plugin:riskCache:user:alice`。插件传入空 key 会返回错误。

#### 可用函数

| 函数 | 说明 |
|------|------|
| `Get(key string) (string, error)` | 读取字符串值 |
| `Set(key string, value interface{}, expiration int) (string, error)` | 写入字符串值，`expiration` 单位为秒，`0` 表示不过期 |
| `SetNX(key string, value interface{}, expiration int) (bool, error)` | key 不存在时写入，常用于去重、抑制、轻量锁 |
| `Incr(key string) (int64, error)` | 将计数器加 1 |
| `IncrBy(key string, value int64) (int64, error)` | 将计数器增加指定值 |
| `Del(key string) error` | 删除 key |
| `Expire(key string, expiration int) error` | 设置过期时间，单位为秒 |
| `HSet(key, field string, value interface{}) error` | 写入 Hash 字段 |
| `HGet(key, field string) (string, error)` | 读取 Hash 字段 |
| `HGetAll(key string) (map[string]string, error)` | 读取整个 Hash |
| `HDel(key, field string) error` | 删除 Hash 字段 |
| `LPush(key string, value interface{}, maxLen int64) error` | 写入 List 头部；`maxLen > 0` 时自动保留指定长度 |
| `LRange(key string, start, stop int64) ([]string, error)` | 读取 List 范围 |
| `SAdd(key string, member interface{}) (int64, error)` | 添加 Set 成员 |
| `SRem(key string, member interface{}) (int64, error)` | 删除 Set 成员 |
| `SMembers(key string) ([]string, error)` | 读取全部 Set 成员 |
| `ZAdd(key string, score float64, member interface{}) (int64, error)` | 添加 Sorted Set 成员 |
| `ZRevRange(key string, start, stop int64) ([]string, error)` | 按 score 倒序读取 Sorted Set |
| `ZRemRangeByRank(key string, start, stop int64) (int64, error)` | 按排名范围删除 Sorted Set 成员 |
| `ZRemRangeByScore(key string, min, max string) (int64, error)` | 按 score 范围删除 Sorted Set 成员 |

#### 示例：跨节点去重

```go
package plugin

import (
    "fmt"
    hubredis "AgentSmith-HUB/pluginapi/redis"
)

func Eval(args ...interface{}) (bool, error) {
    if len(args) < 2 {
        return false, fmt.Errorf("requires key and ttl seconds")
    }

    key := fmt.Sprintf("%v", args[0])
    ttl, ok := args[1].(int)
    if !ok {
        return false, fmt.Errorf("ttl must be int seconds")
    }

    // true 表示第一次出现；false 表示 TTL 窗口内已出现过
    return hubredis.SetNX(key, 1, ttl)
}
```

#### 边界

为了避免自定义插件扫描或修改 HUB 全局状态，`Keys`、`Eval`、Pub/Sub、Pipeline 和底层 Redis client 不对 Yaegi 插件开放。如果确实需要新的 Redis 操作，应优先在 `hubredis` 中增加受命名空间保护的窄函数。

### 9.6 插件限制
- 只能使用Go标准库，不能使用第三方包；
- 允许额外 import `AgentSmith-HUB/pluginapi/redis` 使用受控 Redis API；
- 必须定义名为`Eval`的函数，package 必须为 plugin；
- 函数返回值必须严格匹配要求。

### 9.7 示例插件：飞书紧急告警（pushUrentAlertByLark）

`config/plugin/pushUrentAlertByLark.go` 是一个随 HUB 一同提供的参考插件，用于将告警事件通过**飞书互动卡片**推送到指定群组，并在工作时间之外触发**电话紧急告警**。

#### 功能特性

- **互动卡片消息**：当 `args[0]` 为 `map[string]interface{}` 时，自动构建富文本互动卡片（`msg_type: interactive`）；当 `args[0]` 为字符串时，回退到纯文本消息，向前兼容。
- **卡片颜色**：根据 `harm_level` 字段自动映射 Header 颜色（`critical` → 红色，`high/medium` → 橙色，`low/basic` → 黄色，其余 → 蓝色）。
- **字段优先级**：危害级别、告警级别、时间、主机、进程、命令行等关键字段优先展示；剩余字段按字母序追加；`alert_detail` 固定在底部独立区块。
- **空值过滤**：值为空字符串、`"-"`、`"-5"`、`"null"` 的字段自动跳过，保持卡片整洁。
- **电话告警静默窗口**：`phonetimeleft` 到 `phonetimeright` 时段内不发起电话告警（服务器时区固定为 CST/UTC+8，避免时区错误）；时间窗口外依次发送两次电话告警（间隔 10 秒）。
- **错误捕获**：消息推送失败和电话告警失败均返回详细错误信息（含飞书 API 的 `code` 和 `msg`），便于定位问题。

#### 插件参数

| 参数位置 | 类型 | 说明 |
|---------|------|------|
| `args[0]` | `map[string]interface{}` 或 `string` | 告警数据（map 生成互动卡片，string 生成文本消息） |
| `args[1]` | `string` | 飞书应用的 `app_id` |
| `args[2]` | `string` | 飞书应用的 `app_secret` |
| `args[3]` | `string` | 目标群组的 `chat_id`（`receive_id_type=chat_id`） |
| `args[4]` | `int` | 电话静默窗口开始小时（含，CST），如 `9` 表示 09:00 |
| `args[5]` | `int` | 电话静默窗口结束小时（不含，CST），如 `18` 表示 18:00 |
| `args[6]` | `string` | 被叫用户的飞书 `open_id` |

#### 在 Ruleset 中使用

```xml
<rule id="lark_urgent_alert" name="飞书紧急告警">
    <!-- 仅对高危告警触发 -->
    <check type="INCL" field="harm_level" logic="OR" delimiter="|">critical|high</check>

    <!-- 告警抑制：同一主机同类告警 5 分钟内只推送一次 -->
    <check type="PLUGIN">suppress("5m", "lark_urgent", hostname, rule_name)</check>

    <!-- 推送飞书卡片 + 电话告警（09:00–18:00 静默，不打电话） -->
    <plugin>pushUrentAlertByLark(_$ORIDATA, "cli_xxx", "your_app_secret", "oc_xxx", 9, 18, "ou_xxx")</plugin>
</rule>
```

#### 卡片效果示例

```
┌──────────────────────────────────────────┐
│ 🚨 敏感文件读取告警                  🟠  │
├──────────────────────────────────────────┤
│ 危害级别:   medium                       │
│ 告警级别:   high                         │
│ 数据类型:   PROCESS                      │
│ 时间:       1712650000                   │
│ 主机:       prod-node-01                 │
│ 用户:       root                         │
│ 进程:       cat                          │
│ 命令行:     cat /etc/shadow              │
│ PID:        12345                        │
│ 规则:       sensitive_file_read          │
├──────────────────────────────────────────┤
│ 告警详情                                 │
│ /etc/shadow 被非授权进程访问             │
└──────────────────────────────────────────┘
```

## 总结

记住核心理念：**按需组合，灵活编排**。根据你的具体需求，自由组合各种操作，创建最适合的规则。

祝你使用愉快！🚀
