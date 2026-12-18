# 🛡️ AgentSmith-HUB Complete Guide

AgentSmith-HUB Rules Engine is a powerful real-time data processing engine that can:
- 🔍 **Real-time Detection**: Identify threats and anomalies from data streams
- 🔄 **Data Transformation**: Process and enrich data
- 📊 **Statistical Analysis**: Perform threshold detection and frequency analysis
- 📖 **Plugin Support**: Support custom plugins
- 🚨 **Automatic Response**: Trigger alerts and automated operations

### Core Philosophy: Flexible Execution Order

The rules engine adopts a **flexible execution order**, where operations are executed according to their appearance order in XML, allowing you to freely combine various operations based on specific requirements.

## 📋 Part 1: Core Component Syntax

### 1.1 INPUT Syntax Description

INPUT defines data input sources and supports multiple data source types.

#### Supported Data Source Types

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
  compression: "snappy"  # Optional: none, snappy, gzip
  balancer: "RangeAndCooperativeSticky" # Optional: Consumer balancer strategy (see balancer options below)
  # SASL Authentication (optional)
  sasl:
    enable: true
    mechanism: "plain"
    username: "your_username"
    password: "your_password"
  # TLS Configuration (optional)
  tls:
    enable: true
    ca_file: "/path/to/ca.pem"
    cert_file: "/path/to/cert.pem"
    key_file: "/path/to/key.pem"
```

Consumers resume from the group's committed offset when available. With no commit, `offset_reset` defaults to `earliest`, which reads from the first available record. Use `latest` for new records only. For compatibility, `none` behaves like `earliest`.

Deleting and recreating a topic under the same name can cause `UNKNOWN_TOPIC_ID` on clusters that support topic IDs. Verify the new topic and group offsets, then restart the affected project to reconnect. Check the output logs for failed records that may need replay.

###### Kafka Consumer Balancer Options

The `balancer` field configures how partitions are assigned to consumers in a consumer group. This is an advanced configuration that affects performance and partition movement during rebalancing:

- **`RangeAndCooperativeSticky`** (Recommended): Combines Range and CooperativeSticky balancers. Provides balanced partition distribution with minimal disruption during rebalancing. Best for most use cases.

- **`RangeAndRoundRobin`**: Combines Range and RoundRobin balancers. Good for even distribution but may cause more partition movement during rebalancing.

- **`StickyAndCooperativeSticky`**: Combines Sticky and CooperativeSticky balancers. Minimizes partition reassignments while supporting cooperative rebalancing.

- **`RoundRobinAndCooperativeSticky`**: Combines RoundRobin and CooperativeSticky balancers. Even distribution with cooperative rebalancing support.

- **`CooperativeSticky`**: Uses only cooperative sticky balancer. Minimal partition movement during rebalancing, but requires all consumers to support cooperative rebalancing.

- **`Sticky`**: Uses traditional sticky balancer. Minimizes partition reassignments but uses stop-the-world rebalancing.

- **`Range`**: Uses range balancer. Assigns contiguous partition ranges but may result in uneven distribution.

- **`RoundRobin`**: Uses round-robin balancer. Distributes partitions evenly but may cause unnecessary partition movement.

**When to configure**: Only modify this setting if you experience issues with partition rebalancing performance or have specific requirements for partition assignment strategy. The default behavior (when omitted) uses Kafka's standard balancer selection.

##### Alibaba Cloud SLS 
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
  cursor_position: "end"  # begin, end, or specific timestamp
  cursor_start_time: 1640995200000  # Unix timestamp (milliseconds)
  query: "* | where attack_type_name != 'null'"  # Optional query filter conditions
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

#### Grok Pattern Support

INPUT components support Grok pattern parsing for log data. If `grok_pattern` is configured, the input will parse the field specified by `grok_field`; if `grok_field` is not set, the `message` field will be parsed by default. If `grok_pattern` is not configured, data will be treated as JSON by default.

##### Grok Pattern Configuration
```yaml
type: kafka
kafka:
  brokers:
    - "localhost:9092"
  topic: "log-topic"
  group: "grok-test-group"
  offset_reset: "earliest"

# Grok pattern for parsing log data
grok_pattern: "%{COMBINEDAPACHELOG}"
grok_field: content  # Optional: which field to parse; defaults to "message" if unset
```

##### Common Grok Patterns

**Predefined Patterns:**
- `%{COMBINEDAPACHELOG}` - Apache combined log format
- `%{IP:client} %{WORD:method} %{URIPATHPARAM:request} %{NUMBER:bytes} %{NUMBER:duration}` - Simple HTTP log format
- `%{TIMESTAMP_ISO8601:timestamp} %{LOGLEVEL:level} %{GREEDYDATA:message}` - Standard log format with ISO8601 timestamp

**Custom Regex Patterns:**
```yaml
# Custom timestamp format
grok_pattern: "(?<timestamp>\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}Z) (?<client_ip>\\d+\\.\\d+\\.\\d+\\.\\d+) (?<method>GET|POST|PUT|DELETE) (?<path>/[a-zA-Z0-9/_-]*)"

# Custom log format
grok_pattern: "(?<timestamp>\\d{4}-\\d{2}-\\d{2} \\d{2}:\\d{2}:\\d{2}) (?<level>\\w+) (?<message>.*)"
```

**Data Flow:**
```
Input Data (map[string]interface{})
↓
Check if grok_pattern is configured
↓
If configured: Parse target field (grok_field if set, otherwise message) and merge results into original data
If not configured: Keep original data unchanged
↓
Pass to downstream (JSON format)
```

### 1.2 OUTPUT Syntax Description

OUTPUT defines the output target for data processing results.

#### Supported Output Types

##### Print Output (Console Print)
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
  key: "user_id"  # Optional: specify message key field
  compression: "snappy"  # Optional: none, snappy, gzip
  idempotent: true  # Optional: Enable idempotent producer (see idempotent options below)
  # SASL Authentication (optional)
  sasl:
    enable: true
    mechanism: "plain"
    username: "your_username"
    password: "your_password"
  # TLS Configuration (optional)
  tls:
    enable: true
    ca_file: "/path/to/ca.pem"
    cert_file: "/path/to/cert.pem"
    key_file: "/path/to/key.pem"
```

###### Kafka Producer Idempotent Configuration

The `idempotent` field controls whether the Kafka producer uses idempotent writes to prevent message duplication:

- **`true`** (Default, Recommended): Enables idempotent producer. Guarantees exactly-once delivery semantics and prevents duplicate messages even during network failures or retries. This is the safest option for most use cases.

- **`false`**: Disables idempotent producer. Use this setting only when:
  - Your Kafka cluster lacks the required ACLs (IdempotentWrite permission) and you cannot update them
  - You're using an older Kafka version that doesn't support idempotent producers
  - You have specific requirements that conflict with idempotent behavior

**When to configure**: Only set this to `false` if you encounter ACL permission errors related to IdempotentWrite or have specific compatibility requirements. The default `true` value provides better data consistency guarantees.

##### Elasticsearch 
```yaml
type: elasticsearch
elasticsearch:
  hosts:
    - "http://localhost:9200"
    - "https://localhost:9201"
  index: "security-events-{YYYY.MM.DD}"  # Supports time patterns
  # Elasticsearch server version: v7, v8, v9 (optional, default: auto-detect → fallback v8)
  # version: "v9"
  batch_size: 1000  # Batch write size
  flush_dur: "5s"   # Flush interval
  # Authentication configuration (optional)
  auth:
    type: basic  # basic, api_key, bearer
    username: "elastic"
    password: "password"
    # Or use API Key
    # api_key: "your-api-key"
    # Or use Bearer Token
    # token: "your-bearer-token"
```

**Elasticsearch version selection (v7/v8/v9):**
- If `version` is omitted, AgentSmith HUB will try to auto-detect the cluster major version from the root endpoint and choose the matching client (v7/v8/v9).
- If detection fails (e.g., behind a proxy), it falls back to the v8 client.
- You can set `version: "v7" | "v8" | "v9"` explicitly when you want strict control (mixed environments, compatibility constraints, etc.).

**Supported Time Patterns for Index Names:**
- `{YYYY}` - Full year (e.g., 2024)
- `{YY}` - Short year (e.g., 24)
- `{MM}` - Month (e.g., 01-12)
- `{DD}` - Day (e.g., 01-31)
- `{HH}` - Hour (e.g., 00-23)
- `{mm}` - Minute (e.g., 00-59)
- `{ss}` - Second (e.g., 00-59)
- `{YYYY.MM.DD}` - Date with dots (e.g., 2024.01.15)
- `{YYYY-MM-DD}` - Date with dashes (e.g., 2024-01-15)
- `{YYYY/MM/DD}` - Date with slashes (e.g., 2024/01/15)
- `{YYYY_MM_DD}` - Date with underscores (e.g., 2024_01_15)
- `{YYYY.MM}` - Year and month with dots (e.g., 2024.01)
- `{YYYY-MM}` - Year and month with dashes (e.g., 2024-01)
- `{YYYY/MM}` - Year and month with slashes (e.g., 2024/01)
- `{YYYY_MM}` - Year and month with underscores (e.g., 2024_01)

**Examples:**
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
  batch_size: 1000  # Batch insert size (default: 1000)
  flush_dur: "3s"   # Flush interval (default: 3s)
  # Authentication (optional)
  auth:
    username: "default"
    password: "password"
  # TLS Configuration (optional)
  tls:
    enable: true
    insecure_skip_verify: false
    ca_file: "/path/to/ca.pem"
    cert_file: "/path/to/client-cert.pem"
    key_file: "/path/to/client-key.pem"
```

**Notes:**
- Uses ClickHouse HTTP interface for data ingestion (default port: 8123, HTTPS: 8443)
- Data is inserted in `JSONEachRow` format — ClickHouse handles type coercion automatically
- Supports multiple hosts for load balancing (round-robin)
- The target table must be created in ClickHouse beforehand
- For HTTPS, use `https://` prefix in hosts and enable TLS configuration

### 1.3 PROJECT Syntax Description

PROJECT defines the overall configuration of a project using simple arrow syntax to describe data flow.

#### Basic Syntax
```yaml
content: |
  INPUT.input_component_name -> RULESET.ruleset_name
  RULESET.ruleset_name -> OUTPUT.output_component_name
```

#### Project Configuration Example

```yaml
content: |
  INPUT.kafka -> RULESET.security_rules
  RULESET.security_rules -> OUTPUT.elasticsearch
```

#### Complex Data Flow Example

```yaml
content: |
  # Main data flow
  INPUT.kafka -> RULESET.exclude
  RULESET.exclude -> RULESET.threat_detection
  RULESET.threat_detection -> RULESET.compliance_check
  RULESET.compliance_check -> OUTPUT.elasticsearch
  
  # Alert flow
  RULESET.threat_detection -> OUTPUT.alert_kafka
  
  # Log flow
  RULESET.compliance_check -> OUTPUT.print
```

#### Data Flow Rules Description

**Basic Rules**:
- Use `->` arrows to indicate data flow direction
- Component reference format: `type.component_name`
- Supported types: `INPUT`, `RULESET`, `AGENT`, `OUTPUT`
- One data flow definition per line
- Support comments (starting with `#`)

**Data Flow Characteristics**:
- Data flows in the direction of arrows
- One component can have multiple downstream components
- Support branching and merging
- Exclude rulesets are usually placed at the front

**Real Project Example**:

```yaml
content: |
  # Network Security Monitoring Project
  # Data flows from Kafka, goes through multi-layer rule processing, and finally outputs to different targets
  
  INPUT.security_kafka -> RULESET.exclude
  RULESET.exclude -> RULESET.threat_detection
  RULESET.threat_detection -> RULESET.behavior_analysis
  RULESET.behavior_analysis -> OUTPUT.security_es
  
  # High-threat events alert separately
  RULESET.threat_detection -> OUTPUT.alert_kafka
  
  # Debug information printing
  RULESET.behavior_analysis -> OUTPUT.debug_print
```

### 1.4 AGENT Syntax Description

AGENT is an LLM-powered processing component in the data pipeline. Each message is processed **one at a time**: the agent sends the event to the LLM (with optional tools/skills), parses the LLM output, merges it into the event under a single `llm` map keyed by agent id, and forwards the result downstream. Agent features (sidebar, dashboard, tests) are only available when the HUB has LLM API configured.

#### Configuration

```yaml
model: gpt-6-luna                  # LLM model name (OpenAI-compatible)
max_tokens: 256                    # Max tokens per LLM response (keep small if output is only a few fields)
token_limit_param: auto            # max_tokens | max_completion_tokens | auto

system_prompt: |                   # System prompt sent to the LLM
  You are a security analyst. Output ONLY a JSON object with your analysis fields (e.g. llm_confidence, llm_analysis).
  Those fields will be merged into the original event automatically.

skills: []                         # List of skill component IDs to attach
tools: []                          # Plugin tools: "all" or list of names; use [] to avoid sending many tool defs

max_rounds: 1                      # One model turn for this tool-free task
timeout: 30s                       # Per-message processing timeout (e.g. 30s, 1m)
concurrency: 1                     # Maximum events in flight per Agent node

# Optional reasoning params for models/providers that support "thinking" mode
reasoning_mode: auto               # disabled | enabled | auto (default: disabled)
reasoning_budget_tokens: 2048      # Optional reasoning token budget

# Optional long-term memory notes; recommended as YAML sequence
memory_notes:
  - Prefer compact JSON output with stable field names.
  - Reduce false positives for CI internal scanners.
```

#### Field Reference

| Field | Required | Description |
|-------|----------|-------------|
| `model` | No | LLM model identifier. Defaults to the HUB's `llm_model`, then `gpt-6-luna`. |
| `temperature` | No | Sampling temperature. When omitted, the model provider supplies its default. |
| `max_tokens` | No | Maximum tokens in LLM **output**. Default `4096`. |
| `token_limit_param` | No | Chat Completions token limit field. When omitted, HUB uses `max_completion_tokens` for GPT-6 and `max_tokens` for other models. Set `auto` to use model-name detection for GPT-5, GPT-4.1 and OpenAI o-series models as well. |
| `system_prompt` | **Yes** | System instruction for the LLM. Prefer prompts that ask for a small JSON (e.g. 2–3 fields) so the agent merges into the event without re-emitting the whole payload. |
| `skills` | No | List of skill IDs. Skills provide tools/knowledge to the agent. |
| `tools` | No | `"all"` exposes all plugins as tools; `[]` or a list of names to limit. Use `[]` when the agent does not need tools to reduce latency. |
| `max_rounds` | No | Model turns per event, including final output and correction. Default `5`. |
| `writable_rulesets` | No | Exact Ruleset IDs allowed for `addRule`. Omit to keep existing tool permissions. Use `[]` to disable writes. |
| `allow_auto_apply` | No | Default `true`. When `false`, omitted `autoApply` stages a draft and an explicit request to publish is rejected. |
| `force_final` | No | Reserve the last turn for JSON without tools. Defaults to `true`. Set to `false` to keep tools available on the last turn. |
| `tool_timeout` | No | Per-call deadline including queue time, e.g. `5s`. Defaults to the remaining event time. |
| `tool_concurrency` | No | Concurrent read-only calls within one turn of one event. Range 1–32, default `1`. |
| `read_only_tools` | No | Plugin IDs safe for parallel execution and reuse. Empty by default. Each still needs permission in `tools`. |
| `max_tool_result_bytes` | No | Truncate each tool reply at this many UTF-8 bytes and mark it in the trace. Default `0` disables the limit. |
| `max_context_bytes` | No | Maximum serialized size of `messages`, excluding tool definitions. Default `0` disables the limit. |
| `max_total_tokens` | No | Per-event token budget based on reported usage. Default `0` disables the budget. |
| `max_retries` | No | Additional attempts per model request. Range 0–3, default `1`. |
| `output_schema` | No | Validate a single JSON object locally against JSON Schema. Off by default. External references cannot be loaded. |
| `concurrency` | No | Positive integer limiting simultaneous events per Agent node on each HUB instance. Defaults to `1`. With a higher value, events can reach downstream components out of input order. |
| `timeout` | No | Overall deadline per event, including retries and tool calls. Default `60s`. |
| `reasoning_mode` | No | Provider/model-specific reasoning toggle: `disabled` (default), `enabled`, or `auto`. |
| `reasoning_budget_tokens` | No | Optional reasoning token budget for compatible providers/models. |
| `memory_notes` | No | Durable guidance merged into the effective system prompt. Can also be automatically updated/extended via the Memory workflow (Memory Agent). Recommended format is a YAML string array; legacy multiline string is still accepted. |

