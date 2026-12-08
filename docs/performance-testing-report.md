# AgentSmith-HUB and Cribl Stream pipeline benchmark

## Results

Each value is the median of three runs. Observed ranges are in the [four-scenario review](benchmarks/pipeline-ab/results/2026-12-08-native/review.json) and the [allowlist/blocklist review](benchmarks/pipeline-ab/results/2026-12-08-lists/review.json).

| Scenario | HUB events/s | Cribl events/s | HUB CPU equivalents | Cribl CPU equivalents | HUB events/CPU-s | Cribl events/CPU-s |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Pass through | 501,638 | 272,171 | 1.92 | 1.64 | 260,124 | 167,232 |
| IPv4 masking | 253,848 | 272,619 | 1.94 | 1.79 | 129,783 | 155,592 |
| Timestamp conversion | 247,744 | 249,888 | 1.94 | 1.74 | 128,429 | 142,416 |
| Multi-condition detection | 191,704 | 190,142 | 1.94 | 1.80 | 98,836 | 106,124 |
| Allowlist/blocklist detection | 172,211 | 249,917 | 1.96 | 1.69 | 87,788 | 148,268 |

HUB delivered 1.84× Cribl’s pass-through throughput. Cribl delivered 1.07× HUB’s masking throughput and 1.45× HUB’s allowlist/blocklist throughput. The timestamp and multi-condition detection medians were within 1%, and the observed ranges overlapped in both workloads. The receiver verified 90 million timed outputs and 12 million warm-up outputs across the five scenarios.

## Workloads

| Scenario | Work performed for each record | Correctness oracle |
| --- | --- | --- |
| Pass through | Decode a TCP JSON record, route it through the pipeline and encode the output. | Preserve the ID and message. |
| IPv4 masking | Replace every match of the same IPv4-shaped regex with `[IP]`. | Compare the whole masked message. |
| Timestamp conversion | Extract the Syslog timestamp, interpret it in UTC with the year fixed to 2000 and add one hour. Append the result as Unix seconds. | Compare the exact integer and preserve the original message. |
| Multi-condition detection | Classify authentication failures, kernel faults and network events in that priority order, with an `other` fallback. Also append a SHA-1 fingerprint of the message. | Verify the mutually exclusive label and the complete fingerprint on every record. |
| Allowlist/blocklist detection | Compare the pre-extracted IPv4 field against two ordered 64-entry lists. Emit `allow` for any allowlist match, `block` for a blocklist-only match, and `unknown` for other events. | Verify the label and preserve the exact input ID, message, and key on every event. |

A single [rule generator](benchmarks/pipeline-ab/render_rules.py) supplies both engines with identical regex literals, branch predicates, replacement values, and output fields. Multi-condition detection declares four eager predicate sets and emits the label and SHA-1 fingerprint for exactly one winning branch. HUB may reuse a static regex result for the same field value within an event. SHA-1 serves here as a deterministic fingerprint.

Allowlist/blocklist detection compares canonical IPv4 strings. HUB uses its native `EQU` check with `logic="OR"`, and Cribl uses `Array.includes` in its native Eval filters. Both use ordered literal membership tests and the same three branch predicates. A match in both lists emits `allow`. The rules only append the verdict. HUB's `EQU` path retrieves the field for each candidate in an `OR` check. The Cribl filter passes the field value to `Array.includes` once per membership test. The [shared list fixture](benchmarks/pipeline-ab/scenarios/lists/lists.json) uses addresses observed in the corpus and contains 16 shared entries.

## Data and environment

