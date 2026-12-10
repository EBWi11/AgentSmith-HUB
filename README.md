# <img src="web/public/agentsmith-hub-logo.png" alt="AgentSmith-HUB" width="380">

[![GitHub release](https://img.shields.io/github/v/release/EBWi11/AgentSmith-HUB)](https://github.com/EBWi11/AgentSmith-HUB/releases)
[![License](https://img.shields.io/badge/license-Apache%202.0%20with%20Commons%20Clause-blue)](LICENSE)

**A Security Data Pipeline Platform (SDPP) with a real-time rules engine and in-stream LLM agents.**

Detect intrusions, enrich security events, and triage alerts before they reach your SIEM or data store.

[Quick start](#quick-start) · [Try a rule](#try-a-rule) · [Benchmarks](#benchmarks) · [中文文档](docs/agentsmith-hub-guide-zh.md)

## Quick start

Docker Compose v2 starts HUB, Kafka, and Redis with six sample events. No API keys are needed.

```bash
git clone https://github.com/EBWi11/AgentSmith-HUB.git
cd AgentSmith-HUB
docker compose up -d && docker compose wait demo-start
```

Open [http://127.0.0.1](http://127.0.0.1), sign in with `demo-token` (or your `HUB_TOKEN`), and open the `demo` project. It classifies SSH login events and masks IPv4 addresses in `message`. The first run prints three failures, one success, and two other events.

```bash
docker compose logs hub | grep -F '[Print Output]'
./demo/produce.sh 20
```

The second command sends 20 more events. [Sample data](demo/seed.ndjson) · [Demo rules](demo/config/ruleset/demo.xml)

If the GHCR image is unavailable, build from the same checkout. For a private package you can also authenticate with `docker login ghcr.io` using an account with pull access.

```bash
docker compose -f compose.yaml -f compose.dev.yaml up -d --build &&
  docker compose -f compose.yaml -f compose.dev.yaml wait demo-start
```

## Where HUB fits

A **Project** connects inputs, rulesets, optional agents, and outputs. Branch the same stream into masked logs for storage and matched alerts for investigation.

- **Intrusion detection.** Use field checks, allowlists, thresholds, and event sequences to detect suspicious activity across logs.
- **Data processing and enrichment.** Parse JSON or extract fields with Grok. Normalize and mask fields, and add GeoIP or threat intelligence context through plugins.
- **Alert triage.** Send matching alerts to an LLM agent for a structured summary. Configure concurrency, tools, and skills per agent.

Read from Kafka (including AWS and Azure configurations) or Alibaba Cloud SLS. Write to Kafka, Elasticsearch, ClickHouse, SLS, or the local print output.

Test rules and projects with sample events in the Web UI. Review drafts in **Push Changes** before applying them. Automate the same workflow via the HTTP API. [Project editor](docs/GIF/ProjectEdit.gif) · [Rule testing](docs/GIF/RuleTest.gif)

## Try a rule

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

For a starting point with your own data, try the Kubernetes audit [baseline](config/ruleset/k8s_security/k8s_audit_baseline.xml) or [intrusion](config/ruleset/k8s_security/k8s_audit_intrusion.xml) rules, or the Windows Sysmon [baseline](config/ruleset/sysmon_security/sysmon_baseline.xml), [intrusion](config/ruleset/sysmon_security/sysmon_intrusion.xml), or [exclusion template](config/ruleset/sysmon_security/sysmon_exclude.xml). Check field mappings against sample events and tune thresholds and exclusion values before applying them.

### Add alert triage

After configuring an OpenAI-compatible provider and its default model, add an agent named `alert_triage` after `RULESET.ssh_failures`. [Provider setup](docs/agentsmith-hub-guide.md#26-enabling-ai-features-llm-configuration)

```yaml
system_prompt: |
  Summarize the SSH alert in one sentence.
  Return JSON with summary and evidence fields. Quote the relevant log text in evidence.
tools: []
concurrency: 2
max_rounds: 3
timeout: 30s
```

The agent adds the parsed JSON response under `llm.alert_triage` for downstream rules or outputs. See the [agent reference](docs/agentsmith-hub-guide.md#14-agent-syntax-description) for provider settings, tools, and skills.

## Benchmarks

The [benchmark report](docs/performance-testing-report.md) compares HUB and Cribl Stream 4.17.0 on the same Loghub Linux events and matched workloads. Each timed run used 3 million events after a 400,000-event warm-up. Each engine had two pinned CPUs and a 4 GiB memory limit, and results were checked against an independent expected-output implementation.

| Workload | HUB events/s | HUB events/CPU-s |
| --- | ---: | ---: |
| Pass through | 506,752 | 262,307 |
| IPv4 masking | 332,200 | 174,359 |
| Timestamp conversion | 280,375 | 145,316 |
| Multi-condition detection | 218,992 | 112,864 |
| Allowlist and blocklist detection | 359,555 | 187,476 |
| Combined detection, masking, and enrichment | 136,174 | 70,296 |

These figures use a profile-guided optimization (PGO) build of HUB and a local TCP test harness. The report has both engines' results, build details, sample data, rules, and reproduction commands. It measures pipeline processing with local test I/O.

## Deployment

**Compose.** The [publish workflow](.github/workflows/build.yml) is configured to publish `linux/amd64` and `linux/arm64` images to `ghcr.io/ebwi11/agentsmith-hub`. Compose defaults to `latest`. For repeatable deployments, set `HUB_IMAGE` to a published version tag or digest. Set `HUB_TOKEN` to override the demo token, and use `HUB_HTTP_PORT`, `HUB_API_PORT`, or `HUB_KAFKA_PORT` to remap the loopback ports. Use `docker compose ps -a` and `docker compose logs demo-start hub` to diagnose startup. `docker compose down` preserves HUB configuration, Redis state, and Kafka data. Adding `-v` deletes those volumes.

**Linux archive.** Extract a [release](https://github.com/EBWi11/AgentSmith-HUB/releases) for your architecture. Set `redis` and `redis_password` in `config/config.yaml`, then run this from the extracted directory.

```bash
LD_LIBRARY_PATH="$PWD/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
  ./agentsmith-hub -config_root ./config -leader -api_listen 127.0.0.1:8080
```

Use `AGENTSMITH_TOKEN` to supply the API token, or read the generated token from `config/.token` after the leader starts. For the Web UI, serve the archive's `web/` directory and proxy API requests to the backend. The archive includes `nginx/nginx.conf` as a starting point. Set its document root to your extracted `web/` directory. See the [Nginx template](script/nginx.conf) and the [deployment guide](docs/agentsmith-hub-guide.md).

## Documentation and feedback

- [Complete guide](docs/agentsmith-hub-guide.md) · [中文完整指南](docs/agentsmith-hub-guide-zh.md)
- [Docker demo configuration](demo/config) · [Benchmark report and reproduction](docs/performance-testing-report.md)
- [Report a problem or share a use case](https://github.com/EBWi11/AgentSmith-HUB/issues)

## License

Apache License 2.0 with the Commons Clause restriction. See the [license terms](LICENSE).