When you publish a concurrency change, HUB waits for the current Agent to finish its active events before switching. If the hot reload times out after 30 seconds, the running Agent keeps its current configuration. The saved concurrency is loaded the next time the Project starts.

#### How It Works

1. Each event is processed **independently** (no batching).
2. The agent sends the event as JSON to the LLM with `system_prompt` and (if configured) tool definitions from skills and plugins.
3. The LLM may respond with a JSON object or invoke tools in a **ReAct loop**, up to `max_rounds`.
4. The LLM’s JSON output is merged into the event under **`msg["llm"][agentId]`**, so multiple agents in the same flow do not overwrite each other. The framework also adds `agent` (agent id) and `processing_time_ms` (milliseconds) into that same map.
5. On failure, timeout or budget exhaustion, HUB forwards the event with the error in `msg["llm"][agentId]["error"]`.

#### Reviewing events with tools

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

- **Turns.** With the default final turn, `max_rounds: 1` leaves no tool turn. Allow at least two turns to query and summarize. A turn with only duplicates or repeated errors leads to an early final answer. A parse or schema failure allows one tool-free correction if a turn remains. Without a schema, text around JSON, Markdown fences and the first object of an array are still accepted.
- **Tools.** Only definitions exposed by this Agent can run. Knowledge skills and declared read-only plugins can run concurrently. Results retain request order. Identical successful reads can be reused within the event. Other plugins run serially, invalidate cached reads and skip repeated actions with identical arguments. HUB rejects `addRule`, `suppress` and `suppressOnce` as read-only. Check custom plugins for side effects before opting in.
- **Timeouts and retries.** A tool timeout skips pending batches and requests a final assessment with available evidence. Built-in HTTP tools cancel their requests. Legacy plugins can keep running and holding a slot until they return. Verify any uncertain write. Only model requests retry on transient network errors or HTTP 429, 500, 502, 503 or 504. Backoff honors `Retry-After`. Retries never replay tools. The standalone Agent test keeps its five-minute overall timeout.
- **Budgets.** HUB drops the oldest complete tool exchanges first. If the system prompt, original event and latest exchange still exceed the context limit, the run fails. A token budget requires usage on each successful model response and caps the next output by the remaining balance. The final request may exceed the budget because input usage arrives after the request. Calls inside plugins are excluded.
- **Trace.** Agent Logs and standalone tests show reported input, output, cached and total tokens, retries, reuse, truncation and the reason for the final turn. Cached tokens count toward input once. Stored logs omit repeated request messages. Standalone tests show the message history.

#### LLM Result Shape

All LLM-derived data for an agent is stored in a single map per agent:

- **Top-level**: `msg["llm"]` is a map whose keys are **agent ids** and values are that agent’s result map.
- **Per-agent map** (e.g. `msg["llm"]["alert_reviewer"]`) contains:
  - Fields from the LLM (e.g. `llm_confidence`, `llm_analysis`).
  - `agent`: the agent id that produced this result.
  - `processing_time_ms`: processing time in milliseconds.
  - Optional control fields (set by the LLM output):
    - `_no_forward`: boolean. When `true`, this message is **not** forwarded to any downstream components (it is only consumed inside this agent).
    - `_no_oridata`: boolean. When `true`, downstream components only see the merged `llm` block; original event fields are stripped.

Example with one agent:

```json
"llm": {
  "alert_reviewer": {
    "llm_confidence": 0.15,
    "llm_analysis": "Classic false positive: CI script, no egress.",
    "agent": "alert_reviewer",
    "processing_time_ms": 3245.6
  }
}
```

With multiple agents in the pipeline, each gets its own key under `msg["llm"]`, so there is no conflict.

#### Using in a Project

Reference agents in project content like other components:

```yaml
content: |
  INPUT.kafka_alerts -> AGENT.alert_reviewer
  AGENT.alert_reviewer -> OUTPUT.enriched_alerts
```

Chaining with rulesets:

```yaml
content: |
  INPUT.kafka -> RULESET.prefilter
  RULESET.prefilter -> AGENT.analyzer
  AGENT.analyzer -> RULESET.post_process
  RULESET.post_process -> OUTPUT.elasticsearch
```

#### Dashboard and Statistics

- **Dashboard** (when LLM is configured): Agent overview shows total/running/stopped, **today’s call count** (今日调用次数), and **today’s average latency** (今日平均延迟), both as aggregates and per-agent.
- **Daily stats**: Stored per agent for the current day only (call count and latency); no persistence across days.

#### Testing

Agents support the same test flow as rulesets: open the agent component, use the test button or **Cmd+D**, provide input JSON, and run. The test runs a temporary agent and returns the full event (original + `llm` block) so you can verify the merged result.

#### Memory Notes (Long-term Guidance)

`memory_notes` is for stable, durable guidance distilled from human feedback and run history. It is not a replacement for `system_prompt`; think of it as "what this agent has learned."

- Note: `memory_notes` can also be automatically updated/extended by HUB's Memory workflow (e.g. via an automatic Memory Agent) based on review/run logs (typically appended; depending on the update mode it can also be replaced).
- Prefer concise bullets that survive across runs (FP/TP heuristics, output style constraints, escalation thresholds).
- Avoid one-off incident details; put those in comments/tickets instead.
- Recommended YAML format is a sequence:

```yaml
memory_notes:
  - Mark routine CI scanner traffic as likely false positive unless lateral movement indicators exist.
  - Always include a short evidence sentence for confidence >= 0.7.
```

Legacy multiline string remains supported for backward compatibility, but new configs should use sequences for readability and safer merges.

#### Memory Workflow (UI/API/Cluster)

- **UI path**: `Agent Tools Logs` supports user comments and memory generation/commit workflows.
- **API path**: memory update and generate-from-log endpoints apply changes and auto-commit them as component changes.
- **Cluster rule**: memory write/generate actions must run on the **leader** node; follower nodes reject these write operations.

![Memory](png/Memory.png)

#### Example: Alert Review Agent

```yaml
model: gpt-6-luna
max_tokens: 256

system_prompt: |
  You are a senior SOC analyst. Analyze the given security alert and output ONLY a JSON object with exactly 2 fields:
  {"llm_confidence": <float 0-1>, "llm_analysis": "<brief reason>"}
  Scoring: 0-0.2 false positive, 0.2-0.5 likely FP, 0.5-0.7 uncertain, 0.7-1 likely/true positive.
  Output ONLY the 2-field JSON, nothing else.

skills: []
tools: []
max_rounds: 1
timeout: 30s
```

### 1.5 SKILL Syntax Description

SKILL is a reusable capability module that agents can reference. Skills provide tools and knowledge to the LLM through a **progressive disclosure** pattern — the LLM sees tool descriptions upfront but only fetches full content on demand.

Skills provide reference material through YAML `content`. Authorize action plugins through the Agent’s `tools` list.

#### Knowledge-style Skill (content)

```yaml
description: |
  Brief description of what this skill provides.
  The LLM sees this in the tool description.

content: |
  The full reference content returned when the LLM calls get_reference.
  Can be arbitrarily long — it is NOT included in the initial prompt.
  Only loaded when the LLM explicitly requests it.
```

| Field | Required | Description |
|-------|----------|-------------|
| `description` | No | Short description shown to the LLM as the tool description. |
| `content` | **Yes** | Full knowledge content returned on demand via `get_reference`. |

**How it works:** This skill registers a single tool `get_reference` with the description field as its tool description. When the agent's LLM decides it needs this knowledge, it calls the tool and receives the full `content`. This keeps the initial context lean while making deep knowledge available on demand.

#### Example: Knowledge-style Skill for Ruleset Authoring

```yaml
description: |
  AgentSmith-HUB Ruleset authoring expert. Provides complete knowledge
  of HUB rules engine syntax, semantics, and best practices.

content: |
  You are an AgentSmith-HUB Ruleset Expert...
  ## 1. Ruleset Structure
  ...
  (full reference content here)
```

#### Example: Agent with Skills

```yaml
model: gpt-4o
temperature: 0.2
max_tokens: 4096

system_prompt: |
  You are a security rules engineer for AgentSmith-HUB.
  When asked to create or modify detection rules, use your skills
  to reference the rules engine syntax and interact with rulesets.

skills:
  - hub_ruleset_expert     # knowledge skill: rules engine reference

tools: [getConfig, addRule]
read_only_tools: [getConfig]
writable_rulesets: [review_rules]
allow_auto_apply: false
max_rounds: 10
timeout: 60s
```

This example permits additions only to the existing `review_rules` Ruleset and requires manual publication. Grant `getConfig` only when needed. It returns raw local configuration that may contain secrets.

**Rule writes**

- `addRule(rulesetId, ruleContent, autoApply)` validates one XML rule and the resulting Ruleset. Without a policy override, `autoApply` defaults to `true`. Pass the boolean `false` to stage a draft. Pending edits and unloaded disk changes block writes.
- Agent, Project, Ruleset and built-in plugin tests only validate `addRule`. They return `preview` without saving. A `pending` change needs manual publication. An `already_added` result identifies the existing rule.
- `applied` means the leader saved the configuration and published a cluster instruction. A `runtime` value of `queued` means asynchronous refresh is scheduled. Confirm activation on running nodes. After a timeout or publication failure, check the saved file, operation history and cluster status before retrying.
- The leader executes locally. Followers discover the leader’s API address and dedicated credential in Redis and forward one request. Upgrade the leader first. Keep inter-node HTTP and Redis on a trusted network. No HUB token belongs in the Agent YAML or prompt.

#### Skills & Tools Practical Guidance

- Start with `tools: []` and add only the plugin tools you truly need; this reduces latency and accidental tool calls.
- Use `tools: all` only for broad assistant agents (rule-authoring copilots, deep triage assistants).

#### Troubleshooting Skills/Tools Calls

- Tool not called: improve `system_prompt` with explicit "when to call tool X" conditions.
- For excessive tool calls, check repeated arguments, errors and the final turn reason in Trace before narrowing the prompt and tool permissions.
- Wrong plugin chosen: restrict `tools` to a short allowlist instead of `all`.
- Write actions rejected in cluster: verify request hits leader node, not follower.

## 🔧 Part 2: Basic Operating Instructions

### 2.0 Quick Start (Docker Compose)

Run this from a repository checkout with Docker Compose v2. Compose pulls the prebuilt HUB image, Redis and a single-node Kafka broker.

```bash
docker compose up -d &&
  docker wait "$(docker compose ps -aq demo-start)"
```

`docker wait` prints `0` when initialization succeeds.

Open <http://127.0.0.1> and sign in with `demo-token`, or set `HUB_TOKEN` to use a different token. The first startup creates `hub-demo-logs` and `hub-demo-out`, seeds six events and starts the `demo` project. The project classifies SSH login messages and masks IPv4 addresses in the `message` field.

```bash
docker compose logs hub
./demo/produce.sh 50
```

The UI, API and Kafka ports bind to loopback. Remap them with `HUB_HTTP_PORT`, `HUB_API_PORT` and `HUB_KAFKA_PORT`. Configuration, Redis state and Kafka data persist across `docker compose down` and `docker compose up -d`. Use `docker compose down -v` to delete them and reset the demo.

The default HUB image is `ghcr.io/ebwi11/agentsmith-hub:latest`. Set `HUB_IMAGE` to a published version for a repeatable deployment. Developers can build the image from source with `docker compose -f compose.yaml -f compose.dev.yaml up -d --build`.

#### Upgrading HUB from Overview

On the leader, click the version indicator in **Overview** to upgrade all outdated online nodes together. HUB offers an update once both architectures' packages and SHA-256 files are uploaded. Each node downloads the package for its architecture. Overview checks every 2 minutes, and the backend caches results for 2 minutes. During publication, checks run every minute. During an upgrade, progress updates every 2 seconds. A **Latest** badge marks the current release. Only confirmation starts an upgrade. Overview reloads once when the rollout ends.

HUB upgrades only to the latest release. Before and during an upgrade, **What's changed** lists every commit from the oldest online version through the target, including all intermediate releases, newest first. Click a short hash to open the commit or the version range to see the full comparison. Upgrades still work if the list is unavailable.

- In-place upgrades support official Linux amd64 and arm64 packages. Older deployments need a one-time installation of a release containing the updater. Each node needs its own writable installation directory, temporary disk space, access to GitHub and the trusted cluster Redis. For containers, pull the new image and recreate the container.
- Each outdated node downloads locally and verifies SHA-256, the packaged version and the binary's `-version`. Nodes already on the release are skipped. The local archive is released after verification and extraction. Temporary files are removed on success. Followers restart one at a time, with heartbeat and configuration sync checks, then the leader restarts. Processing pauses on each restarting node. Upgrade offline nodes separately when they return.
- HUB stops inputs, drains queues and active Ruleset and Agent tasks, then flushes and closes outputs. It exits as soon as shutdown finishes, allowing up to 300 seconds by default. Every 15 seconds, `Shutdown in progress` in `hub.log` reports the stage, elapsed time and any backlog by component during drain. Check `drained` in `Shutdown completed`. An incomplete drain or timeout aborts the upgrade and triggers an attempt to restart the previous version. Input offsets may already be committed, so timeouts, forced exits and failed writes can still lose in-flight data.
- The new `stop.sh`, Compose and Kubernetes examples allow 330 seconds. If you increase `HUB_SHUTDOWN_TIMEOUT` (e.g. to `10m`), extend the outer timeouts accordingly. In-place upgrades keep existing scripts and the outgoing process controls the first shutdown. With an older script, use `./stop.sh --timeout 330 --no-force` for the default 300-second budget.
- The updater replaces only the executable, `lib/librure.so`, `web/` and `VERSION`. Configuration, credentials and startup scripts stay in place. Back up configuration first and avoid concurrent configuration changes.
- If startup fails or the API cannot bind within 90 seconds, a temporary watchdog attempts to restore and restart the previous local version. A failure stops the rollout. Completed nodes keep their new versions. After power loss or termination of the entire process group, inspect `.hub-upgrade-*/previous/` for manual recovery.
- **Operations History → HUB Upgrade** shows progress, node, job ID and errors. The leader also appends events to `logs/upgrades.jsonl`. No cron job is needed.