- The public [Loghub Linux corpus](https://zenodo.org/records/8196385/files/Linux.tar.gz?download=1) contains 25,567 records. The input producer replaces invalid UTF-8 consistently for both systems and wraps each real message in NDJSON with a unique integer `bench_id`. The same corpus ordering and ID assignment are repeated for every run.
- The oracle finds 6,125 messages whose raw text changes under the mask. It assigns 3,934 records to `auth_failure`, 241 to `kernel_fault`, 3,626 to `network` and 17,766 to `other`. The checked-in [sample records](benchmarks/pipeline-ab/sample.ndjson) include input messages and their expected outputs. The [oracle](benchmarks/pipeline-ab/make_fixture.py) verifies the full corpus hash before generating expectations.
- For the allowlist/blocklist test, [fixture preparation](benchmarks/pipeline-ab/make_list_fixture.py) extracts the first complete IPv4 value in a whitespace-delimited `rhost` field before timing. The 25,567 messages include 871 allowlist-only matches, 860 blocklist-only matches, 323 matches in both lists, 354 valid IPv4 values outside both lists, and 23,159 events without a valid key. The driver represents the replacement character from invalid source UTF-8 as an ASCII JSON escape on both sides to preserve it across TCP reads. [Sample records and expected verdicts](benchmarks/pipeline-ab/scenarios/lists/sample.ndjson).
- HUB was built from `c9c81a990b19424b3c03b5d611ff871d1f8aa60c`, whose `VERSION` is `v0.1.9`. Cribl Stream used the public 4.17.0 image pinned to `sha256:968a5d3e315b69a0276fcb35eed368750272f6fcdd234ce768aa564f26fea359`.
- Both subjects ran separately on the same x86-64 KVM host, `root@test`, running Ubuntu 22.04.5 and Linux 5.15. The effective CPU sets were `4-5`, the CPU quotas were 200%, and the memory limits were 4 GiB. HUB used Go 1.27.1 with `GOMAXPROCS=2`. Cribl ran in standalone mode with two worker processes configured. The load driver and receiver used CPUs `0,1,6,7`.

## Measurement

Both subjects received the same pre-encoded NDJSON over 16 TCP connections on `127.0.0.1`. Before warm-up, the driver verified socket owners with Linux `ss` and selected eight connections per Cribl worker. The HUB process accepted all 16 connections and dispatched events to its ruleset workers. Both subjects sent equal-size NDJSON records to the same validating receiver on the same host. No external broker, storage service, destination or load generator was used. Input files were loaded and encoded before timing. The test includes loopback framing and JSON serialization.

HUB ran its normal Project graph, input dispatch, ruleset workers, and output processing with a benchmark-only TCP bridge. HUB timestamp conversion uses the built-in `regexExtract` and `parseTimestamp` functions. Cribl uses its native TCP JSON Source, Destination, Mask Function, Eval Function and date parser. The timestamp scenario uses the same extraction regex, fixed year, UTC timezone and 3,600-second offset. The bridge emits the same `cribl_pipe` tag added by Cribl, so both sides serialize equal-size outputs. The [scenario directory](benchmarks/pipeline-ab/scenarios) contains both implementations.

Each scenario first ran a correctness check that replayed the full corpus through each product. The measured sequence was HUB, Cribl, Cribl, HUB, HUB, Cribl. Each measured run delivered 400,000 warm-up events before timing 3,000,000 events. Timing started immediately before sending and stopped when the receiver verified the final output. The receiver then kept checking for delayed duplicates for another 2.25 seconds. Startup, warm-up, and this final verification window are outside the timed result.

Throughput is verified outputs divided by elapsed wall time. CPU equivalents are cgroup CPU-seconds divided by wall time. Events per CPU-second describe CPU efficiency and are reported separately from wall-clock throughput. Results summarize three runs per engine and scenario. The machine, TCP buffering choices and workload definitions are part of the test result.

## Review and evidence

- The driver compared each reply with the independent Python oracle, checked every ID and scenario output field and rejected missing, duplicate, out-of-range or incorrect records. The full-corpus preflight and all measured runs passed these checks.
- The review checked the source manifest, Cribl image digest, benchmark binary and configuration digests, CPU limits, socket assignments, execution order, exact output counts and equal input and output sizes within each scenario. It recomputed the reported rates from the raw wall time and cgroup CPU counters.
- The [evidence directory](benchmarks/pipeline-ab/results/2026-12-08-native) includes the raw driver logs, cgroup limits, host CPU snapshots, subject log tails and the machine-readable review output. See the [review notes](benchmarks/pipeline-ab/results/2026-12-08-native/review-notes.md) for rule parity, source verification and the runtime audit.
- The [allowlist/blocklist evidence](benchmarks/pipeline-ab/results/2026-12-08-lists) retains the supplement's raw logs, fixture digests and audit for the same production source revision.

## Reproduce

Use an x86-64 Linux Docker host with cgroup v2 and systemd, the same CPU layout, a working C compiler, Python 3, the `ss` utility, and the Go toolchain requested by `src/go.mod`. Run the benchmark with permission to launch a transient systemd service and a Docker container. The runner uses loopback ports 29160–29162.

```bash
bash docs/benchmarks/pipeline-ab/prepare.sh /var/tmp/hub-pipeline-ab
cd /var/tmp/hub-pipeline-ab
scenarios=(timestamp detect passthrough mask lists)
for scenario in "${scenarios[@]}"; do
  HUB_AB_COUNT=25567 HUB_AB_WARMUP=1024 bash run-ab.sh "smoke/$scenario" "$scenario" hub cribl
done
for scenario in "${scenarios[@]}"; do
  HUB_AB_COUNT=3000000 HUB_AB_WARMUP=400000 bash run-ab.sh "timed/$scenario" "$scenario" hub cribl cribl hub hub cribl
done
python3 review.py .
python3 review.py . --lists
```

Run artifacts include the pinned source revision, fixture statistics and rule hashes needed to audit a rerun. The four original archived scenarios use the benchmark harness recorded in commit `36e9f8d`. To review that archive, export `docs/benchmarks/pipeline-ab` from that commit and pass its path as `--benchmark-root`.
