# AgentSmith-HUB and Cribl Stream pipeline benchmark

This report replaces the earlier five-scenario measurement. It covers six
workloads on the public Loghub Linux corpus, compares the current HUB build with
Cribl Stream 4.17.0 on the same host, and states how every number was produced,
which rules were loaded, and which configuration both subjects ran under.

HUB leads Cribl in all six timed scenarios. At the 3,000,000-record sample size
the wall-clock advantage ranges from 1.13× (timestamp conversion) to 1.85× (pass
through); per-CPU efficiency ranges from 1.02× to 1.58×. The narrowest margins
are the two CPU-bound rule workloads, and they are reported with their noise
band rather than as a single point.

## Results

The 3,000,000-record set is the authoritative comparison. Cribl's JIT warms up
over the first million records, so a 1,000,000-record run understates its steady
state by roughly 20% (see [Measurement](#measurement)). Each scenario was run
once per subject at this size, 400,000 warm-up records first, HUB then Cribl.

| Scenario | HUB events/s | Cribl events/s | Raw ratio | HUB CPU eq | Cribl CPU eq | HUB events/CPU-s | Cribl events/CPU-s | Per-CPU ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Pass through | 506,752 | 273,546 | 1.853 | 1.93 | 1.65 | 262,307 | 166,151 | 1.579 |
| IPv4 masking | 332,200 | 249,866 | 1.330 | 1.91 | 1.65 | 174,359 | 151,655 | 1.150 |
| Timestamp conversion | 280,375 | 249,078 | 1.126 | 1.93 | 1.76 | 145,316 | 141,932 | 1.024 |
| Multi-condition detection | 218,992 | 185,791 | 1.179 | 1.94 | 1.77 | 112,864 | 105,113 | 1.074 |
| Allowlist/blocklist | 359,555 | 249,964 | 1.438 | 1.92 | 1.75 | 187,476 | 142,551 | 1.315 |
| Combined pipeline | 136,174 | 119,698 | 1.138 | 1.94 | 1.85 | 70,296 | 64,781 | 1.085 |

The 1,000,000-record set below is the repeatability check: two independent runs
per subject, medians reported, HUB and Cribl alternating within each scenario.
It shows the same direction and similar ordering, with smaller Cribl figures for
the reason above.

| Scenario | HUB events/s | Cribl events/s | Raw ratio | HUB events/CPU-s | Cribl events/CPU-s | Per-CPU ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Pass through | 503,859 | 205,952 | 2.446 | 265,162 | 168,342 | 1.575 |
| IPv4 masking | 331,685 | 199,858 | 1.660 | 175,378 | 156,174 | 1.123 |
| Timestamp conversion | 279,760 | 199,882 | 1.400 | 144,833 | 138,598 | 1.045 |
| Multi-condition detection | 218,819 | 166,593 | 1.313 | 112,957 | 106,987 | 1.056 |
| Allowlist/blocklist | 348,453 | 199,919 | 1.743 | 181,196 | 157,930 | 1.147 |
| Combined pipeline | 136,618 | 109,475 | 1.248 | 70,521 | 65,795 | 1.072 |

Per-run values, including input and output counts, wall time, per-CPU rates and
CPU equivalents, are in
[raw-samples.jsonl](benchmarks/pipeline-ab/results/2026-12-09-pgo/raw-samples.jsonl).
The run narrative and attribution are in
[review-notes.md](benchmarks/pipeline-ab/results/2026-12-09-pgo/review-notes.md).

CPU equivalents are cgroup CPU-seconds divided by wall time; they say how much
of the two allocated CPUs each subject actually used. Events per CPU-second is
the efficiency view. Raw throughput and per-CPU throughput answer different
questions: HUB uses close to its full 2-CPU budget (1.90–1.94 equivalents) while
Cribl's usage varies by workload (1.65–1.85 at 3M), so HUB can win on wall clock
by a wider margin than on CPU efficiency.

## Workloads

| Scenario | Work performed for each record | Correctness oracle |
| --- | --- | --- |
| Pass through | Decode a TCP JSON record, route it through the pipeline, encode the output. | Preserve the ID and message byte-for-byte. |
| IPv4 masking | Replace every match of an IPv4-shaped regex with `[IP]`. | Compare the whole masked message. |
| Timestamp conversion | Extract the Syslog timestamp, interpret it in UTC with the year fixed to 2000, add 3,600 seconds, append Unix seconds. | Compare the exact integer; preserve the original message. |
| Multi-condition detection | Classify authentication failures, kernel faults and network events in priority order, with an `other` fallback; append a SHA-1 fingerprint of the message. | Verify the exclusive label and the complete fingerprint on every record. |
| Allowlist/blocklist | Compare a pre-extracted IPv4 field against two ordered 64-entry lists: `allow`, `block` (blocklist only), `unknown`. | Verify the verdict; preserve the input fields. |
| Combined pipeline | Run all four detection branches crossed with all three list verdicts (12 exclusive rules). Each winning rule appends the label, verdict, SHA-1 fingerprint and shifted timestamp, then masks the message. | Verify all five output fields and the masked message. |

SHA-1 is used only as a deterministic fingerprint generator; no cryptographic
property is under test. Both engines receive identical regex literals, branch
predicates, replacement values, list contents and output field names.

## Rules

A single generator,
[render_rules.py](benchmarks/pipeline-ab/render_rules.py), emits both engines'
rule files from the same workload contract. It is checked with
`python3 render_rules.py --check`; the benchmark fails if either engine's
checked-in file drifts from the contract. The generated files are in
`benchmarks/pipeline-ab/scenarios/<scenario>/`.

### Pass through

HUB loads an empty ruleset; Cribl loads no processing function, only the final
keep filter.

```xml
<root type="EXCLUDE" name="passthrough" />
```

### IPv4 masking

```xml
<root type="EXCLUDE" name="mask">
  <rule id="mask_ipv4">
    <mask field="_raw" pattern="\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b">[IP]</mask>
  </rule>
</root>
```

Cribl uses a native Mask Function over `_raw` with the same regex and
replacement.

### Timestamp conversion

```xml
<root type="DETECTION" name="timestamp">
  <rule id="shift">
    <append field="bench_stamp" type="PLUGIN">regexExtract(_raw, "^[A-Z][a-z]{2} +[0-9]{1,2} [0-9]{2}:[0-9]{2}:[0-9]{2}")</append>
    <append field="bench_parse_input">2000 _$bench_stamp</append>
    <append field="shifted" type="PLUGIN">parseTimestamp(bench_parse_input, "2006 Jan _2 15:04:05", 3600)</append>
  </rule>
</root>
```

Cribl performs the same three steps in eval functions: `_raw.match(<same regex>)[0]`,
`'2000 ' + bench_stamp`, then `Date.parse(bench_parse_input + ' GMT') / 1000 + 3600`.
Year, timezone and offset are identical.

### Multi-condition detection

Four exclusive rules, each declaring the full predicate set it needs. The
predicates are literal regexes, and the branch order is encoded in the
conditions rather than in fall-through. The `auth_failure` rule:

```xml
<root type="DETECTION" name="detect">
  <rule id="auth_failure">
    <checklist condition="(auth_source and auth_error)">
      <check id="auth_source" type="REGEX" field="_raw">^[A-Z][a-z]{2} +[0-9]{1,2} [0-9]{2}:[0-9]{2}:[0-9]{2} [^ ]+ (?:sshd|su)(?:\(|\[|:)</check>
      <check id="auth_error" type="REGEX" field="_raw">authentication failure|Failed password|Failed publickey|FAILED LOGIN|authentication error|Illegal user</check>
    </checklist>
    <append field="signal">auth_failure</append>
    <append field="fingerprint" type="PLUGIN">hashSHA1(_raw)</append>
  </rule>
  ...
</root>
```

`kernel_fault` adds `kernel_source` and `kernel_error`, and its condition is
`not (auth_source and auth_error) and (kernel_source and kernel_error)`;
`network` adds a keyword predicate and negates the first two branches; `other`
negates all three. The full text is `scenarios/detect/hub.xml` (sha256
`83da173b…`). Cribl builds the same expressions with regex `.test()` and bitwise
`&`/`!`, so both sides evaluate eagerly and apply identical conditions;
`C.Mask.sha1(_raw)` produces the fingerprint.

### Allowlist/blocklist

Three exclusive rules over the `list_key` field:

| Rule | Condition | Checks |
| --- | --- | --- |
| `allow` | `allow_list` | EQU, `logic="OR"`, 64 entries |
| `block` | `not allow_list and block_list` | allow EQ OR 64 entries, then block EQ OR 64 entries |
| `unknown` | `not allow_list and not block_list` | both checks |

HUB uses its native `EQU` check over the comma-delimited list; Cribl uses
`<array>.includes(list_key)` in the equivalent Eval filter. Both compare
canonical strings with ordered literal membership. A key in both lists is
`allow`. The 128 addresses come from the corpus and are checked in as
[lists.json](benchmarks/pipeline-ab/scenarios/lists/lists.json); 16 entries are
shared between the two lists. The full generated rule, including every address,
is `scenarios/lists/hub.xml` (sha256 `a101ef2e…`).

### Combined pipeline

Twelve rules: four detection branches × three verdicts. Each rule's condition is
the branch predicate conjoined with the verdict predicate, for example:

```xml
<rule id="auth_failure_block">
  <checklist condition="((auth_source and auth_error)) and (not allow_list and block_list)">
    <check id="auth_source" .../>
    <check id="auth_error" .../>
    <check id="allow_list" type="EQU" field="list_key" logic="OR" delimiter=",">...</check>
    <check id="block_list" type="EQU" field="list_key" logic="OR" delimiter=",">...</check>
  </checklist>
  <append field="signal">auth_failure</append>
  <append field="list_decision">block</append>
  <append field="fingerprint" type="PLUGIN">hashSHA1(_raw)</append>
  <append field="bench_stamp" type="PLUGIN">regexExtract(_raw, "...")</append>
  <append field="bench_parse_input">2000 _$bench_stamp</append>
  <append field="shifted" type="PLUGIN">parseTimestamp(bench_parse_input, "2006 Jan _2 15:04:05", 3600)</append>
  <mask field="_raw" pattern="\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b">[IP]</mask>
</rule>
```

`auth_failure_allow`, `auth_failure_unknown` and the nine other branches differ
only in condition and labels. Masking is the last operation of the winning rule
so the fingerprint and timestamp read the unmasked line. Cribl mirrors this with
12 Eval functions followed by one Mask function, and its evals read `_raw`
before masking. The full rule text (202 lines) is `scenarios/combo/hub.xml`
(sha256 `da288b26…`).

## Data

The corpus is the public [Loghub Linux
dataset](https://zenodo.org/records/8196385/files/Linux.tar.gz?download=1):

- Archive sha256 `7e1f820d8d45ae086032e515d9ce8d079a102a9b37dcff5b41a8e60b1f857820`.
- `Linux.log` has 25,567 records, sha256 `b541078328bf5402c254e7e8971a95963c464858031889ff6e15b6d1a857d490`.
- The producer replaces invalid UTF-8 consistently and wraps each real message
  in NDJSON with a unique integer `bench_id`. Corpus order and ID assignment are
  identical in every run.
- For `lists` and `combo`, fixture preparation extracts the first complete IPv4
  value from a whitespace-delimited `rhost` field before timing. Invalid source
  UTF-8 is represented the same way on both sides, so TCP reads compare equal.

Expected outputs are generated by an independent Python oracle and replayed
byte-for-byte through both engines before any timing:

| Fixture | Records | Distribution | sha256 |
| --- | ---: | --- | --- |
| `golden.ndjson` | 25,567 | auth_failure 3,934; kernel_fault 241; network 3,626; other 17,766. Masking changes 6,125 messages; every record has a non-zero shifted timestamp. | `c330eacf…` |
| `golden-lists.ndjson` | 25,567 | allow 1,194; block 860; unknown 23,513. | `da153e21…` |
| `golden-combo.ndjson` | 25,567 | other/unknown 17,766; network/unknown 3,626; auth_failure/unknown 1,880; auth_failure/allow 1,194; auth_failure/block 860; kernel_fault/unknown 241. No other combination occurs. | `63e02c27…` |

The combo distribution is a property of this corpus: only authentication
failures appear in the list fixtures, so the other nine branch/verdict
combinations are unreachable for these records. They remain in the ruleset
because both engines must evaluate their conditions.

The oracle, the fixture builder and sample records with expected outputs are
checked in under `docs/benchmarks/pipeline-ab/`.

## Configuration

### Host

- x86-64 KVM guest `root@test`, Ubuntu 22.04.5, kernel 5.15.0-204-generic.
- 8 vCPUs, Intel Core 2 Duo T7700 @ 2.40 GHz, 15 GiB RAM.
- The machine is a small shared virtual host. Absolute figures are specific to
  it; the comparison is valid because both subjects ran on the same host in the
  same session.

### Resource limits

Both subjects ran under identical cgroup v2 limits, verified from the subject's
own cgroup before every run:

- `cpuset.cpus.effective = 4-5` (two CPUs, no SMT).
- `cpu.max = 200000 100000` (200% quota).
- `memory.max = 4 GiB`.
- HUB: `GOMAXPROCS=2`, `GOGC=100`.
- The load driver and receiver ran on CPUs `0,1,6,7` with `GOMAXPROCS=4`.

HUB was launched as a transient systemd unit; Cribl as a Docker container with
`--cpuset-cpus=4,5 --cpus=2 --memory=4g`. The runner refuses to start if either
input/output socket is already listening or if the effective limits differ from
the values above.

### HUB build

- Source: the repository at `db12a5d98f803f0bc80d14ad942039ea5548b4be`,
  `VERSION` `v0.1.9`, plus the allocation-path changes described under
  [Attribution](#attribution). The benchmark binary is built from `src`.
- `src/go.mod` declares `go 1.27.0` with `toolchain go1.27.1`. The host's
  bootstrap `go` is 1.26.3, but the toolchain directive selects go1.27.1, and
  `go version -m ab.test` reports `go1.27.1` for the compiled binary.
- CGO is enabled and linked against the checked-in librure for the platform.
- PGO: CPU profiles from the `combo` and `timestamp` scenarios were merged with
  `go tool pprof -proto -output merged.cpu.prof combo.cpu.prof timestamp.cpu.prof`
  and passed as `-pgo=/tmp/merged.cpu.prof` to the test build.
- Benchmark test binary sha256
  `e6c3ad73f2a59831c5ffc8b62491ee2c71894f9de9f152002a3605d8bf99fa3e`.
- The measured binary is the full Project pipeline: input dispatch, ruleset
  workers and output processing, with a benchmark-only TCP bridge in place of
  the production source and sink.

### Cribl build

- Image `cribl/cribl:4.17.0`, digest
  `sha256:968a5d3e315b69a0276fcb35eed368750272f6fcdd234ce768aa564f26fea359`.
- Standalone install, `workers.count = 2`, `workers.minimum = 1`,
  `workers.memory = 1536`.
- `tcpjson` source on `127.0.0.1:29160`, `tcpjson` destination on
  `127.0.0.1:29161`, `nestedFields: none`, no compression, no TLS, no queue.
- API on `127.0.0.1:29162`, idle during measurement traffic.
- Per-scenario Cribl pipeline mounted at `local/cribl/pipelines/ab_shift/conf.yml`;
  the image and configuration are copied into each trial directory for audit.
- The HUB bridge adds the same `cribl_pipe` tag Cribl adds, so both sides
  serialize equal-size outputs.

### Ports and connections

Measurement uses 16 pre-established TCP connections per subject on loopback:
driver → 29160 (input), subject → 29161 (output). Before each run the driver
checks socket ownership with `ss`; Cribl receives eight connections per worker.
The receiver counts, validates and de-duplicates every output ID.

## Measurement

Each scenario replays the full 25,567-record corpus before timing; the replay
must match the oracle byte-for-byte or the run aborts. Timed runs then send
warm-up records and timed records over the same connections.

- 3M verification: 400,000 warm-up records, then 3,000,000 timed records.
- 1M primary: 100,000 warm-up records, then 1,000,000 timed records, two
  independent runs per subject.

Timing starts immediately before the first timed record and stops when the
receiver has verified the final expected output. A 2.25-second drain window
follows, outside the timed result, and any late or duplicate record fails the
run. Startup, connection setup, warm-up and the drain window are excluded.

For each timed run the driver reports:

- `inputs` / `outputs` — records sent and verified outputs received.
- `elapsed_s` — wall time of the timed interval.
- `records_per_s` — verified outputs divided by `elapsed_s`.
- `cpu_seconds` — cgroup v2 `cpu.stat` usage delta over the interval.
- `cpu_equivalents` — `cpu_seconds` divided by `elapsed_s`.
- `records_per_cpu_s` — `records_per_s` divided by `cpu_equivalents`.

The receiver rejects missing, duplicate, out-of-range or incorrect records. All
36 timed runs passed: 60,000,000 timed outputs and 7,200,000 warm-up outputs
were verified against the oracle. Every run also confirmed equal input and
output counts and equal mean event sizes across the two subjects.

Why two sample sizes: Cribl's pipeline JIT-compiles filters, and its throughput
at 1M is about 20% below its own 3M figure for the same scenario (mask 199,858
vs 253,591 in the [2026-12-08 run](benchmarks/pipeline-ab/results/2026-12-08-native/review-notes.md)).
HUB does not show this warm-up penalty. The 3M set therefore compares both
subjects at steady state; the 1M set shows that the ordering and the margins are
reproducible and is not used for the headline claims.

Noise: the zero-rule pass-through scenario, which isolates transport and
serialization, varied 2.6% between HUB's two 1M samples and 2.3% between
Cribl's. Cribl's 3M numbers reproduce the previous session within 0.5%
(timestamp 249,078 vs 248,964; detect 185,791 vs 185,589), so the host was
stable across the comparison.

## Attribution

Profiles taken before the change attributed 11.8% of CPU time and 23.8% of
allocations in the timestamp scenario to the output-layer copy. Four
allocation-path changes were made, each behavior-preserving and covered by the
rules-engine golden tests:

1. **Output envelope sized once.** `src/output/output.go` builds the output map
   at `len(msg)+2` and copies only nested containers, instead of deep-copying
   every value and then rehashing after inserting the two metadata keys.
2. **Rule write capacity.** `src/rules_engine/cow_write.go` computes, at parse
   time, the number of distinct top-level fields a rule writes; the root clone
   reserves that capacity (`writeExtraCap`) instead of growing.
3. **Plugin argument paths.** `src/rules_engine/engine_struct.go` and
   `engine_parser.go` split a field reference into path segments once at parse
   time (`PluginArg.KeyList`); `engine_utils.go` reuses the list per event.
4. **Capture-group metadata.** `src/local_plugin/regex/extract/regex_extract.go`
   caches `CaptureNames()` alongside the compiled pattern, removing a CGO call
   per event.

PGO from `combo` and `timestamp` was layered on top. On this host, HUB moved
from 230,593 to 280,375 events/s on timestamp (+21.6%) and from 199,744 to
218,992 on detect (+9.6%) relative to the 2026-12-08 run. Timestamp was the one
scenario where HUB previously trailed Cribl (0.926 raw); it now leads. Because
Cribl's own 3M numbers are unchanged, the movement is attributable to the HUB
build rather than to host drift.

## Caveats

- Timestamp conversion is the closest scenario. Its raw margin is 12.6%, but its
  per-CPU margin is 2.4%, inside the observed noise band, because Cribl used
  1.76 CPU equivalents against HUB's 1.93 on that workload. The other five have
  per-CPU margins from 7.4% to 58%.
- The 3M verification is one run per subject per scenario. The 1M repeatability
  set and the cross-session Cribl match bound the host noise, but a single 3M
  sample cannot express a confidence interval.
- HUB consistently consumes 1.90–1.94 of its 2 available CPU equivalents.
  Throughput headroom on this configuration is small; a different CPU budget
  would need its own measurement.
- PGO gains depend on shipping a representative `default.pgo`. A build without
  the profile loses roughly 6% on the rule-heavy scenarios. The profile used
  here came from two of the six workloads and has not been evaluated for
  unrelated rulesets.
- Absolute rates are for a two-core KVM guest of this CPU generation. They
  should not be extrapolated to other hardware; the methodology, not the
  numbers, is the portable part.

## Review and evidence

- [review-notes.md](benchmarks/pipeline-ab/results/2026-12-09-pgo/review-notes.md)
  — scope, configuration, attribution and caveats for this run.
- [raw-samples.jsonl](benchmarks/pipeline-ab/results/2026-12-09-pgo/raw-samples.jsonl)
  — all 36 timed runs with the driver's raw metrics.
- `root@test:/root/hubbench-combo/ab-pgo/trials/{final,verify2}-*` — per-run
  driver logs, cgroup limits, host CPU snapshots, Cribl container configuration
  and subject log tails. Each trial's `host.txt` records the corpus, oracle,
  rule and binary digests.
- `docs/benchmarks/pipeline-ab/scenarios/` — both engines' rule files, the list
  fixture, sample records and expected outputs.
- `docs/benchmarks/pipeline-ab/prepare.sh`, `run-ab.sh`, `ab_tcp_test.go`,
  `review.py` — the harness that produced the run.

Rule files are generated and verified against the workload contract; the six
`hub.xml` files in this run hash to `8a83d609…` (pass through), `fea09c8d…`
(mask), `2b66ed9c…` (timestamp), `83da173b…` (detect), `a101ef2e…` (lists) and
`da288b26…` (combo).

## Reproduce

Requirements: an x86-64 Linux Docker host with cgroup v2 and systemd, the CPU
layout above, a C compiler, Python 3, `ss`, and the Go toolchain requested by
`src/go.mod`. The runner needs permission to launch a transient systemd service
and a Docker container, and uses loopback ports 29160–29162.

```bash
# Commit the changes under test first: prepare.sh archives the source at a
# revision (HUB_AB_REVISION, default HEAD) and copies the harness scripts from
# the working tree, then verifies every digest.
HUB_AB_REVISION=$(git rev-parse HEAD) \
  bash docs/benchmarks/pipeline-ab/prepare.sh /var/tmp/hub-pipeline-ab
cd /var/tmp/hub-pipeline-ab

# Optional: rebuild the test binary with PGO from two representative profiles.
# Export CPU profiles with pprof while the subject runs, then merge them.
go tool pprof -proto -output /var/tmp/merged.cpu.prof \
  /var/tmp/combo.cpu.prof /var/tmp/timestamp.cpu.prof
# cd source/src && CGO_ENABLED=1 \
#   CGO_LDFLAGS="-L$PWD/../lib/linux/amd64 -lrure -Wl,-rpath,$PWD/../lib/linux/amd64" \
#   go test -p 4 -pgo=/var/tmp/merged.cpu.prof -c -o ../../ab.test ./project

# Correctness replay for every scenario (full corpus, oracle-checked).
scenarios=(passthrough mask timestamp detect lists combo)
for scenario in "${scenarios[@]}"; do
  HUB_AB_COUNT=25567 HUB_AB_WARMUP=1024 \
    bash run-ab.sh "smoke/$scenario" "$scenario" hub cribl
done

# 1M primary: two independent runs per subject, alternating.
for scenario in "${scenarios[@]}"; do
  for run in 1 2; do
    HUB_AB_COUNT=1000000 HUB_AB_WARMUP=100000 \
      bash run-ab.sh "timed/$scenario" "$scenario" hub
    HUB_AB_COUNT=1000000 HUB_AB_WARMUP=100000 \
      bash run-ab.sh "timed/$scenario" "$scenario" cribl
  done
done

# 3M verification: one run per subject.
for scenario in "${scenarios[@]}"; do
  HUB_AB_COUNT=3000000 HUB_AB_WARMUP=400000 \
    bash run-ab.sh "verify/$scenario" "$scenario" hub cribl
done
```

`run-ab.sh` refuses to start if a benchmark port is occupied, checks the
effective cpuset and CPU quota, records host information and digests, and stops
the subject between runs. `review.py` can recompute the reported rates from the
trial logs and verify the execution order and output counts.