If an older configuration reports `unknown checklist condition reference`, inspect the named rule on the leader. IDs in `condition` are case-sensitive. They can refer to a check, a threshold, or a single-check iterator result in the same `<checklist>`, or to a check, threshold, or single-check iterator declared directly under the same rule. An element written inside another `<checklist>` cannot be referenced across checklists. The error states the cause, for example that the ID belongs to another `<checklist>`, that several elements expose the same ID, or that an iterator holds more than one `<check>`. Apply the correction and check project status on each node. If you see `Waiting for configuration sync`, restore sync before upgrading from Overview.

### 2.1 Temporary and Official Files

When you click + (New Component) or double-click a component (Edit Existing Component), it will enter the editing mode of the component, you need to pay attention to the fact that when you save in the editing mode (click Save or use Cmd+S shortcut), it will not be directly saved as an official component, it will be saved as a temporary file, and if you need to make it a component that can be used, you need to do Apply after configuration review in Setting -> Push Changes. If you want to become a real component that can be used, you need to review the configuration in Setting -> Push Changes and then Apply.

The HUB will automatically restart the affected projects after the changes are committed.

![PushChanges](png/PushChanges.png)


### 2.2 Reading Configuration from Local Files

Component configurations can also be placed directly into the Config folder of the HUB. After placing the configurations, you need to perform a configuration review in Setting -> Load Local Components and then perform a Load.

The HUB will automatically restart the affected projects after the changes are committed.

![LoadLocalComponents](png/LoadLocalComponents.png)


### 2.3 Flexible Use of Tests and Viewing Sample Data

Output, Ruleset, Plugin, Agent, and Project support testing. Use Cmd+D to open the test editor.

Ruleset and Project tests can run while the saved component is stopped. Project tests use the editor graph when available and prefer pending configurations for saved projects and their referenced components. Select an Input and submit a JSON object or an array of events. A batch runs in order through one temporary project, and the test displays the messages that reach each Output. The test captures these messages locally.

Ruleset and Project tests wait for pending CEP absence windows within the test time limit. A timeout warning means the displayed results may be incomplete.
![PluginTest.png](png/PluginTest.png)
![RulesetTest.png](png/RulesetTest.png)
![ProjectTest.png](png/ProjectTest.png)

Each running component will collect Sample Data, we can select “View Sample Data” through the component menu or right-click on the component in the Project flow chart to view the Sample Data. Sample Data is sampled every 6 minutes, and a total of 100 pieces of data are saved.
![SampleData](png/SampleData.png)


### 2.4 Other Features

* All component editing supports smart completions and hints;
  ![EditRuleset.png](png/EditRuleset.png)
* All components support Verify syntax when editing, on the left side of Save button; Input and Output components support Connect Check;
  ![ConnectCheck.png](png/ConnectCheck.png)
* Search box supports not only searching configuration name, but also searching specific configurations within the configuration;
  ![Search.png](png/Search.png)
* Setting supports checking the error reports of HUB and Pluin in Error Logs; Setting's Operations History supports checking the history of configuration commits, project operations, and internal commands issued by the cluster.
  ![Errors.png](png/Errors.png)
  ![OperationsHistory.png](png/OperationsHistory.png)


### 2.5 Authentication and Login (OIDC SSO)

AgentSmith-HUB supports two authentication methods:

- Legacy Token: send `token: <your-token>` in request headers (kept for compatibility);
- OIDC (OpenID Connect): the browser completes login and uses Bearer ID Token; the backend verifies it.

The backend exposes `GET /auth/config` so the frontend can load OIDC settings at runtime. When OIDC is enabled, the login page shows a “Use Single Sign-On” button. The default callback route is `/oidc/callback`.

#### Backend configuration (config.yaml)

```yaml
oidc_enabled: true
oidc_issuer: "https://your-idp/realms/your-realm"   # Issuer for your IdP
oidc_client_id: "agentsmith-web"                    # Client ID registered at IdP
oidc_redirect_uri: "https://hub.example.com/oidc/callback"  # Must be allowed in IdP
oidc_username_claim: "preferred_username"           # Optional; default prefers preferred_username, else email
oidc_allowed_users: ["alice@example.com", "bob"]    # Optional allowlist; empty means nobody will allow
oidc_scope: "openid profile email"                   # Optional; default openid profile email

# Optional: enable builtin llmCall plugin for single-shot LLM calls (OpenAI-compatible)
llm_api_key: "sk-..."           # If set, llmCall plugin is registered
llm_base_url: "https://api.openai.com/v1"   # Optional; default above
```

You can also override via environment variables (higher priority):

```bash
OIDC_ENABLED=true
OIDC_ISSUER=https://your-idp/realms/your-realm
OIDC_CLIENT_ID=agentsmith-web
OIDC_REDIRECT_URI=https://hub.example.com/oidc/callback
OIDC_USERNAME_CLAIM=preferred_username
OIDC_ALLOWED_USERS=alice@example.com,bob
OIDC_SCOPE="openid profile email"
```

Notes:

- When `oidc_enabled: true`, you must set `oidc_issuer`, `oidc_client_id`, and `oidc_redirect_uri`.
- `oidc_redirect_uri` must exactly match the IdP client configuration. If Hub is behind a reverse proxy or served under a subpath, set the full callback URL accordingly (e.g., `https://hub.example.com/subpath/oidc/callback`) and allow it at the IdP.
- Username resolution prefers `preferred_username`, then falls back to `email`; override with `oidc_username_claim` if needed.
- If `oidc_allowed_users` is set, only listed users can access; leave empty to deny anyone.
- Legacy Token remains supported for automation via the `token` header.

Frontend:

The frontend loads OIDC configuration from `GET /auth/config` by default, so no static values are required.

Callback route: `/oidc/callback`

### 2.6 Enabling AI Features (LLM Configuration)

AI features in AgentSmith-HUB — Agent components, the `llmCall` built-in plugin, and the Agent dashboard — are **disabled by default**. They are activated by setting an LLM API key in `config.yaml`.

#### Configuration

Add the following fields to `config.yaml`:

```yaml
# Required: API key — setting this enables all AI features
llm_api_key: "sk-..."

# Optional: API base URL for any OpenAI-compatible endpoint
# Defaults to https://api.openai.com/v1 when not set
llm_base_url: "https://api.openai.com/v1"

# Optional: global default model for Agents and llm_call when no model is specified
llm_model: "gpt-6-luna"
```

Environment variables override `config.yaml` values (higher priority):

```bash
LLM_API_KEY=sk-...
LLM_BASE_URL=https://api.openai.com/v1
LLM_MODEL=gpt-6-luna
```

HUB sends `reasoning_effort: none` with GPT-6 Luna on Chat Completions so Agents can use function tools and preserve their output token budget. To migrate an existing configuration pinned to `gpt-4o-mini`, update `model` or `llm_model`. If an Agent also sets `token_limit_param: max_tokens` explicitly, change it to `auto` or `max_completion_tokens` when switching to Luna.

#### Supported LLM Providers

Any service that exposes an OpenAI-compatible Chat Completions endpoint (`/v1/chat/completions`) can be used:

| Provider | llm_base_url |
|----------|-------------|
| OpenAI | `https://api.openai.com/v1` (default, can be omitted) |
| Azure OpenAI | `https://<resource>.openai.azure.com/openai/deployments/<deployment>` |
| Anthropic (Claude) | `https://api.anthropic.com/v1` (requires compatibility layer) |
| Alibaba Cloud Bailian | `https://dashscope.aliyuncs.com/compatible-mode/v1` |
| DeepSeek | `https://api.deepseek.com/v1` |
| Local Ollama | `http://localhost:11434/v1` |
| Other compatible proxies | Set the corresponding base URL |

#### Features Unlocked After Configuration

| Feature | Description |
|---------|-------------|
| **Agent components** | Agent type appears in the sidebar; create, edit, and test Agents |
| **Agent dashboard** | Shows today's call count, average latency, and per-Agent breakdown |
| **`llmCall` built-in plugin** | Call an LLM directly from a Ruleset for single-shot inference |
| **Memory workflow** | Agent tool logs support generating and committing memory notes |

#### Cluster Behavior

In a multi-node deployment, LLM configuration only needs to be set on the **leader node**'s `config.yaml`. On startup, the leader writes the LLM config to Redis; follower nodes read it from Redis at startup and do not need their own local config.

> **Note**: When `llm_api_key` is empty, all AI-related UI entry points (Agent sidebar, dashboard) are automatically hidden and the `llmCall` plugin is not registered. The easiest way to verify the configuration took effect is to restart HUB and check whether the Agent option appears in the sidebar.


## 📚 Part 3: RULESET Syntax Detailed Explanation

### 3.1 Your First Rule

Assuming we have such incoming data:
```json
{
  "event_type": "login",
  "username": "admin",
  "source_ip": "192.168.1.100",
  "timestamp": 1699999999
}
```

Simplest rule: Detect admin login
```xml
<root author="beginner">
    <rule id="detect_admin_login" name="Detect Admin Login">
        <!-- Independent check, no need for checklist wrapper -->
        <check type="EQU" field="username">admin</check>
        
        <!-- Add marker -->
        <append field="alert">admin login detected</append>
    </rule>
</root>
```

#### 🔍 Syntax Details: `<check>` Tag

`<check>` is the most basic checking unit in the rules engine, used for conditional judgment of data.

**Basic Syntax:**
```xml
<check type="check_type" field="field_name">comparison_value</check>
```

**Attribute Description:**
- `type` (required): Specifies the check type, such as `EQU` (equal), `INCL` (contains), `REGEX` (regex match), etc.
- `field` (required): The data field path to check
- Tag content: Value used for comparison

**Working Principle:**
- The rules engine extracts the field value specified by `field` from the input data
- Uses the comparison method specified by `type` to compare the field value with the tag content
- Returns a check result of true or false

#### 🔍 Syntax Details: `<append>` Tag

`<append>` is used to add new fields to data or modify existing fields.

**Basic Syntax:**
```xml
<append field="field_name">value_to_add</append>
```

**Attribute Description:**
- `field` (required): The field name to add or modify
- `type` (optional): When the value is "PLUGIN", it indicates using a plugin to generate the value

**Working Principle:**
When a rule matches successfully, the `<append>` operation executes, adding the specified field and value to the data.

The output data will become:
```json
{
  "event_type": "login",
  "username": "admin", 
  "source_ip": "192.168.1.100",
  "timestamp": 1699999999,
  "alert": "admin login detected"  // Newly added field
}
```

### 3.2 Adding More Check Conditions

Input data:
```json
{
  "event_type": "login",
  "username": "admin",
  "source_ip": "192.168.1.100",
  "login_time": 23,  // 23:00 (11 PM)
  "failed_attempts": 5
}
```

Detect admin login at unusual time:
```xml
<root author="learner">
    <rule id="suspicious_admin_login" name="Suspicious Admin Login">
        <!-- Flexible order: check username first -->
        <check type="EQU" field="username">admin</check>
        
        <!-- Then check time (late night) -->
        <check type="MT" field="login_time">22</check>  <!-- Greater than 22:00 -->
        
        <!-- Or check failed attempts -->
        <check type="MT" field="failed_attempts">3</check>
        
        <!-- All checks default to AND relationship, all must be satisfied to continue -->
        
        <!-- Add alert information -->
        <append field="risk_level">high</append>
        <append field="alert_reason">admin login at unusual time</append>
        
        <!-- Trigger alert plugin (assuming already configured) -->
        <plugin>send_security_alert(_$ORIDATA)</plugin>
    </rule>
</root>
```

#### 💡 Important Concept: Default Logic for Multiple Condition Checks

When there are multiple `<check>` tags in a rule:
- Default uses **AND** logic: All checks must pass for the rule to match
- Checks execute in order: If a check fails, subsequent checks won't execute (short-circuit evaluation)
- This design improves performance: Fail early, avoid unnecessary checks

In the above example, all three check conditions must be **fully satisfied**:
- username equals "admin"
- login_time greater than 22 (after 10 PM)
- failed_attempts greater than 3

#### 🔍 Syntax Details: `<plugin>` Tag

`<plugin>` is used to execute custom operations, usually for response actions.

**Basic Syntax:**
```xml
<plugin>plugin_name(parameter1, parameter2, ...)</plugin>
```

**Characteristics:**
- Executes operations but doesn't return values to data
- Usually used for external actions: send alerts, execute blocking, record logs, etc.
- Only executes when rule matches successfully

**Difference from `<append type="PLUGIN">`:**
- `<plugin>`: Execute operation, don't return value
- `<append type="PLUGIN">`: Execute plugin and add return value to data

### 3.3 Using Dynamic Values

Input data:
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

Detect transactions exceeding user limit:
```xml
<root author="dynamic_learner">
    <rule id="over_limit_transaction" name="Over Limit Transaction Detection">
        <!-- Dynamic comparison: transaction amount > user daily limit -->
        <check type="MT" field="amount">_$user.daily_limit</check>
        
        <!-- Use plugin to calculate over ratio (assuming custom plugin) -->
        <append type="PLUGIN" field="over_ratio">
            calculate_ratio(amount, user.daily_limit)
        </append>
        
        <!-- Add different processing based on VIP level -->
        <check type="EQU" field="user.vip_level">gold</check>
        <append field="action">notify_vip_service</append>
    </rule>
</root>
```

#### 🔍 Syntax Details: Dynamic Reference (_$ prefix)

The `_$` prefix is used to dynamically reference other field values in the data, rather than using static strings.

**Syntax Format:**
- `_$field_name`: Reference a single field (no need to follow this syntax when used inside plugins).
- `_$parent_field.child_field`: Reference nested fields (no need to follow this syntax when used inside plugins).
- `_$ORIDATA`: Reference the entire original data object (must follow this syntax even when used inside plugins).

**Working Principle:**
- When the rules engine encounters the `_$` prefix, it recognizes it as a dynamic reference; but when applying detection data within plugins, you don't need to use this prefix, just use the field directly.
- Extract the corresponding field value from the currently processed data
- Use the extracted value for comparison or processing

**In the above example:**
- In check, `_$user.daily_limit` extracts the value of `user.daily_limit` from the data (5000);
- In plugin, `amount` extracts the value of the `amount` field (10000); `user.daily_limit` extracts the value of `user.daily_limit` from the data (5000);
- Dynamic comparison: 10000 > 5000, condition satisfied

**Common Usage:**
```xml
<!-- Dynamic comparison of two fields -->
<check type="NEQ" field="current_user">login_user</check>

<!-- Use dynamic values in append -->
<append field="username">_$username</append>

<!-- Use in plugin parameters -->
<plugin>blockIP(malicious_ip, block_duration)</plugin>
```

**Template Interpolation in Static Text (New Feature):**

You can now use multiple variable interpolations within a single static string. This is useful for creating dynamic descriptions or messages:

```xml
<!-- Inline variable interpolation -->
<append field="description">Detected scanning from _$src to _$dst</append>

<!-- With array access -->
<append field="alert">User _$user.id accessed _$items.#0.path</append>

<!-- Escape literal _$ -->
<append field="msg">Price is \$100, field: \_$field</append>
```

**Behavior:**
- If field exists: Replaced with actual value
- If field doesn't exist: Keeps the placeholder (e.g., `_$unknown` stays as-is)
- Escape with `\_$`: Outputs literal `_$` without replacement

**Usage of _$ORIDATA:**
`_$ORIDATA` represents the entire original data object, commonly used for:
- Passing complete data to plugins for complex processing
- Generating alerts containing all information
- Data backup or archiving

