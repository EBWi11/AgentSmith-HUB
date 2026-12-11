<p align="center">
  <img src="web/public/agentsmith-hub-logo.png" alt="AgentSmith-HUB" width="543">
</p>

[![GitHub release](https://img.shields.io/github/v/release/EBWi11/AgentSmith-HUB)](https://github.com/EBWi11/AgentSmith-HUB/releases)
[![License](https://img.shields.io/badge/license-Apache%202.0%20with%20Commons%20Clause-blue)](./LICENSE)


**AgentSmith-HUB is a Security Data Pipeline Platform (SDPP) with a real-time rules engine and in-stream LLM agents.**

Detect intrusions, normalize and enrich security events, and send alerts to agents for triage in the same pipeline.

[Docker quick start](#quick-start-with-docker-compose) · [Documentation](#documentation) · [中文指南](docs/agentsmith-hub-guide-zh.md)

![HUB overview with pipeline activity, cluster health, and project topology](docs/png/Dashboard.png)

---

## Why AgentSmith-HUB?

Security teams can normalize, enrich, correlate, and route logs and alerts as they arrive.

- **Real-time detection** — Write detections and data transformations in readable XML
- **Reproducible performance** — Published, script-reproducible benchmarks on the Loghub Linux corpus: six workloads from pure pass-through to a 12-rule combined pipeline, run under pinned cgroup limits with byte-exact output verification and per-CPU efficiency reported next to wall-clock throughput.
- **All-in-one pipeline** — Input, normalization, enrichment, correlation, and output in one flow; no more glue scripts between Kafka, ES, ClickHouse, and “rule engines”
- **First-class CEP** — Detect ordered event sequences, absence patterns, and multi-source correlations over time with `<sequence>`, `<threshold>`, `<iterator>`, and `<checklist>`
- **LLM agents in the stream** — Drop LLM-powered agents into the same pipeline for alert triage, enrichment, rule authoring, and auto-whitelisting
- **Comment-to-memory learning loop** — Convert reviewer comments from Agent Tools Logs into durable `memory_notes`, auto-commit updates, and continuously improve agent behavior
- **Skills system** — Attach knowledge bases and operational tools to agents via Skills, with progressive disclosure so prompts stay small and fast
- **Rich plugin ecosystem** — Threat intel (VirusTotal, ThreatBook, Shodan), GeoIP, encoding, regex, time/window helpers, LLM calls, and more
- **Production features out of the box** — Cluster mode, health checks, daily stats, sample data, Push Changes / review workflow, and a modern Web UI for rule and project orchestration

### Who is this for?

- **SOC / CERT / CSIRT teams** that want an opinionated place to run detections, triage alerts, and reduce false positives without building their own engine from scratch.
- **Detection engineers / threat hunters** who care about CEP, thresholds, and precise control over when an alert fires (and when it must not).
- **Security platform / data teams** who already own Kafka / ES / ClickHouse and want a thin, fast, open platform to orchestrate security data flows and LLM-powered analysis.

## How It Works

AgentSmith-HUB uses a straightforward pipeline model:

```
INPUT (Kafka / SLS / ...) → RULESET / AGENT → RULESET / AGENT → OUTPUT (Kafka / ES / ClickHouse / SLS / ...)
```

Rulesets and agents can be freely chained within a **Project**, giving you full control over data flow and allowing you to mix “hard” rules with “soft” LLM judgement in the same stream:

![Project editor preview with a ruleset, an agent, and two output branches](docs/png/ExampleProject.png)

### Core Components at a Glance

- **INPUT**: Connects to streaming sources like **Kafka**, Aliyun **SLS**, and cloud-managed Kafka variants; supports Grok parsing and JSON so you normalize once and reuse everywhere.
- **RULESET**: XML-based real-time rules engine with checks, checklists, thresholds (count / SUM / CLASSIFY), CEP sequences, iterators, and field append, modify, delete, and mask operations.
- **AGENT**: LLM-powered node that runs in the same pipeline as rulesets; for each event it can call an LLM (with tools and skills) to score, enrich, or auto-generate rules/whitelists, then forward the enriched event downstream.
- **OUTPUT**: Sends processed data to **Kafka**, **Elasticsearch** (v7/v8/v9), **ClickHouse**, Aliyun **SLS**, or simple print, with batching, time-based flush, TLS/auth, and idempotent Kafka producers for safe delivery.
- **SKILL**: Reusable capability module for agents — knowledge skills provide on‑demand reference content, builtin skills expose Go-implemented tools like `hub_ruleset_editor` for ruleset CRUD.
- **PLUGIN**: Extensible function system powering checks, enrichment, and actions: GeoIP, URL parsing, encoding, time window helpers, threat intelligence lookups, single-shot LLM calls, and more — all composable directly in rules.

### Web UI & API Highlights

- **Visual rule and project editing**: Rich browser UI for editing rulesets with syntax help and validation, plus visual project orchestration to define `INPUT → RULESET / AGENT → OUTPUT` flows.
- **Component testing.** Test outputs, rulesets, plugins, agents, and projects in the console. Use a sample event to check the result before deploying a change.
- **Project topology and logs.** On the overview, click a topology node to open its component, or click a plugin’s failure count to open its error logs for the same stats date. Operations History records project lifecycle events and configuration changes.
- **Configuration review.** Component edits are staged as drafts. Review the diff in **Push Changes**, then apply it to update affected projects.
- **HTTP API for automation**: JSON APIs mirror the UI capabilities (component CRUD, project lifecycle, testing), so you can integrate AgentSmith-HUB into CI/CD, internal portals, or automation scripts.

### Rules Engine in 60 Seconds

At the heart of AgentSmith-HUB is a streaming rules engine designed for security detections:

- **Checks & checklists**: Match on strings, numbers, regex, and plugins; combine conditions with AND/OR/NOT using logical expressions.
- **Thresholds & windows**: Detect frequency, sums, or distinct counts over sliding time windows (e.g. brute-force, spray, exfil).
- **CEP sequences**: Express ordered multi-event patterns and absence (e.g. `login -> !mfa`, `recon -> exploit -> exfil`) with `<sequence>`.
- **Data shaping**: Enrich, modify, or delete fields in place, and call plugins to pull in external context or compute derived fields.

Create a ruleset named `ssh_failures` in the Web UI. This rule tags failed SSH logins and masks the source address in the message.

```xml
<root type="DETECTION" name="ssh_failures">
  <rule id="failed_password" name="Failed SSH password">
    <check type="INCL" field="message">Failed password</check>
    <append field="signal">auth_failure</append>
    <mask field="message" pattern="\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b">[IP]</mask>
  </rule>
</root>
```

Paste this event into **Test Ruleset**.

```json
{"message":"Failed password for admin from 203.0.113.9"}
```

The matching event includes these fields. An event with `Accepted publickey` in place of `Failed password` produces no match for this ruleset.

```json
{"message":"Failed password for admin from [IP]","signal":"auth_failure"}
```

For the full syntax (all operations, modes, and best practices), see the [Complete Guide](docs/agentsmith-hub-guide.md).

### LLM Agents & Skills

Agents are LLM-powered components that sit in the pipeline alongside rulesets. They process events independently, call an LLM with tool-use support, and forward enriched results downstream.

After configuring an OpenAI-compatible provider and its default model, add an agent named `alert_triage` after `RULESET.ssh_failures`. [Provider setup](docs/agentsmith-hub-guide.md#26-enabling-ai-features-llm-configuration)

```yaml
system_prompt: |
  Summarize the SSH alert in one sentence.
  Return JSON with summary and evidence fields. Quote the relevant log text in evidence.
tools: []
concurrency: 2
max_rounds: 3
timeout: 30s

# Optional: add a knowledge skill and persistent guidance
# skills:
#   - hub_ruleset_expert
# memory_notes:
#   - Treat routine CI scanner traffic as lower priority unless other signals exist.
```

The agent adds the parsed JSON response under `llm.alert_triage` for downstream rules or outputs.

**Skills** provide modular capabilities to agents:
- **Knowledge skills** — Reference docs loaded on-demand (progressive disclosure)
- **Builtin skills** — Go-implemented tools (e.g., `hub_ruleset_editor` for reading/writing rulesets)

Quick production tips:
- Prefer `tools: []` by default and allowlist only needed plugin tools.
- Use `tools: all` only for broad assistant agents (rule-authoring / deep triage).
- In cluster mode, memory write/generate actions must go to the **leader** node.

For example, place this agent after the SSH ruleset and send its results to Kafka.

```yaml
content: |
  INPUT.kafka_alerts -> RULESET.ssh_failures
  RULESET.ssh_failures -> AGENT.alert_triage
  AGENT.alert_triage -> OUTPUT.enriched_alerts
```

For full agent details (fields like `token_limit_param`, `reasoning_mode`, `reasoning_budget_tokens`, `memory_notes`, and memory workflow in UI/API), see the [Complete Guide](docs/agentsmith-hub-guide.md#14-agent-syntax-description).

## Built-in Detection Rulesets

AgentSmith-HUB ships detection rulesets for Kubernetes audit logs and Windows Sysmon. Use the onboarding steps below to validate field mappings and tune rules against your own events.

### Built-in K8s Ruleset Files

AgentSmith-HUB includes Kubernetes security rulesets out of the box. You can use them directly without writing custom XML first:

- `config/ruleset/k8s_security/k8s_audit_baseline.xml`
- `config/ruleset/k8s_security/k8s_audit_intrusion.xml`

Recommended onboarding flow:

1. Import both built-in rulesets.
2. Route Kubernetes audit logs to these rulesets in your Project.
3. Verify detections in test mode with real sample events.
4. Tune thresholds (if needed) for your cluster's normal behavior.

### Sysmon Endpoint Security (Windows)

Two Sysmon rulesets are provided for medium/high-confidence endpoint detection use cases:

- `config/ruleset/sysmon_security/sysmon_baseline.xml`
- `config/ruleset/sysmon_security/sysmon_intrusion.xml`
- `config/ruleset/sysmon_security/sysmon_exclude.xml` (strict allowlist template)

Recommended onboarding flow for Sysmon:

1. Ensure your input normalizes core Sysmon fields used by rulesets.
2. Import `sysmon_baseline.xml` first and validate behavior in test mode.
3. Import `sysmon_intrusion.xml` and tune based on your endpoint baseline.
4. Add environment-specific allowlists with a separate EXCLUDE ruleset if needed.

More built-in rulesets for additional data sources are on the roadmap. Contributions are welcome!

## Features at a Glance

These walkthroughs use anonymized configuration and sample events.

<table>
<tr>
<td width="50%">

**Rule Editing**

![Edit and verify a ruleset](docs/GIF/RuleEdit.gif)

</td>
<td width="50%">

**Rule Testing**

![Test the SSH ruleset with a sample event and inspect the masked result](docs/GIF/RuleTest.gif)

</td>
</tr>
<tr>
<td>

**Project Orchestration**

![Edit a project and see the topology update in its live preview](docs/GIF/ProjectEdit.gif)

</td>
<td>

**Plugin Testing**

![Test the built-in Base64 decoding plugin](docs/GIF/Plugintest.gif)

</td>
</tr>
<tr>
<td>

**Input Connection Check**

![Check a Kafka input connection from the configuration editor](docs/GIF/InputEditConnectCheck.gif)

</td>
<td>

**Search**

![Find the Base64 plugin from the sidebar search](docs/GIF/Search.gif)

</td>
</tr>
<tr>
<td>

**Error Logs & Operations History**

![Inspect a record in Error Logs and Operations History](docs/GIF/ErrlogOperations.gif)

</td>
<td width="50%">

**Comment-to-memory learning loop**

![Write feedback for an agent run before updating its memory](docs/png/Memory.png)

</td>
</tr>
</table>



## Performance

Measured on the public [Loghub Linux corpus](https://zenodo.org/records/8196385/files/Linux.tar.gz?download=1) (25,567 records) with the full Project pipeline — input dispatch, ruleset workers, output processing — over loopback TCP. The ruleset is pinned to 2 CPUs with a 200% quota and 4 GiB of memory; every emitted record is checked byte-for-byte against an independent oracle before it counts. HUB used a profile-guided optimization (PGO) build. The measured run used 3 million events after 400,000 warm-up records.

| Scenario | Ruleset | Events/s | Events/CPU-s | CPU used |
| --- | --- | ---: | ---: | ---: |
| Pass through | Empty root | 506,752 | 262,307 | 1.93 / 2 |
| IPv4 masking | 1 native mask rule | 332,200 | 174,359 | 1.91 / 2 |
| Timestamp conversion | 3 append rules, 2 plugin calls | 280,375 | 145,316 | 1.93 / 2 |
| Multi-condition detection | 4 exclusive branches, SHA-1 fingerprint | 218,992 | 112,864 | 1.94 / 2 |
| Allowlist/blocklist | 3 branches, two 64-entry OR lists | 359,555 | 187,476 | 1.92 / 2 |
| Combined pipeline | 12 rules: 4 detections × 3 verdicts, plus fingerprint, timestamp and masking | 136,174 | 70,296 | 1.94 / 2 |

CPU used is cgroup CPU-seconds divided by wall time against the 2 allocated CPUs. Absolute rates depend on the host; the [performance report](docs/performance-testing-report.md) records the hardware, the full rule text, the fixture statistics, the digests of every input, and the harness used to reproduce the numbers.

## Quick start with Docker Compose

From a repository checkout with Docker Compose v2, start Redis, Kafka and the prebuilt HUB image from GHCR.

```bash
docker compose up -d &&
  docker wait "$(docker compose ps -aq demo-start)"
```

When `docker wait` prints `0`, open <http://127.0.0.1> and sign in with `demo-token`, or the value you set in `HUB_TOKEN`. The first start creates both Kafka topics, seeds six events and starts the `demo` project. The project classifies events, masks IPv4 addresses in `message`, and prints the result.

```bash
docker compose logs hub
./demo/produce.sh 50
```

The UI, API and Kafka ports bind to loopback. Change their host ports with `HUB_HTTP_PORT`, `HUB_API_PORT` and `HUB_KAFKA_PORT`. Compose keeps the HUB configuration, Redis state and Kafka data in named volumes. `docker compose down` preserves the volumes. Use `docker compose down -v` only to reset all three.

The default HUB image uses `latest`. For repeatable deployments, set `HUB_IMAGE=ghcr.io/ebwi11/agentsmith-hub:<release-tag>` to a published version. If the package is private, sign in to `ghcr.io` with an account that can pull it. To build from your checkout, use the development override.

```bash
docker compose -f compose.yaml -f compose.dev.yaml up -d --build &&
  docker wait "$(docker compose -f compose.yaml -f compose.dev.yaml ps -aq demo-start)"
```

## Deployment

### Docker images

The [publish workflow](.github/workflows/build.yml) builds `linux/amd64` and `linux/arm64` images for `ghcr.io/ebwi11/agentsmith-hub`, with `latest` from the default branch and version tags for releases. Use the Compose development override above to build from source.

### Linux release archive

Extract a [release](https://github.com/EBWi11/AgentSmith-HUB/releases) for your architecture. Set `redis` and `redis_password` in `config/config.yaml`, then run this from the extracted directory.

```bash
LD_LIBRARY_PATH="$PWD/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
  ./agentsmith-hub -config_root ./config -leader -api_listen 127.0.0.1:8080
```

Use `AGENTSMITH_TOKEN` to supply the API token, or read the generated token from `config/.token` after the leader starts. For the Web UI, serve the archive's `web/` directory and proxy API requests to the backend. The archive includes `nginx/nginx.conf` as a starting point. Set its document root to your extracted `web/` directory. See the [Nginx template](script/nginx.conf) and the [deployment guide](docs/agentsmith-hub-guide.md).

## Documentation

- [Complete Guide](docs/agentsmith-hub-guide.md) | [Guide (Chinese)](docs/agentsmith-hub-guide-zh.md)
- [Performance Testing Report](docs/performance-testing-report.md)
- [Docker Compose demo](compose.yaml) — the stack definition and its [demo configuration](demo/config)

## License

AgentSmith-HUB is licensed under [Apache License 2.0 with the Commons Clause restriction](./LICENSE).