```xml
<!-- Send entire data object to analysis plugin -->
<append type="PLUGIN" field="risk_analysis">analyzeFullData(_$ORIDATA)</append>

<!-- Generate complete alert -->
<plugin>sendAlert(_$ORIDATA, "HIGH_RISK")</plugin>
```

## 📊 Part 4: Advanced Data Processing

### 4.1 Flexible Execution Order

One of the major features of the rules engine is flexible execution order:

```xml
<rule id="flexible_way" name="Flexible Processing Example">
    <!-- Can add timestamp first -->
    <append type="PLUGIN" field="check_time">now()</append>
    
    <!-- Then perform checks -->
    <check type="EQU" field="event_type">security_event</check>
    
    <!-- Statistical thresholds can be placed anywhere -->
   <threshold group_by="source_ip" range="5m">10</threshold>
    
    <!-- Continue other checks (assuming custom plugins) -->
    <check type="PLUGIN">is_working_hours(check_time)</check>
    
    <!-- Final processing -->
    <append field="processed">true</append>
</rule>
```

#### 💡 Important Concept: Significance of Execution Order

**Why is execution order important?**

- **Data Enhancement**: Can add fields first, then perform checks based on new fields
- **Performance Optimization**: Put fast checks in front, complex operations in back
- **Conditional Processing**: Some operations may depend on results from previous operations

**Execution Flow:**
- Checks and data operations run in document order.
- A failed check ends the current `DETECTION` rule. An `EXCLUDE` rule continues running data operations and discards an event when all checks pass.

#### 🔍 Syntax Details: `<threshold>` Tag

`<threshold>` is used to detect the frequency of events occurring within a specified time window.

**Basic Syntax:**
```xml
<threshold group_by="grouping_field" range="time_range">threshold value</threshold>
```

**Attribute Description:**
- `group_by` (required): Which field to group statistics by, can use multiple fields separated by commas
- `range` (required): Time window, supports s(seconds), m(minutes), h(hours), d(days)
- `value` (required): Trigger threshold, when this quantity is reached the check passes

**Working Principle:**
- Group events by the `group_by` field (e.g., group by source_ip)
- Count events for each group within the sliding time window specified by `range`
- When the statistical value for a group reaches `value`, that threshold check passes

**In the above example:**
- Group by source_ip
- Count events within 5 minutes
- If an IP triggers 10 times within 5 minutes, the threshold check passes

### 4.2 Complex Nested Data Processing

Input data:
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

Rule for processing nested data:
```xml
<root type="DETECTION" author="advanced">
    <rule id="complex_transaction_check" name="Complex Transaction Check">
        <!-- Check basic conditions -->
        <check type="EQU" field="request.method">POST</check>
        <check type="INCL" field="request.url">transfer</check>
        
        <!-- Check amount -->
        <check type="MT" field="request.body.amount">10000</check>
        
        <!-- Add geographic location marker -->
        <append field="geo_risk">_$request.body.metadata.geo.country</append>
        
        <!-- Threshold detection based on geographic location -->
        <threshold group_by="request.body.from_account,request.body.metadata.geo.country" 
                   range="1h">3</threshold>
        
        <!-- Use plugin for deep analysis (assuming custom plugin) -->
        <check type="PLUGIN">analyze_transfer_risk(request.body)</check>
        
        <!-- Extract and process user-agent -->
        <append type="PLUGIN" field="client_info">parseUA(request.headers.user-agent)</append>
        
        <!-- Clean sensitive information -->
        <del>request.headers.authorization</del>
    </rule>
</root>
```

#### 🔍 Syntax Details: `<del>` Tag

`<del>` is used to delete specified fields from data.

**Basic Syntax:**
```xml
<del>field1,field2,field3</del>
```

**Characteristics:**
- Use commas to separate multiple fields
- Support nested field paths: `user.password,session.token`
- If field doesn't exist, won't error, silently ignore
- Only executes when rule matches successfully

**Use Cases:**
- Delete sensitive information (passwords, tokens, keys, etc.)
- Clean temporary fields
- Reduce data volume, avoid transmitting unnecessary information

**In the above example:**
- `request.headers.authorization` contains sensitive authentication information
- Use `<del>` to delete this field after data processing
- Ensure sensitive information won't be stored or transmitted

#### 🔍 Syntax Details: `<iterator>` Tag

`<iterator>` is used to execute a set of checks against each element in an array/list, supporting two evaluation types: `ANY` (pass if any element matches) and `ALL` (all elements must match).

A rule-level `<checklist>` can reference the ID of the sole `<check>` inside an `<iterator>`. The ID represents the `ANY` or `ALL` result for the entire array. This example matches a high-risk event or any high-risk item.

```xml
<checklist condition="high_risk or risky_item">
    <check id="high_risk" type="EQU" field="risk">high</check>
    <iterator type="ANY" field="items" variable="item">
        <check id="risky_item" type="EQU" field="item.risk">high</check>
    </iterator>
</checklist>
```

Only iterators containing a single check expose its ID to the outer condition. Unreferenced iterators remain independent, required checks.

An `<iterator>` can also be declared directly under the rule instead of inside a `<checklist>`, then named by a `condition` through the ID of its sole `<check>`. Both placements are equivalent and neither depends on document order. An iterator written inside a `<checklist>` belongs to that checklist and cannot be referenced from another one. An `<iterator>` cannot nest another `<iterator>`.

**Basic Syntax:**
```xml
<iterator type="ANY|ALL" field="array_field_path" variable="iteration_variable">
    <!-- May contain: check / threshold / checklist -->
    <check ...>...</check>
    <threshold ...>...</threshold>
    <checklist condition="...">
        <check id="..." ...>...</check>
        <!-- May also contain threshold -->
    </checklist>
</iterator>
```

**Attributes:**
- `type` (required): `ANY` or `ALL`
- `field` (required): The array field path to iterate; supports:
  - Native arrays: `[]interface{}`, `[]string`, `[]map[string]interface{}`
  - JSON string whose content is an array (auto-parsed)
- `variable` (required): Iteration variable name for accessing the current element
  - Naming rules: start with a letter or underscore; only letters, digits, underscores
  - Must not conflict with internal prefixes or reserved names (e.g., `_$`, `ORIDATA`)

**Execution Semantics:**
- Iteration context: during `<iterator>`, the default context is replaced with a new context that contains only the iteration variable: `{variable: current_element}`.
  - Within inner `<check>`/`<threshold>`/`<checklist>` nodes, access the current element via the iteration variable, e.g., `proc.name`, `_ip`, `item.value`.
- `ANY`: If any element makes the inner checks pass as a whole, iterator returns true.
- `ALL`: Only if every element makes the inner checks pass, iterator returns true.

**Example 1: String array (any one is a public IP)**
```json
{"ips": ["1.2.3.4", "10.0.0.1", "8.8.8.8"]}
```
```xml
<rule id="ip_any_public" name="Any Public IP">
    <iterator type="ANY" field="ips" variable="_ip">
        <check type="PLUGIN">!isPrivateIP(_ip)</check>
    </iterator>
</rule>
```

**Example 2: Object array (all processes are not browsers)**
```json
{"processes": [{"name":"powershell.exe","cmd":"..."},{"name":"svchost.exe","cmd":"..."}]}
```
```xml
<rule id="no_browser" name="Process Whitelist">
    <iterator type="ALL" field="processes" variable="proc">
        <check type="NI" field="proc.name" logic="AND" delimiter="|">chrome.exe|firefox.exe</check>
        <checklist condition="a or b">
            <check id="a" type="INCL" field="proc.name">powershell</check>
            <check id="b" type="INCL" field="proc.cmd">-EncodedCommand</check>
        </checklist>
    </iterator>
</rule>
```

**Example 3: JSON string array (all end with .com)**
```json
{"targets": "[\"example.com\", \"test.com\"]"}
```
```xml
<rule id="domains_all_com" name="Domain Suffix Check">
    <iterator type="ALL" field="targets" variable="_domain">
        <check type="END" field="_domain">.com</check>
    </iterator>
</rule>
```

### 4.3 Conditional Combination Logic (checklist)

Input data:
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

Rule using conditional combinations:
```xml
<root author="logic_master">
    <rule id="malware_detection" name="Malware Detection">
        <!-- Method 1: Use independent checks (default AND relationship) -->
        <check type="END" field="filename">.exe</check>
        <check type="MT" field="size">1000000</check>  <!-- Greater than 1MB -->
        
        <!-- Method 2: Use checklist for complex logic combinations -->
        <checklist condition="suspicious_file and (email_threat or unknown_hash)">
            <check id="suspicious_file" type="INCL" field="filename" logic="OR" delimiter="|">
                .exe|.dll|.scr|.bat
            </check>
            <check id="email_threat" type="INCL" field="sender">suspicious.com</check>
            <check id="unknown_hash" type="PLUGIN">
                is_known_malware(hash)
            </check>
        </checklist>
        
        <!-- Enrich data -->
        <append type="PLUGIN" field="virus_scan">virusTotal(hash)</append>
        <append field="threat_level">high</append>
        
        <!-- Automatic response (assuming custom plugin) -->
        <plugin>quarantine_file(filename)</plugin>
        <plugin>notify_security_team(_$ORIDATA)</plugin>
    </rule>
</root>
```

#### 🔍 Syntax Details: `<checklist>` Tag

`<checklist>` allows you to use custom logical expressions to combine multiple check conditions.

**Basic Syntax:**
```xml
<checklist condition="logical_expression">
    <check id="identifier1" ...>...</check>
    <check id="identifier2" ...>...</check>
</checklist>
```

**Attribute Description:**
- `condition` (required): Logical expression built using the `id` of check nodes

**Logical Expression Syntax:**
- Use `and`, `or` to connect conditions
- Use `()` for grouping, controlling precedence
- Use `not` for negation
- Only use lowercase logical operators

**Example Expressions:**
- `a and b and c`: All conditions satisfied
- `a or b or c`: Any condition satisfied
- `(a or b) and not c`: a or b satisfied, and c not satisfied
- `a and (b or (c and d))`: Complex nested conditions

A rule-level `<threshold id="rapid_creation">` can appear before or after a checklist that uses `condition="excessive_permissions and rapid_creation"`. The first checklist to reference it counts the event. Other checklists reuse the result for that event. Unreferenced thresholds keep their original position as independent checks. Local IDs take precedence.

Conditions resolve IDs in the current checklist first, then among direct children of the rule. Names in sibling checklists do not affect resolution. Unreferenced iterators remain required steps and may reuse internal check IDs. Referencing an ambiguous ID is an error.

In a `DETECTION` rule, a failed earlier step prevents the checklist from running. Once reached, the checklist evaluates all its operands. A threshold can therefore count an event even when the combined condition is false. To filter events before counting, place the filter in a separate step before the threshold or the checklist that uses it.

A `<checklist>` can directly contain `<check>`, `<threshold>` and `<iterator>`. An `<iterator>` can directly contain `<check>`, `<threshold>` and `<checklist>`. Checklists inside iterators and sequence events support only local checks and thresholds.

**Counter state during upgrades** Rules with one threshold retain their Redis key. Older rules with several thresholds may have shared counters that cannot be split reliably, so their counters start fresh. Give each threshold a unique ID to keep its counts separate across reordering. Changing a threshold definition in a multi-threshold rule or switching between one and several thresholds changes the counter key.

Full reference resolution rules:

| Referenced element | Same `<checklist>` | Directly under the rule, by ID | Inside another `<checklist>` |
|---|---|---|---|
| `<check>` | Yes | Yes (becomes an operand) | No |
| `<threshold>` | Yes | Yes (becomes an operand, shareable by several checklists) | No |
| `<iterator>` | Only when it holds exactly one `<check>` | Same | No |

A `<checklist>` cannot nest another `<checklist>`; the contradiction is reported instead of silently dropping one level.

**Example of using threshold in checklist:**
```xml
<checklist condition="suspicious_activity and high_frequency">
    <check id="suspicious_activity" type="INCL" field="command">powershell|cmd|wmic</check>
    <threshold id="high_frequency" group_by="source_ip" range="5m">10</threshold>
</checklist>
```
- Check if command contains suspicious keywords
- Also check if source IP triggers more than 10 times within 5 minutes
- Checklist passes when both conditions are satisfied

**Working Principle:**
- Execute all check nodes and threshold nodes with `id`, record the result of each node (true/false)
- Substitute results into the `condition` expression to calculate final result
- If final result is true, checklist passes

**Supported Node Types:**
- `<check>` nodes: Execute field checks, regex matching, plugin calls, etc.
- `<threshold>` nodes: Execute threshold detection, supporting counting, summing, classification statistics, etc.

#### 🔍 Syntax Details: Multi-value Matching (logic and delimiter)

When you need to check if a field matches multiple values, you can use multi-value matching syntax.

**Basic Syntax:**
```xml
<check type="type" field="field" logic="OR|AND" delimiter="separator">
    value1separatorvalue2separatorvalue3
</check>
```

**Attribute Description:**
- `logic`: "OR" or "AND", specifies the logical relationship between multiple values
- `delimiter`: Separator, used to split multiple values

**Working Principle:**
- Use `delimiter` to split tag content into multiple values
- Check each value separately
- Determine final result based on `logic`:
   - `logic="OR"`: Any value matches returns true
   - `logic="AND"`: All values must match to return true

**In the above example:**
```xml
<check id="suspicious_file" type="INCL" field="filename" logic="OR" delimiter="|">
    .exe|.dll|.scr|.bat
</check>
```
- Check if filename contains .exe, .dll, .scr, or .bat
- Use OR logic: Any extension matches is sufficient
- Use | as separator

### 4.4 CEP: Complex Event Processing (CEP)

The `<sequence>` element enables detection of ordered patterns across multiple events within a time window. Unlike single-event matching, sequence detection correlates separate events by shared fields and checks temporal ordering.

**Recommendation:** For CEP-heavy workloads, prefer `local_cache="true"`. The engine keeps sequence keys/state in memory and stores event snapshots on local Pebble disk, which is usually a better balance of throughput and memory usage.

**Typical Use Cases:**

| Scenario | Pattern | Description |
|----------|---------|-------------|
| Brute force then lateral movement | `brute -> login_success -> rdp` | Multiple failed logins, then success, then RDP session |
| Login without MFA | `login -> !mfa` | Login occurred but MFA verification never followed |
| Post-login data exfiltration | `login -> exfil` | Login followed by large file transfer |
| Attack chain detection | `recon -> exploit -> persist -> exfil` | Full kill chain detection |

#### Basic Structure

```xml
<rule id="rule_id" name="Rule Name">
    <!-- Optional: pre-filter checks (applied to every incoming event) -->
    <check type="..." field="...">value</check>

    <!-- Sequence detection -->
    <sequence within="TIME_WINDOW" group_by="FIELD" local_cache="true|false">
        <event id="EVENT_ID" event_time="FIELD" group_by="FIELD">
            <!-- Event matching criteria: check / checklist / threshold -->
        </event>

        <event id="EVENT_ID" event_time="FIELD">
            <!-- Event matching criteria -->
        </event>

        <condition>EXPRESSION</condition>
    </sequence>

    <!-- Optional: post-match operations (only execute when sequence completes) -->
    <append field="...">value</append>
</rule>
```

#### Element Reference

**`<sequence>` Attributes:**

| Attribute | Required | Description |
|-----------|----------|-------------|
| `within` | Yes | Time window (e.g., `30s`, `5m`, `1h`, `1d`) |
| `group_by` | Unless set on every event | Correlation fields, comma-separated. All must be present and nonblank. |
| `local_cache` | No | `true` for local cache (in-memory key/state + Pebble value snapshots, recommended), `false` for Redis |

**`<event>` Attributes:**

| Attribute | Required | Description |
|-----------|----------|-------------|
| `id` | Yes | Unique identifier, referenced in `<condition>` |
| `event_time` | No | Field containing the event's timestamp |
| `group_by` | If omitted on the sequence | Sequence-level `group_by` takes precedence. All fields must be present and nonblank. |

With `group_by="tenant,user"`, an event missing either field cannot advance the sequence. A threshold inside an event checklist counts each matching event at most once.

**Upgrade note**  Redis windows start fresh for sequences that shared a rule or had overlapping rule IDs (such as `r` and `r1` in the same ruleset). Threshold and sequence keys also change for values containing `|` or the ASCII unit separator.

**`<condition>` Operators:**

| Operator | Meaning | Example |
|----------|---------|---------|
| `->` | Sequence (A followed by B) | `a -> b` |
| `and` | Both conditions on same event | `a and b` |
| `or` | Either condition on same event | `a or b` |
| `!` | Absence (must NOT occur) | `a -> !b` |
| `()` | Grouping | `a -> (b or c)` |

#### Example 1: Basic Sequence

```xml
<rule id="login_then_exfil" name="Post-login data exfiltration">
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

#### Example 2: Absence Detection (Login Without MFA)

```xml
<rule id="login_no_mfa" name="Login without MFA verification">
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

Triggers when a login occurs and no MFA verification follows within 2 minutes.

#### Example 3: Multi-Source Correlation

When events come from different sources with different field names:

```xml
<rule id="multi_source" name="Firewall block then auth bypass">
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

The engine correlates by positional mapping: `fw_block.src_ip` corresponds to `auth_success.client_ip`.

#### Example 4: Branch Pattern (OR)

```xml
<rule id="login_suspicious" name="Post-login suspicious activity">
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

#### Example 5: Using `<checklist>` for nested logic inside stages

This stage uses `<checklist>` to express OR/NOT within the same event stage (instead of just `and`-only wrapping):

```xml
<rule id="failed_admin_or_root_then_exfil" name="Failed (admin|root) login with no MFA, then exfil">
    <sequence within="10m" group_by="user_id" local_cache="true">
        <event id="login">
            <checklist condition="is_login and (failed or denied) and (admin or root) and not mfa">
                <check id="is_login" type="EQU" field="event_type">login</check>
                <check id="failed" type="EQU" field="result">failed</check>
                <check id="denied" type="EQU" field="result">denied</check>
                <check id="admin" type="EQU" field="role">admin</check>
                <check id="root" type="EQU" field="role">root</check>
                <!-- if this flag exists and is true, the checklist condition will be false -->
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

#### Example 6: Absence detection and “missing stage” field availability

When using absence like `login -> !mfa`, the absent stage (`mfa`) does not contribute snapshots to the emitted output.
So `_$#mfa.*` is not available in post-sequence operations; use data from the *present* stage instead.

```xml
<rule id="login_no_mfa" name="Login without MFA verification">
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

#### Cross-Event Field References

When a sequence completes, fields from earlier events can be accessed using `_$#event_id.field` syntax:

```xml
<append field="initial_login_ip">_$#login.source_ip</append>
<append field="exfil_dest">_$dest_ip</append>  <!-- current event field -->
```

#### Sequence Context (`_@`) References

Inside `<sequence>`, `_@` reads sequence-scoped context values:

- Read: `_@path.to.key`
- Write: `<append field="_@path.to.key">...</append>` inside an `<event>`

Example:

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

#### Event Time and Out-of-Order Events

Use `event_time` on each event definition to read its timestamp, including for out-of-order arrivals. Omitted, missing, or invalid timestamps use the HUB's processing time.

```xml
<event id="login" event_time="timestamp">
    <!-- Read the timestamp from each matching event -->
</event>
```

Supported formats include Unix epoch (seconds or milliseconds), ISO 8601, and RFC 3339.

The selected stage timestamps must increase. The span between the first and last timestamps read from events must be at most `within`. Processing-time fallback timestamps still determine order. An observed event with a timestamp beyond the event-time window is outside the scope of an absence check. State expiry and confirmation of trailing absence still follow the HUB's processing clock. A late event can only match while its sequence state is available.

#### Test a Sequence with Multiple Events

Use one JSON array in the ruleset test editor, or send it as `data` (or `datas`) in one test API request. Each request has independent sequence state.

```json
[
  {"job_id": "job-1", "step": "start", "timestamp": "2026-12-07T10:00:00Z"},
  {"job_id": "job-1", "step": "finish", "timestamp": "2026-12-07T10:00:20Z"}
]
```

#### Runtime Observation: Sequence Completion Outputs

Sequence detection keeps internal state until the `<sequence>` condition is satisfied; during that period, the ruleset does not emit an output to downstream components. When the sequence completes (including absence detection like `a -> !b`), the engine builds the final enriched payload and then executes the post-sequence operations.

On completion, the emitted payload is enriched with:
- `_sequence_events`: `map[event_id] -> raw data` for every matched stage in the sequence
- `_sequence_condition`: the compiled condition expression (e.g. the original `a -> b` expression)
- Cross-event references for post-operations: use `_$#event_id.field` (internally the engine keeps `#<event_id>` snapshots during execution), but internal `#<event_id>` keys are removed before output is sent downstream

If the sequence completes via absence (e.g. `login -> !mfa`), post-sequence operations run only data operations (`append`, `modify`, `mask`, `del`, `plugin`).

## 🔧 Part 5: Advanced Features Detailed Explanation

### 5.1 Three Modes of Threshold Detection

The `<threshold>` tag can not only perform simple counting, but also supports three powerful statistical modes:

- **Default Mode (Counting)**: Count event occurrences
- **SUM Mode**: Sum specified fields
- **CLASSIFY Mode**: Count different values (deduplication counting)

#### Scenario 1: Login Failure Count Statistics (Default Counting)

Input data stream:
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

Rule:
```xml
<rule id="brute_force_detection" name="Brute Force Detection">
    <check type="EQU" field="event">login_failed</check>
    
    <!-- 5 failures for same user and IP within 5 minutes -->
   <threshold group_by="user,ip" range="5m">5</threshold>
    
    <append field="alert_type">brute_force_attempt</append>
    <plugin>block_ip(ip, 3600)</plugin>  <!-- Block for 1 hour -->
</rule>
```

#### Scenario 2: Transaction Amount Statistics (SUM Mode)

Input data stream:
```json
// Today's transactions
{"event": "transfer", "user": "alice", "amount": 5000}
{"event": "transfer", "user": "alice", "amount": 8000}
{"event": "transfer", "user": "alice", "amount": 40000}  // Total 53000, triggered!
```

Rule:
```xml
<rule id="daily_limit_check" name="Daily Limit Check">
    <check type="EQU" field="event">transfer</check>
    
    <!-- Cumulative amount exceeds 50000 within 24 hours -->
    <threshold group_by="user" range="24h" count_type="SUM" 
               count_field="amount">50000</threshold>
    
    <append field="action">freeze_account</append>
</rule>
```

#### 🔍 Advanced Syntax: SUM Mode of threshold

**Attribute Description:**
- `count_type="SUM"`: Enable summation mode
- `count_field` (required): Field name to sum
- `value`: Trigger when cumulative sum reaches this value

**Working Principle:**
- Group by `group_by`
- Accumulate values of `count_field` within time window
- Trigger when cumulative value reaches `value`

#### Scenario 3: Resource Access Statistics (CLASSIFY Mode)

Input data stream:
```json
{"user": "bob", "action": "download", "file_id": "doc001"}
{"user": "bob", "action": "download", "file_id": "doc002"}
{"user": "bob", "action": "download", "file_id": "doc003"}
// ... accessed 26 different files
```

Rule:
```xml
<rule id="data_exfiltration_check" name="Data Exfiltration Check">
    <check type="EQU" field="action">download</check>
    
    <!-- Access more than 25 different files within 1 hour -->
    <threshold group_by="user" range="1h" count_type="CLASSIFY" 
               count_field="file_id">25</threshold>
    
    <append field="risk_score">high</append>
    <plugin>alert_dlp_team(_$ORIDATA)</plugin>
</rule>
```

#### 🔍 Advanced Syntax: CLASSIFY Mode of threshold

**Attribute Description:**
- `count_type="CLASSIFY"`: Enable deduplication counting mode
- `count_field` (required): Field to count different values
- `value`: Trigger when number of different values reaches this value

**Working Principle:**
- Group by `group_by`
- Collect all different values of `count_field` within time window
- Trigger when number of different values reaches `value`

**Use Cases:**
- Detect scanning behavior (access multiple different ports/IPs)
- Data exfiltration detection (access multiple different files)
- Anomaly behavior detection (use multiple different accounts)

### 5.2 Built-in Plugin System

AgentSmith-HUB provides rich built-in plugins that can be used without additional development.

#### 🧩 Complete List of Built-in Plugins

##### Check Type Plugins (Return bool)

| Plugin Name | Function | Parameters | Example |
|-------------|----------|------------|---------|
| `isPrivateIP` | Check if IP is private address | ip (string) | `isPrivateIP(source_ip)` |
| `cidrMatch` | Check if IP is in CIDR range | ip (string), cidr (string) | `cidrMatch(client_ip, "192.168.1.0/24")` |
| `geoMatch` | Check IP's country | ip (string), countryISO (string) | `geoMatch(source_ip, "US")` |
| `base64OffsetContains` | Case-sensitive Base64 fragment search across three byte offsets | text, needle, optional format and charset | `base64OffsetContains(message, "marker", "std", "wide")` |
| `suppressOnce` | Alert suppression | key (any), windowSec (int), ruleid (string, optional) | `suppressOnce(alert_key, 300, "rule_001")` |
| `suppress` | Alert suppression (new) | window (int or string), keyParts(...any) | `suppress(300, "rule_001", source_ip, destination_ip)`  `suppress("5m", "rule_001", source_ip, destination_ip, host_id)` |

##### Data Processing Plugins (Return various types)

#### Time Processing Plugins
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `now` | Get current timestamp | Optional: format (unix/ms/rfc3339) | `now()` |
| `dayOfWeek` | Get day of week (0-6, 0=Sunday) | Optional: timestamp (int64) | `dayOfWeek()` |
| `hourOfDay` | Get hour (0-23) | Optional: timestamp (int64) | `hourOfDay()` |
| `tsToDate` | Convert timestamp to RFC3339 format | timestamp (int64) | `tsToDate(timestamp)` |
| `parseTimestamp` | Parse a date into Unix seconds. Defaults to UTC when the layout has no timezone. | text (string), Go time layout (string), optional offset in seconds (integer) | `parseTimestamp(event_time, "2006-01-02 15:04:05", 3600)` |

#### Encoding and Hash Plugins
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `base64Encode` | Base64 encode input with optional character set conversion | input, optional format and charset | `base64Encode(data, "rawurl")` |
| `base64Decode` | Decode a complete Base64 value, optionally converting the result to UTF-8 text | input, optional format and charset | `base64Decode(encoded_data, "std", "utf16le")` |
| `hashMD5` | MD5 hash | input (string) | `hashMD5(data)` |
| `hashSHA1` | SHA1 hash | input (string) | `hashSHA1(data)` |
| `hashSHA256` | SHA256 hash | input (string) | `hashSHA256(data)` |

The default `format` is `std` for the standard alphabet with padding. Use `rawstd` for the standard alphabet without padding, `url` for the URL-safe alphabet with padding, and `rawurl` for the URL-safe alphabet without padding.

The default `charset` is `utf8`, which uses the string's bytes directly. `utf16le` and `wide` select UTF-16LE, and `utf16be` selects UTF-16BE. `utf16` writes a UTF-16LE byte order mark on encode and uses the mark to determine byte order on decode. `base64OffsetContains` searches the entire event field for matching fragments and requires a needle of at least two bytes after character encoding.

```xml
<check type="PLUGIN">base64OffsetContains(message, "marker", "std", "wide")</check>
<append type="PLUGIN" field="decoded_payload">base64Decode(payload, "rawurl", "utf16le")</append>
```

#### URL Parsing Plugins
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `extractDomain` | Extract domain from URL | urlOrHost (string) | `extractDomain(url)` |
| `extractTLD` | Extract top-level domain | domain (string) | `extractTLD(domain)` |
| `extractSubdomain` | Extract subdomain | host (string) | `extractSubdomain(host)` |

#### String Processing Plugins
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `replace` | String replacement | input (string), old (string), new (string) | `replace(text, "old", "new")` |
| `regexExtract` | Regex extraction | input (string), pattern (string) | `regexExtract(text, "\\d+")` |
| `regexReplace` | Regex replacement | input (string), pattern (string), replacement (string) | `regexReplace(text, "\\d+", "NUMBER")` |

#### Data Parsing Plugins
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `parseJSON` | Parse JSON string | jsonString (string) | `parseJSON(json_data)` |
| `parseUA` | Parse User-Agent | userAgent (string) | `parseUA(user_agent)` |
| `parseURI` | Parse URI string into JSON object with path, query parameters, and other components | uri (string) | `parseURI(uri_string)` |

#### Threat Intelligence Plugins
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `virusTotal` | VirusTotal query | hash (string), apiKey (string, optional) | `virusTotal(file_hash)` |
| `shodan` | Shodan query | ip (string), apiKey (string, optional) | `shodan(ip_address)` |
| `threatBook` | ThreatBook query | queryValue (string), queryType (string), apiKey (string, optional) | `threatBook(ip, "ip")` |

#### LLM Plugin (optional builtin)
| Plugin | Function | Parameters | Example |
|--------|----------|------------|---------|
| `llmCall` | Single-shot LLM call (OpenAI-compatible API) | systemPrompt (string, required), userMessage (string, optional), model (string, optional), maxTokens (int, optional) | `llmCall("You are a summarizer.", "Summarize in one sentence.")` |

**Note:** The `llmCall` plugin is only registered when `llm_api_key` is set in `config.yaml`. API key and base URL are read from config, not from plugin arguments. Example config:

```yaml
llm_api_key: "sk-..."           # required to enable llmCall
llm_base_url: "https://api.openai.com/v1"   # optional; default OpenAI
```

**Note on plugin parameter format**:
- When referencing fields in data, no need to use `_$` prefix, just use field name directly: `source_ip`
- When completely referencing all original data: `_$ORIDATA`
- When using static values, use strings directly (with quotes): `"192.168.1.0/24"`
- When using numbers, no quotes needed: `300`

## Part 6: Ruleset Best Practices

### 6.1 Complex Logic Combinations

```xml
<rule id="complex_plugin_usage" name="Complex Plugin Usage">
    <!-- Use checklist to combine multiple conditions -->
    <checklist condition="(private_ip or suspicious_country) and not excluded">
  <check id="private_ip" type="PLUGIN">isPrivateIP(source_ip)</check>
  <check id="suspicious_country" type="PLUGIN">geoMatch(source_ip, "CN")</check>
  <check id="excluded" type="PLUGIN">cidrMatch(source_ip, "10.0.0.0/8")</check>
</checklist>
    
    <!-- Data enrichment -->
    <append type="PLUGIN" field="threat_intel">virusTotal(file_hash)</append>
    <append type="PLUGIN" field="geo_info">shodan(source_ip)</append>
    
    <!-- Time-related processing -->
    <append type="PLUGIN" field="hour">hourOfDay()</append>
    <check type="PLUGIN">hourOfDay() > 22</check>
</rule>
```

### 6.2 Alert Suppression Example

Old version:
```xml
<rule id="suppression_example" name="Alert Suppression">
    <check type="EQU" field="event_type">login_failed</check>
    <check type="PLUGIN">suppressOnce(source_ip, 300, "login_brute_force")</check>
    <append field="alert_type">brute_force</append>
</rule>
```
New version:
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

### 6.3 Data Transformation Example

```xml
<rule id="data_transformation" name="Data Transformation">
    <check type="EQU" field="content_type">json</check>
    
    <!-- Parse JSON and extract fields -->
    <append type="PLUGIN" field="parsed_data">parseJSON(raw_content)</append>
    <append field="user_id">parsed_data.user.id</append>
    
    <!-- Encoding processing -->
    <append type="PLUGIN" field="encoded">base64Encode(sensitive_data)</append>
    
    <!-- Hash calculation -->
    <append type="PLUGIN" field="content_hash">hashSHA256(raw_content)</append>
</rule>
```

#### Built-in Plugin Usage Examples

##### Network Security Scenario

Input data:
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

Rule using built-in plugins:
```xml
<rule id="suspicious_connection" name="Suspicious Connection Detection">
    <!-- Check if it's external connection -->
    <check type="PLUGIN">isPrivateIP(source_ip)</check>  <!-- Source is internal -->
    <check type="PLUGIN">!isPrivateIP(dest_ip)</check>  <!-- Target is external -->
    
    <!-- Check geographic location -->
    <append type="PLUGIN" field="dest_country">geoMatch(dest_ip)</append>
    
    <!-- Add timestamp -->
    <append type="PLUGIN" field="detection_time">now()</append>
    <append type="PLUGIN" field="detection_hour">hourOfDay()</append>
    
    <!-- Calculate data exfiltration risk -->
    <check type="MT" field="bytes_sent">1000000</check>  <!-- Greater than 1MB -->
    
    <!-- Generate alert -->
    <append field="alert_type">potential_data_exfiltration</append>
    
    <!-- Query threat intelligence (if configured) -->
    <append type="PLUGIN" field="threat_intel">threatBook(dest_ip, "ip")</append>
</rule>
```

##### Threat Intelligence Detection Scenario

Demonstrating the advantages of flexible execution order: check basic conditions first, then query threat intelligence, finally make decisions based on results.

Input data:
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

Threat intelligence detection rule:
```xml
<rule id="threat_intel_detection" name="Threat Intelligence Detection">
    <!-- Step 1: Check data type, quick filtering -->
    <check type="EQU" field="datatype">external_connection</check>
   
    <!-- Step 2: Confirm target IP is public address -->
    <check type="PLUGIN">!isPrivateIP(dest_ip)</check>

    <!-- Step 3: Query threat intelligence, enrich data -->
    <append type="PLUGIN" field="threat_intel">threatBook(dest_ip, "ip")</append>
    
    <!-- Step 4: Parse threat intelligence results -->
    <append type="PLUGIN" field="threat_level">
        parseJSON(threat_intel)
    </append>
    
    <!-- Step 5: Make judgments based on threat level -->
    <checklist condition="high_threat or (medium_threat and has_data_transfer)">
        <check id="high_threat" type="EQU" field="threat_level">high</check>
        <check id="medium_threat" type="EQU" field="threat_level">medium</check>
        <check id="has_data_transfer" type="MT" field="bytes_sent">1000</check>
    </checklist>
    
    <!-- Step 6: Enrich alert information -->
    <append field="alert_title">Malicious IP Communication Detected</append>
    <append type="PLUGIN" field="ip_reputation">
        parseJSON(threat_intel.reputation_score)
    </append>
    <append type="PLUGIN" field="threat_tags">
        parseJSON(threat_intel.tags)
    </append>
    
    <!-- Step 7: Generate detailed alert (assuming custom plugin) -->
    <plugin>generateThreatAlert(_$ORIDATA, threat_intel)</plugin>
</rule>
```

#### 💡 Key Advantages Demonstration

This example demonstrates several key advantages of flexible execution order:

1. **Performance Optimization**: Execute fast checks first (datatype), avoid querying threat intelligence for all data
2. **Progressive Enhancement**: Confirm it's a public IP first, then query threat intelligence, avoid invalid queries
3. **Dynamic Decision Making**: Dynamically adjust subsequent processing based on threat intelligence return results
4. **Conditional Response**: Only execute response operations for high threat levels
5. **Data Utilization**: Fully utilize rich data returned by threat intelligence

If using fixed execution order, you cannot implement this flexible processing method of "query intelligence first, then make decisions based on results".

##### Log Analysis Scenario

Input data:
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

Log processing rule:
```xml
<rule id="log_analysis" name="Error Log Analysis">
    <check type="EQU" field="log_level">ERROR</check>
    
    <!-- Parse JSON data -->
    <append type="PLUGIN" field="parsed_body">parseJSON(request_body)</append>
    
    <!-- Parse User-Agent -->
    <append type="PLUGIN" field="browser_info">parseUA(user_agent)</append>
    
    <!-- Parse URI to extract path and query parameters -->
    <append type="PLUGIN" field="uri_info">parseURI(request_uri)</append>
    <append field="api_path">uri_info.path</append>
    <append field="query_params">uri_info.query</append>
    
    <!-- Extract error information -->
    <append type="PLUGIN" field="error_type">
        regexExtract(stack_trace, "([A-Za-z.]+Exception)")
    </append>
    
    <!-- Time processing -->
    <append type="PLUGIN" field="readable_time">tsToDate(timestamp)</append>
    <append type="PLUGIN" field="hour">hourOfDay(timestamp)</append>
    
    <!-- Data masking -->
    <mask field="message" pattern='("password"\s*:\s*")[^"]*'>$1[REDACTED]</mask>
    
    <!-- Alert suppression: same type error only alert once in 5 minutes -->
    <check type="PLUGIN">suppressOnce(error_type, 300, "error_log_analysis")</check>
    
    <!-- Generate alert (assuming custom plugin) -->
    <plugin>sendToElasticsearch(_$ORIDATA)</plugin>
</rule>
```

##### URI Parsing for API Analysis (Kubernetes Audit Example)

The `parseURI` plugin is particularly useful for analyzing API requests, such as Kubernetes audit logs:

Input data:
```json
{
  "requestURI": "/api/v1/namespaces/java-prod/pods/prod-maenginecore-5546b58ff-hv8r8/exec?stdin=false&stdout=true&stderr=true&tty=false&container=maenginecore&command=sh&command=-c&command=locale+-a"
}
```

Rule example:
```xml
<rule id="k8s_api_analysis" name="Kubernetes API Request Analysis">
    <!-- Parse URI to extract structured information -->
    <append type="PLUGIN" field="uri_parsed">parseURI(requestURI)</append>
    
    <!-- Extract path segments for analysis -->
    <append field="api_version">uri_parsed.pathSegments.1</append>
    <append field="resource_type">uri_parsed.pathSegments.2</append>
    <append field="namespace">uri_parsed.pathSegments.3</append>
    <append field="resource_name">uri_parsed.pathSegments.5</append>
    <append field="action">uri_parsed.pathSegments.6</append>
    
    <!-- Extract query parameters -->
    <append field="container_name">uri_parsed.query.container</append>
    <append field="commands">uri_parsed.query.command</append>
    
    <!-- Check for suspicious exec operations -->
    <checklist condition="exec_action and suspicious_container">
        <check id="exec_action" type="EQU" field="action">exec</check>
        <check id="suspicious_container" type="NEQ" field="container_name">expected-container</check>
    </checklist>
</rule>
```

The `parseURI` plugin returns a JSON object with the following structure:
- `path`: Full path string
- `pathSegments`: Array of path segments (e.g., `["api", "v1", "namespaces", ...]`)
- `query`: Map of query parameters (single values as strings, multiple values as arrays)
- `rawQuery`: Original query string
- `scheme`, `host`, `hostname`, `port`: If present in the URI
- `fragment`, `user`: If present in the URI

##### Data Masking and Security Processing

```xml
<root type="EXCLUDE" name="Outbound redaction">
  <rule id="data_masking">
    <mask field="request.headers.authorization"/>
    <mask field="url" pattern="(?i)([?&amp;]token=)[^&amp;#\s]+">$1[REDACTED]</mask>
    <mask field="phone_number" pattern="^(\d{3})\d{4}(\d{4})$">$1****$2</mask>
    <del>raw_sensitive_data</del>
  </rule>
</root>
```

Place this Ruleset on the branch that sends events to an external destination. A separate route can handle the raw archive. If a sensitive value also appears in `raw_log`, another field, or CEP `_sequence_events`, mask or remove those copies explicitly.

#### ⚠️ Alert Suppression Best Practices

The alert suppression plugin can prevent the same alert from triggering repeatedly in a short time.

##### suppressOnce (Old suppression plugin)

**Why do we need the ruleid parameter?**

If you don't use the `ruleid` parameter, suppression of the same key by different rules will affect each other:

```xml
<!-- Rule A: Network threat detection -->
<rule id="network_threat">
    <check type="PLUGIN">suppressOnce(source_ip, 300)</check>
</rule>

<!-- Rule B: Login anomaly detection -->  
<rule id="login_anomaly">
    <check type="PLUGIN">suppressOnce(source_ip, 300)</check>
</rule>
```

**Problem**: After Rule A triggers, Rule B will also be suppressed for the same IP!

**Correct Usage**: Use `ruleid` parameter to isolate different rules:

```xml
<!-- Rule A: Network threat detection -->
<rule id="network_threat">
    <check type="PLUGIN">suppressOnce(source_ip, 300, "network_threat")</check>
</rule>

<!-- Rule B: Login anomaly detection -->  
<rule id="login_anomaly">
    <check type="PLUGIN">suppressOnce(source_ip, 300, "login_anomaly")</check>
</rule>
```
##### suppress (New suppression plugin)

In the new suppression plugin, the time window is the first parameter, and both string and integer forms are supported, for example:
- Strings: 5m, 1h, 24h
- Integers: 300, 3600, 86400

Also, as many scenarios require using more than one data field as the suppression key, the plugin supports passing any number of fields from the second parameter onward. These fields are concatenated to form a single key, meeting the above requirement.

Note: same as the old plugin, if you do not want suppressions for the same key to interfere across different rules, include a unique alert identifier (e.g., the rule id) as part of the key from the second parameter onward.

### 6.4 Exclude Ruleset

Exclude is used to filter out data that doesn't need processing (ruleset type is EXCLUDE). Special behavior of exclude:
- When exclude rule matches, data is "not allowed to pass" (i.e., filtered out, no longer continue processing, data will be discarded)
- When all exclude rules don't match, data continues to be passed to subsequent processing

```xml
<root type="EXCLUDE" name="security_exclude" author="security_team">
    <!-- Exclude rule 1: Trusted IPs -->
    <rule id="trusted_ips">
        <check type="INCL" field="source_ip" logic="OR" delimiter="|">
            10.0.0.1|10.0.0.2|10.0.0.3
        </check>
        <append field="excluded">true</append>
    </rule>
    
    <!-- Exclude rule 2: Known benign processes -->
    <rule id="benign_processes">
        <check type="INCL" field="process_name" logic="OR" delimiter="|">
            chrome.exe|firefox.exe|explorer.exe
        </check>
        <!-- Can add multiple check conditions, all must be satisfied to be exclude filtered -->
        <check type="PLUGIN">isPrivateIP(source_ip)</check>
    </rule>
    
    <!-- Exclude rule 3: Internal test traffic -->
    <rule id="test_traffic">
        <check type="INCL" field="user_agent">internal-testing-bot</check>
        <check type="PLUGIN">cidrMatch(source_ip, "192.168.100.0/24")</check>
    </rule>
</root>
```

## 🚨 Part 7: Real-World Case Studies

### 7.1 Case Study 1: APT Attack Detection

Complete APT attack detection ruleset (using built-in plugins and hypothetical custom plugins):

```xml
<root type="DETECTION" name="apt_detection_suite" author="threat_hunting_team">
    <!-- Rule 1: PowerShell Empire Detection -->
    <rule id="powershell_empire" name="PowerShell Empire C2 Detection">
        <!-- Flexible order: enrichment before detection -->
        <append type="PLUGIN" field="decoded_cmd">base64Decode(command_line)</append>
        
        <!-- Check process name -->
        <check type="INCL" field="process_name">powershell</check>
        
        <!-- Detect Empire characteristics -->
        <check type="INCL" field="decoded_cmd" logic="OR" delimiter="|">
            System.Net.WebClient|DownloadString|IEX|Invoke-Expression
        </check>
        
        <!-- Detect encoded commands -->
        <check type="INCL" field="command_line">-EncodedCommand</check>
        
        <!-- Network connection detection -->
        <threshold group_by="hostname" range="10m">3</threshold>
        
        <!-- Threat intelligence query -->
        <append type="PLUGIN" field="c2_url">
            regexExtract(decoded_cmd, "https?://[^\\s]+")
        </append>
        
        <!-- Generate IoC -->
        <append field="ioc_type">powershell_empire_c2</append>
        <append type="PLUGIN" field="ioc_hash">hashSHA256(decoded_cmd)</append>
        
        <!-- Automatic response (hypothetical custom plugin) -->
        <plugin>isolateHost(hostname)</plugin>
        <plugin>extractAndShareIoCs(_$ORIDATA)</plugin>
    </rule>
    
    <!-- Rule 2: Lateral Movement Detection -->
    <rule id="lateral_movement" name="Lateral Movement Detection">
        <!-- Multiple lateral movement technique detection -->
        <checklist condition="(wmi_exec or psexec or rdp_brute) and not internal_scan">
            <!-- WMI execution -->
            <check id="wmi_exec" type="INCL" field="process_name">wmic.exe</check>
            <!-- PsExec -->
            <check id="psexec" type="INCL" field="service_name">PSEXESVC</check>
            <!-- RDP brute force -->
            <check id="rdp_brute" type="EQU" field="event_id">4625</check>
            <!-- Exclude internal scanning -->
            <check id="internal_scan" type="PLUGIN">
                isPrivateIP(source_ip)
            </check>
        </checklist>
        
        <!-- Time window detection -->
        <threshold group_by="source_ip,dest_ip" range="30m">5</threshold>
        
        <!-- Risk scoring (hypothetical custom plugin) -->
        <append type="PLUGIN" field="risk_score">
            calculateLateralMovementRisk(ORIDATA)
        </append>
        
        <plugin>updateAttackGraph(source_ip, dest_ip)</plugin>
    </rule>
    
    <!-- Rule 3: Data Exfiltration Detection -->
    <rule id="data_exfiltration" name="Data Exfiltration Detection">
        <!-- First check if accessing sensitive data -->
        <check type="INCL" field="file_path" logic="OR" delimiter="|">
            /etc/passwd|/etc/shadow|.ssh/|.aws/credentials
        </check>

        <!-- Check outbound behavior -->
        <check type="PLUGIN">!isPrivateIP(dest_ip)</check>
        
        <!-- Abnormal transfer detection -->
        <threshold group_by="source_ip" range="1h" count_type="SUM" 
                   count_field="bytes_sent">1073741824</threshold>  <!-- 1GB -->
        
        <!-- DNS tunnel detection (hypothetical custom plugin) -->
        <checklist condition="dns_tunnel_check">
            <check id="dns_tunnel_check" type="PLUGIN">
                detectDNSTunnel(dns_queries)
            </check>
        </checklist>
        
        <!-- Generate alert -->
        <append field="alert_severity">critical</append>
        <append type="PLUGIN" field="data_classification">
            classifyData(file_path)
        </append>
        
        <plugin>blockDataTransfer(source_ip, dest_ip)</plugin>
        <plugin>triggerIncidentResponse(_$ORIDATA)</plugin>
    </rule>
</root>
```

### 7.2 Case Study 2: Real-Time Financial Fraud Detection

```xml
<root type="DETECTION" name="fraud_detection_system" author="risk_team">
    <!-- Rule 1: Account Takeover Detection -->
    <rule id="account_takeover" name="Account Takeover Detection">
        <!-- Real-time device fingerprinting (hypothetical custom plugin) -->
        <append type="PLUGIN" field="device_fingerprint">
            generateFingerprint(user_agent, screen_resolution, timezone)
        </append>
        
        <!-- Check device changes (hypothetical custom plugin) -->
        <check type="PLUGIN">
            isNewDevice(user_id, device_fingerprint)
        </check>
        
        <!-- Geographic location anomaly (hypothetical custom plugin) -->
        <append type="PLUGIN" field="geo_distance">
            calculateGeoDistance(user_id, current_ip, last_ip)
        </append>
        <check type="MT" field="geo_distance">500</check>  <!-- 500km -->
        
        <!-- Behavioral pattern analysis (hypothetical custom plugin) -->
        <append type="PLUGIN" field="behavior_score">
            analyzeBehaviorPattern(user_id, recent_actions)
        </append>
        
        <!-- Transaction speed detection -->
        <threshold group_by="user_id" range="10m">5</threshold>
        
        <!-- Risk decision (hypothetical custom plugin) -->
        <append type="PLUGIN" field="risk_decision">
            makeRiskDecision(behavior_score, geo_distance, device_fingerprint)
        </append>
        
        <!-- Real-time intervention (hypothetical custom plugin) -->
        <plugin>requireMFA(user_id, transaction_id)</plugin>
        <plugin>notifyUser(user_id, "suspicious_activity")</plugin>
    </rule>
    
    <!-- Rule 2: Money Laundering Detection -->
    <rule id="money_laundering" name="Money Laundering Detection">
        <!-- Smurfing-layering-integration pattern (hypothetical custom plugin) -->
        <checklist condition="structuring or layering or integration">
            <!-- Structuring -->
            <check id="structuring" type="PLUGIN">
                detectStructuring(user_id, transaction_history)
            </check>
            <!-- Layering -->
            <check id="layering" type="PLUGIN">
                detectLayering(account_network, transaction_flow)
            </check>
            <!-- Integration -->
            <check id="integration" type="PLUGIN">
                detectIntegration(merchant_category, transaction_pattern)
            </check>
        </checklist>
        
        <!-- Correlation analysis (hypothetical custom plugin) -->
        <append type="PLUGIN" field="network_risk">
            analyzeAccountNetwork(user_id, connected_accounts)
        </append>
        
        <!-- Cumulative amount monitoring -->
        <threshold group_by="account_cluster" range="7d" count_type="SUM"
                   count_field="amount">1000000</threshold>
        
        <!-- Compliance reporting (hypothetical custom plugin) -->
        <append type="PLUGIN" field="sar_report">
            generateSAR(_$ORIDATA)  <!-- Suspicious Activity Report -->
        </append>
        
        <plugin>freezeAccountCluster(account_cluster)</plugin>
        <plugin>notifyCompliance(sar_report)</plugin>
    </rule>
</root>
```

### 7.3 Case Study 3: Zero Trust Security Architecture

```xml
<root type="DETECTION" name="zero_trust_security" author="security_architect">
    <!-- Rule 1: Continuous Authentication -->
    <rule id="continuous_auth" name="Continuous Authentication">
        <!-- Verify on every request -->
        <check type="NOTNULL" field="auth_token"></check>
        
        <!-- Validate token (hypothetical custom plugin) -->
        <check type="PLUGIN">validateToken(auth_token)</check>
        
        <!-- Context awareness (hypothetical custom plugin) -->
        <append type="PLUGIN" field="trust_score">
            calculateTrustScore(
                user_id,
                device_trust,
                network_location,
                behavior_baseline,
                time_of_access
            )
        </append>
        
        <!-- Dynamic permission adjustment -->
        <checklist condition="low_trust or anomaly_detected">
            <check id="low_trust" type="LT" field="trust_score">0.7</check>
            <check id="anomaly_detected" type="PLUGIN">
                detectAnomaly(current_behavior, baseline_behavior)
            </check>
        </checklist>
        
        <!-- Micro-segmentation policy (hypothetical custom plugin) -->
        <append type="PLUGIN" field="allowed_resources">
            applyMicroSegmentation(trust_score, requested_resource)
        </append>
        
        <!-- Real-time policy enforcement (hypothetical custom plugin) -->
        <plugin>enforcePolicy(user_id, allowed_resources)</plugin>
        <plugin>logZeroTrustDecision(_$ORIDATA)</plugin>
    </rule>
    
    <!-- Rule 2: Device Trust Assessment -->
    <rule id="device_trust" name="Device Trust Assessment">
        <!-- Device health check (hypothetical custom plugin) -->
        <append type="PLUGIN" field="device_health">
            checkDeviceHealth(device_id)
        </append>
        
        <!-- Compliance validation (hypothetical custom plugin) -->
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
        
        <!-- Certificate validation (hypothetical custom plugin) -->
        <check type="PLUGIN">
            validateDeviceCertificate(device_cert)
        </check>
        
        <!-- Trust scoring (hypothetical custom plugin) -->
        <append type="PLUGIN" field="device_trust_score">
            calculateDeviceTrust(_$ORIDATA)
        </append>
        
        <!-- Access decision (hypothetical custom plugin) -->
        <plugin>applyDevicePolicy(device_id, device_trust_score)</plugin>
    </rule>
</root>
```

## 📖 Part 8: Syntax Reference Manual

### 8.1 Ruleset Structure

#### Root Element `<root>`
```xml
<root type="DETECTION|EXCLUDE" name="ruleset_name" author="author">
    <!-- Rule list -->
</root>
```

| Attribute | Required | Description | Default |
|-----------|----------|-------------|---------|
| type | No | Ruleset type, DETECTION type passes through after match, EXCLUDE doesn't pass through after match | DETECTION |
| name | No | Ruleset name | - |
| author | No | Author information | - |

#### Rule Element `<rule>`
```xml
<rule id="unique_identifier" name="rule_description">
    <!-- Operation list: execute in order of appearance -->
</rule>
```

| Attribute | Required | Description |
|-----------|----------|-------------|
| id | Yes | Unique rule identifier |
| name | No | Human-readable rule description |

#### Multiple Rules Relationship

When a ruleset contains multiple `<rule>` elements, they have an **OR relationship**:

**Core Concept:**
- **Independent Evaluation**: Each rule is evaluated independently against the input data
- **OR Logic**: If ANY rule matches, a data record is generated and passed downstream
- **Multiple Matches**: Multiple rules can match the same data, generating multiple records
- **No Sequential Dependencies**: Rules do not depend on each other's processing results

**Execution Flow:**
1. **Parallel Evaluation**: All rules in the ruleset are evaluated against the same input data
2. **Match Detection**: Each rule that matches generates a separate data record
3. **Data Generation**: Each matched rule creates its own output with its specific enrichments
4. **Downstream Flow**: All generated records are passed to the next component in the data flow

**Example:**
```xml
<root type="DETECTION" name="multi_rule_example">
    <!-- Rule 1: Detects admin logins -->
    <rule id="admin_login">
        <check type="EQU" field="username">admin</check>
        <append field="alert_type">admin_login</append>
        <append field="severity">high</append>
    </rule>
    
    <!-- Rule 2: Detects failed logins -->
    <rule id="failed_login">
        <check type="EQU" field="result">failure</check>
        <append field="alert_type">failed_login</append>
        <append field="severity">medium</append>
    </rule>
    
    <!-- Rule 3: Detects unusual time access -->
    <rule id="unusual_time">
        <check type="MT" field="hour">22</check>
        <append field="alert_type">unusual_time</append>
        <append field="severity">low</append>
    </rule>
</root>
```

**Input Data:**
```json
{"username": "admin", "result": "success", "hour": 23}
```

**Output:**
- Rule 1 matches → generates: `{"username": "admin", "result": "success", "hour": 23, "alert_type": "admin_login", "severity": "high"}`
- Rule 3 matches → generates: `{"username": "admin", "result": "success", "hour": 23, "alert_type": "unusual_time", "severity": "low"}`

**Key Points:**
- **Independent Processing**: Each rule processes the original input data independently
- **Multiple Outputs**: One input can generate multiple output records
- **No Data Sharing**: Rules cannot share data modifications with each other
- **Performance**: All rules are evaluated, so rule order doesn't affect performance

### 8.2 Check Operations

#### Independent Check `<check>`
```xml
<check type="type" field="field_name" logic="OR|AND" delimiter="separator">
    value
</check>
```

| Attribute | Required | Description | Applicable Scenarios |
|-----------|----------|-------------|---------------------|
| type | Yes | Check type | All |
| field | Conditional | Field name (optional for PLUGIN type) | Required for non-PLUGIN types |
| logic | No | Multi-value logic | When using delimiter |
| delimiter | Conditional | Value separator | Required when using logic |
| id | Conditional | Node identifier | Required when using condition in checklist |

#### Check List `<checklist>`
```xml
<checklist condition="logical_expression">
    <check id="a" ...>...</check>
    <check id="b" ...>...</check>
</checklist>
```

| Attribute | Required | Description |
|-----------|----------|-------------|
| condition | No | Logical expression (e.g., `a and (b or c)`) |

### 8.3 Complete List of Check Types

#### String Matching Types
| Type | Description | Case Sensitive | Example |
|------|-------------|----------------|---------|
| EQU | Exact equality | Insensitive | `<check type="EQU" field="status">active</check>` |
| NEQ | Exact inequality | Insensitive | `<check type="NEQ" field="status">inactive</check>` |
| INCL | Contains substring | Sensitive | `<check type="INCL" field="message">error</check>` |
| NI | Doesn't contain substring | Sensitive | `<check type="NI" field="message">success</check>` |
| START | Starts with | Sensitive | `<check type="START" field="path">/admin</check>` |
| END | Ends with | Sensitive | `<check type="END" field="file">.exe</check>` |
| NSTART | Doesn't start with | Sensitive | `<check type="NSTART" field="path">/public</check>` |
| NEND | Doesn't end with | Sensitive | `<check type="NEND" field="file">.txt</check>` |

#### Case-Insensitive Types
| Type | Description | Example |
|------|-------------|---------|
| NCS_EQU | Case-insensitive equality | `<check type="NCS_EQU" field="protocol">HTTP</check>` |
| NCS_NEQ | Case-insensitive inequality | `<check type="NCS_NEQ" field="method">get</check>` |
| NCS_INCL | Case-insensitive contains | `<check type="NCS_INCL" field="header">Content-Type</check>` |
| NCS_NI | Case-insensitive doesn't contain | `<check type="NCS_NI" field="useragent">bot</check>` |
| NCS_START | Case-insensitive starts with | `<check type="NCS_START" field="domain">WWW.</check>` |
| NCS_END | Case-insensitive ends with | `<check type="NCS_END" field="email">.COM</check>` |
| NCS_NSTART | Case-insensitive doesn't start with | `<check type="NCS_NSTART" field="url">HTTP://</check>` |
| NCS_NEND | Case-insensitive doesn't end with | `<check type="NCS_NEND" field="filename">.EXE</check>` |

#### Numeric Comparison Types
| Type | Description | Example |
|------|-------------|---------|
| MT | Greater than | `<check type="MT" field="score">80</check>` |
| LT | Less than | `<check type="LT" field="age">18</check>` |

#### Null Value Check Types
| Type | Description | Example |
|------|-------------|---------|
| ISNULL | Field is null | `<check type="ISNULL" field="optional_field"></check>` |
| NOTNULL | Field is not null | `<check type="NOTNULL" field="required_field"></check>` |

#### Advanced Matching Types
| Type | Description | Example |
|------|-------------|---------|
| REGEX | Regular expression | `<check type="REGEX" field="ip">^\d+\.\d+\.\d+\.\d+$</check>` |
| PLUGIN | Plugin function (supports `!` negation) | `<check type="PLUGIN">isValidEmail(email)</check>` |

### 8.4 Frequency Detection

#### Threshold Detection `<threshold>`
```xml
<threshold group_by="field1,field2" range="time_range"
           count_type="SUM|CLASSIFY" count_field="statistical_field" local_cache="true|false">threshold value</threshold>
```

| Attribute | Required | Description | Example |
|-----------|----------|-------------|---------|
| group_by | Yes | Grouping fields | `source_ip,user_id` |
| range | Yes | Time range | `5m`, `1h`, `24h` |
| value | Yes | Threshold | `10` |
| count_type | No | Count type | Default: count, `SUM`: sum, `CLASSIFY`: deduplication count |
| count_field | Conditional | Statistical field | Required when using SUM/CLASSIFY |
| local_cache | No | Use local cache | `true` or `false` |

### 8.5 Data Processing Operations

#### Field Append `<append>`
```xml
<append field="field_name" type="PLUGIN">value or plugin call</append>
```

| Attribute | Required | Description |
|-----------|----------|-------------|
| field | Yes | Field name to add |
| type | No | Append type (`PLUGIN` indicates plugin call) |

#### Field Delete `<del>`
```xml
<del>field1,field2,field3</del>
```

#### Plugin Execution `<plugin>`
```xml
<plugin>plugin_function(parameter1, parameter2)</plugin>
```

#### Field Modify `<modify>`
```xml
<modify field="field_name">value</modify>
```

- Use to update an existing field or replace the entire record.
- Two modes are supported via the optional `type` attribute:
  - Empty (literal assignment, default): assign the literal body text to `field`.
  - `PLUGIN`: execute a plugin and use its return value to set specified `field` or replace the entire record(only when `field` is undefined).

Syntax (PLUGIN mode):
```xml
<!-- Assign plugin result to a field -->
<modify type="PLUGIN" field="risk_score">calculateRisk(amount, user.daily_limit)</modify>

<!-- Replace entire data with plugin result (must return a map) -->
<modify type="PLUGIN">transformRecord(_$ORIDATA)</modify>
```

#### Field Redaction `<mask>`

Use `<mask>` directly under `<rule>` to overwrite an existing field in the outgoing event. Operations run in document order. The required `field` attribute takes an object path. Use dots for nesting and `\.` for literal dots in keys. The body sets the replacement text and defaults to `[REDACTED]` when omitted or blank.

- Omit `pattern` to overwrite the entire value. Set `pattern` to replace every match in a string using Go's RE2 syntax. The replacement supports `$1` and `${name}` capture references. Patterns are validated before publishing.
- Missing and `null` values are left as-is. In pattern mode a string with no matches stays as-is, while non-string values are replaced with `[REDACTED]`. If a nested path encounters a non-object value such as a string or an array, HUB redacts that value in full.
- An `EXCLUDE` rule with a mask and no checks transforms and passes the event. Later rules in that Ruleset see the redacted fields. An `EXCLUDE` rule with checks still drops the event when all its checks pass.

### 8.6 Field Access Syntax

#### Basic Access
- **Direct field**: `field_name`
- **Nested field**: `parent.child.grandchild`
- **Array index**: `array.#0.field` (access first element)

#### Dynamic Reference (_$ prefix)
- **Field reference**: `_$field_name`
- **Nested reference**: `_$parent.child.field`
- **Original data**: `_$ORIDATA`
- **Array index**: `_$array.#0.field` (access first element)

#### Example Comparison
```xml
<!-- Static value -->
<check type="EQU" field="status">active</check>

<!-- Dynamic value -->
<check type="EQU" field="status">_$expected_status</check>

<!-- Nested field -->
<check type="EQU" field="user.profile.role">admin</check>

<!-- Dynamic nested -->
<check type="EQU" field="current_level">_$config.min_level</check>
```

### 8.7 Performance Optimization Recommendations

#### Operation Order Optimization
```xml
<!-- Recommended: High-performance operations first -->
<rule id="optimized">
    <check type="NOTNULL" field="required"></check>     <!-- Fastest -->
    <check type="EQU" field="type">target</check>       <!-- Fast -->
    <check type="INCL" field="message">keyword</check>  <!-- Medium -->
    <check type="REGEX" field="data">pattern</check>    <!-- Slow -->
    <check type="PLUGIN">complex_check()</check>        <!-- Slowest -->
</rule>
```

#### Threshold Configuration Optimization
```xml
<!-- Use local cache to improve performance -->
<threshold group_by="user_id" range="5m" local_cache="true">10</threshold>

<!-- Avoid overly large time windows -->
<threshold group_by="ip" range="1h">1000</threshold>  <!-- Don't exceed 24h -->
```

### 8.8 Common Errors and Solutions

#### XML Syntax Errors
```xml
<!-- Error: Special characters not escaped -->
<check type="INCL" field="xml"><tag>value</tag></check>

<!-- Correct: Use CDATA -->
<check type="INCL" field="xml"><![CDATA[<tag>value</tag>]]></check>
```

#### Logic Errors
```xml
<!-- Error: Reference non-existent id in condition -->
<checklist condition="a and b">
    <check type="EQU" field="status">active</check>  <!-- Missing id -->
</checklist>

<!-- Correct -->
<checklist condition="a and b">
    <check id="a" type="EQU" field="status">active</check>
    <check id="b" type="NOTNULL" field="user"></check>
</checklist>
```

#### Performance Issues
```xml
<!-- Problem: Directly use plugin on large amounts of data -->
<rule id="slow">
    <check type="PLUGIN">expensive_check(_$ORIDATA)</check>
</rule>

<!-- Optimization: Filter first, then process -->
<rule id="fast">
    <check type="EQU" field="type">target</check>
    <check type="PLUGIN">expensive_check(_$ORIDATA)</check>
</rule>
```

### 8.9 Debugging Tips

#### 1. Use append to track execution flow
```xml
<rule id="debug_flow">
    <append field="_debug_step1">check started</append>
    <check type="EQU" field="type">target</check>
    
    <append field="_debug_step2">check passed</append>
   <threshold group_by="user" range="5m">10</threshold>
    
    <append field="_debug_step3">threshold passed</append>
    <!-- Final data will contain all debug fields, showing execution flow -->
</rule>
```

### 8.10 Iterator `<iterator>`

#### Basic Syntax
```xml
<iterator type="ANY|ALL" field="array_field_path" variable="iteration_variable">
    <!-- Inner nodes can include: check / threshold / checklist -->
    ...
</iterator>
```

#### Attributes
| Attribute | Required | Description |
|-----------|----------|-------------|
| type | Yes | Evaluation: `ANY` passes if any element matches; `ALL` passes only if all elements match |
| field | Yes | Array field path to iterate; supports native arrays or JSON string arrays |
| variable | Yes | Iteration variable name; must start with letter/underscore, contain only letters/digits/underscores; must not conflict with internal prefixes or reserved names (e.g., `_$`, `ORIDATA`) |

#### Iteration Context and Field Access
- Within the iterator body, the default context is replaced with `{variable: current_element}`.
- In child nodes (`<check>`/`<threshold>`/`<checklist>`), access the current element via the iteration variable:
  - Object element: `proc.name`, `item.value`
  - Scalar element (e.g., string): use the variable directly: `_ip`

#### Supported Data Types
- `[]interface{}`, `[]string`, `[]map[string]interface{}`
- String whose content is a JSON array (auto-parsed)

#### Result Evaluation
- `ANY`: Return true if any element passes the inner checks as a whole
- `ALL`: Return true only if all elements pass; otherwise false

#### Example
```xml
<iterator type="ANY" field="ips" variable="_ip">
    <check type="PLUGIN">!isPrivateIP(_ip)</check>
</iterator>
```

#### 2. Test single rule
Create a ruleset containing only the rule to be tested:
```xml
<root type="DETECTION" name="test_single_rule">
    <rule id="test_rule">
        <!-- Your test rule -->
    </rule>
</root>
```

#### 3. Verify field access
Use append to verify if fields are correctly obtained:
```xml
<rule id="verify_fields">
    <append field="debug_nested">_$user.profile.settings.theme</append>
    <append field="debug_array">_$items.0.name</append>
    <!-- Check debug field values in output -->
</rule>
```

## Part 9: Custom Plugin Development

### 9.1 Plugin Classification

#### By Runtime Method
- **Local Plugin**: Built-in plugins compiled into the program, highest performance
- **Yaegi Plugin**: Dynamic plugins running with Yaegi interpreter, **supports stateful and init functions**

#### By Return Type
- **Check Node Plugin**: returns `(bool, error)` for use in `<check type="PLUGIN">`, `<append type="PLUGIN">` and `<plugin>`.
- **Other Plugin**: returns `(interface{}, bool, error)`, used in `<append type="PLUGIN">` and `<plugin>`, if the second parameter returns false, then the Append action will not be executed.

### 9.2 Plugin Syntax

#### Basic Syntax
```xml
<!-- Check type plugin -->
<check type="PLUGIN">pluginName(param1, param2, ...)</check>

<!-- Data processing plugin -->
<append type="PLUGIN" field="field_name">pluginName(param1, param2, ...)</append>

<!-- Execute operation plugin -->
<plugin>pluginName(param1, param2, ...)</plugin>
```

#### Parameter Types
- **String**: `"value"` or `'value'`
- **Number**: `123` or `123.45`
- **Boolean**: `true` or `false`
- **Field reference**: `field_name` or `parent.child.field`
- **Original data**: `_$ORIDATA` (only one that needs _$ prefix)

#### Negation Syntax
Check type plugins support negation prefix:
```xml
<check type="PLUGIN">!isPrivateIP(source_ip)</check>
```

### 9.3 Plugin Function Signatures

#### Check Type Plugin
```go
package plugin

import (
    "errors"
    "fmt"
)

// Eval function must return (bool, error)
func Eval(args ...interface{}) (bool, error) {
    if len(args) == 0 {
        return false, errors.New("plugin requires at least one argument")
    }
    
    // Parameter processing
    data := args[0]
    
    // Plugin logic
    if someCondition {
        return true, nil
    }
    
    return false, nil
}
```

#### Data Processing Plugin
```go
package plugin

import (
    "errors"
    "fmt"
)

// Eval function must return (interface{}, bool, error)
func Eval(args ...interface{}) (interface{}, bool, error) {
    if len(args) == 0 {
        return nil, false, errors.New("plugin requires at least one argument")
    }
    
    // Parameter processing
    input := args[0]
    
    // Data processing logic
    result := processData(input)
    
    return result, true, nil
}
```

### 9.4 Stateful Features of Yaegi Plugins

Yaegi v2 requires a writable temporary directory during load. Verification skips package initialization. Manual tests run initializers and may write to Redis or call external services. See [migration notes and benchmarks](yaegi-v2-migration.md).

Use `flag.Lookup("config_root")` to read the configured HUB directory. Each plugin has its own copy, so changing this flag cannot affect HUB or other plugins.

#### State Maintenance Mechanism
```go
// Yaegi plugins support global variables and init functions
var (
    cache = make(map[string]interface{})
    cacheMutex sync.RWMutex
    lastUpdate time.Time
)

// init function executes when plugin loads
func init() {
    // Initialize cache
    refreshCache()
}

// Stateful Eval function
func Eval(key string) (interface{}, bool, error) {
    cacheMutex.RLock()
    if value, exists := cache[key]; exists {
        cacheMutex.RUnlock()
        return value, true, nil
    }
    cacheMutex.RUnlock()
    
    // Calculate and cache result
    result := computeResult(key)
    cacheMutex.Lock()
    cache[key] = result
    cacheMutex.Unlock()
    
    return result, true, nil
}
```

### 9.5 Hub Redis API for Yaegi Plugins

Yaegi custom plugins can use the Hub-initialized Redis connection through a controlled API. Plugins cannot import `AgentSmith-HUB/common` or third-party Redis clients directly. When Redis state is needed, import:

```go
import hubredis "AgentSmith-HUB/pluginapi/redis"
```

Every Redis key is automatically scoped with the plugin namespace:

```text
plugin:<pluginName>:<key>
```

For example, if plugin `riskCache` calls `hubredis.Set("user:alice", "high", 3600)`, the actual Redis key is `plugin:riskCache:user:alice`. Empty keys return an error.

#### Available Functions

| Function | Description |
|----------|-------------|
| `Get(key string) (string, error)` | Read a string value |
| `Set(key string, value interface{}, expiration int) (string, error)` | Write a value; `expiration` is seconds, `0` means no expiration |
| `SetNX(key string, value interface{}, expiration int) (bool, error)` | Write only when the key does not exist; useful for dedupe, suppression, and lightweight locks |
| `Incr(key string) (int64, error)` | Increment a counter by 1 |
| `IncrBy(key string, value int64) (int64, error)` | Increment a counter by the specified value |
| `Del(key string) error` | Delete a key |
| `Expire(key string, expiration int) error` | Set key expiration in seconds |
| `HSet(key, field string, value interface{}) error` | Write a Hash field |
| `HGet(key, field string) (string, error)` | Read a Hash field |
| `HGetAll(key string) (map[string]string, error)` | Read a full Hash |
| `HDel(key, field string) error` | Delete a Hash field |
| `LPush(key string, value interface{}, maxLen int64) error` | Push to the head of a List; when `maxLen > 0`, trim to that length |
| `LRange(key string, start, stop int64) ([]string, error)` | Read a List range |
| `SAdd(key string, member interface{}) (int64, error)` | Add a Set member |
| `SRem(key string, member interface{}) (int64, error)` | Remove a Set member |
| `SMembers(key string) ([]string, error)` | Read all Set members |
| `ZAdd(key string, score float64, member interface{}) (int64, error)` | Add a Sorted Set member |
| `ZRevRange(key string, start, stop int64) ([]string, error)` | Read a Sorted Set by descending score |
| `ZRemRangeByRank(key string, start, stop int64) (int64, error)` | Remove Sorted Set members by rank range |
| `ZRemRangeByScore(key string, min, max string) (int64, error)` | Remove Sorted Set members by score range |

#### Example: Cross-node Dedupe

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

    // true means first occurrence; false means it already appeared within the TTL window.
    return hubredis.SetNX(key, 1, ttl)
}
```

#### Boundaries

To prevent custom plugins from scanning or modifying global Hub state, `Keys`, `Eval`, Pub/Sub, Pipeline, and the raw Redis client are not exposed to Yaegi plugins. If a new Redis operation is needed, prefer adding a narrow namespace-protected function to `hubredis`.

### 9.6 Plugin Limitations
- Only the Go standard library can be used, no third-party packages;
- `AgentSmith-HUB/pluginapi/redis` is also allowed for the controlled Redis API;
- A function named `Eval` must be defined, and the package must be a plugin;
- The function return value must strictly match the requirements.

### 9.7 Example Plugin: Feishu (Lark) Urgent Alert (pushUrentAlertByLark)

`config/plugin/pushUrentAlertByLark.go` is a reference plugin bundled with HUB. It pushes alert events to a Feishu (Lark) group chat as an **interactive card** and optionally triggers an **urgent phone call** outside of quiet hours.

#### Features

- **Interactive card message**: When `args[0]` is a `map[string]interface{}`, an interactive card (`msg_type: interactive`) is built automatically. When `args[0]` is a plain string, it falls back to a text message for backward compatibility.
- **Card header color**: Automatically mapped from the `harm_level` field (`critical` → red, `high/medium` → orange, `low/basic` → yellow, otherwise → blue).
- **Field priority**: Key fields (harm level, alert level, timestamp, hostname, process, command line, etc.) are shown first in a fixed order; remaining fields are appended alphabetically; `alert_detail` is always placed in its own section at the bottom.
- **Blank value filtering**: Fields whose value is an empty string, `"-"`, `"-5"`, or `"null"` are silently skipped to keep the card clean.
- **Phone call quiet window**: No phone call is placed when the current CST hour falls within `[phonetimeleft, phonetimeright)`. The server clock is always converted to CST (UTC+8) to avoid timezone mismatches. Outside the quiet window, two phone alerts are sent (10 seconds apart).
- **Error capture**: Push failures and phone call failures both return detailed error messages including the Feishu API `code` and `msg` for easy debugging.

#### Plugin Parameters

| Position | Type | Description |
|----------|------|-------------|
| `args[0]` | `map[string]interface{}` or `string` | Alert data (map → interactive card, string → text message) |
| `args[1]` | `string` | Feishu application `app_id` |
| `args[2]` | `string` | Feishu application `app_secret` |
| `args[3]` | `string` | Target group `chat_id` (`receive_id_type=chat_id`) |
| `args[4]` | `int` | Quiet window start hour (inclusive, CST), e.g. `9` for 09:00 |
| `args[5]` | `int` | Quiet window end hour (exclusive, CST), e.g. `18` for 18:00 |
| `args[6]` | `string` | Called user's Feishu `open_id` |

#### Usage in a Ruleset

```xml
<rule id="lark_urgent_alert" name="Feishu Urgent Alert">
    <!-- Only trigger for high-severity alerts -->
    <check type="INCL" field="harm_level" logic="OR" delimiter="|">critical|high</check>

    <!-- Suppression: at most one alert per host+rule per 5 minutes -->
    <check type="PLUGIN">suppress("5m", "lark_urgent", hostname, rule_name)</check>

    <!-- Push Feishu card + phone alert (quiet window 09:00–18:00 CST) -->
    <plugin>pushUrentAlertByLark(_$ORIDATA, "cli_xxx", "your_app_secret", "oc_xxx", 9, 18, "ou_xxx")</plugin>
</rule>
```

#### Card Appearance

```
┌──────────────────────────────────────────┐
│ 🚨 Sensitive file read detected      🟠  │
├──────────────────────────────────────────┤
│ harm_level:   medium                     │
│ alert_level:  high                       │
│ data_type:    PROCESS                    │
│ timestamp:    1712650000                 │
│ hostname:     prod-node-01               │
│ username:     root                       │
│ exe:          cat                        │
│ argv:         cat /etc/shadow            │
│ pid:          12345                      │
│ rule_name:    sensitive_file_read        │
├──────────────────────────────────────────┤
│ Alert Detail                             │
│ /etc/shadow accessed by unauthorised...  │
└──────────────────────────────────────────┘
```

## Summary

Remember the core philosophy: **Combine as needed, arrange flexibly**. Based on your specific requirements, freely combine various operations to create the most suitable rules.

Happy using! 🚀
