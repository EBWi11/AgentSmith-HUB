# AgentSmith-HUB and Cribl Stream pipeline benchmark

## Results

Each value is the median of three runs. The [machine-readable review](benchmarks/pipeline-ab/results/2026-12-08/review.json) includes the minimum and maximum throughput for each row.

| Scenario | HUB events/s | Cribl events/s | HUB CPU equivalents | Cribl CPU equivalents | HUB events/CPU-s | Cribl events/CPU-s |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Pass through | 486,982 | 272,671 | 1.93 | 1.63 | 252,521 | 168,941 |
| IPv4 masking | 253,823 | 272,667 | 1.95 | 1.73 | 130,139 | 157,529 |
| Timestamp conversion | 185,073 | 272,480 | 1.95 | 1.78 | 95,070 | 153,047 |
| Multi-condition detection | 169,549 | 214,067 | 1.95 | 1.74 | 86,852 | 122,888 |

HUB delivered 1.79× Cribl’s pass-through throughput. Cribl delivered 1.07× HUB’s throughput for masking, 1.47× for timestamp conversion and 1.26× for multi-condition detection. The shared receiver verified all 72 million timed outputs and 9.6 million warm-up outputs without a missing, duplicate or incorrect record. The largest run-average CPU use of the sender and receiver together was 0.30 CPU equivalents.

## Workloads

| Scenario | Work performed for each record | Correctness oracle |
| --- | --- | --- |
| Pass through | Decode a TCP JSON record, route it through the pipeline and encode the output. | Preserve the ID and message. |
| IPv4 masking | Replace every match of the same IPv4-shaped regex with `[IP]`. | Compare the whole masked message. |
| Timestamp conversion | Extract the Syslog timestamp, interpret it in UTC with the year fixed to 2000 and add one hour. Append the result as Unix seconds. | Compare the exact integer and preserve the original message. |
| Multi-condition detection | Classify authentication failures, kernel faults and network events in that priority order, with an `other` fallback. Also append a SHA-1 fingerprint of the message. | Verify the mutually exclusive label and the complete fingerprint on every record. |

The detection workload uses a source match combined with an error match for the first two categories, plus a network-term match. HUB uses regex checks and boolean checklists. Cribl evaluates the equivalent predicates in its Eval Function. SHA-1 serves here as a deterministic fingerprint. This workload measures per-event detection.

## Data and environment

- The public [Loghub Linux corpus](https://zenodo.org/records/8196385/files/Linux.tar.gz?download=1) contains 25,567 records. The input producer replaces invalid UTF-8 consistently for both systems and wraps each real message in NDJSON with a unique integer `bench_id`. The same corpus ordering and ID assignment are repeated for every run.
- The oracle finds 6,125 messages whose raw text changes under the mask. It assigns 3,934 records to `auth_failure`, 241 to `kernel_fault`, 3,626 to `network` and 17,766 to `other`. The checked-in [sample records](benchmarks/pipeline-ab/sample.ndjson) include input messages and their expected outputs. The [oracle](benchmarks/pipeline-ab/make_fixture.py) verifies the full corpus hash before generating expectations.
- HUB was built from `49120b1a46befbc95e00031784f8045768579164`, whose `VERSION` is `v0.1.9`. Cribl Stream used the public 4.17.0 image pinned to `sha256:968a5d3e315b69a0276fcb35eed368750272f6fcdd234ce768aa564f26fea359`.
- Both subjects ran separately on the same x86-64 KVM host, `root@test`, running Ubuntu 22.04.5 and Linux 5.15. The effective CPU sets were `4-5`, the CPU quotas were 200%, and the memory limits were 4 GiB. HUB used Go 1.27.1 with `GOMAXPROCS=2`. Cribl ran in standalone mode with two worker processes configured. The load driver and receiver used CPUs `0,1,6,7`.

## Measurement

Both subjects received the same pre-encoded NDJSON over 16 TCP connections on `127.0.0.1`. Before warm-up, the driver verified socket owners with Linux `ss` and selected eight connections per Cribl worker. The HUB process accepted all 16 connections and dispatched events to its ruleset workers. Both subjects sent equal-size NDJSON records to the same validating receiver on the same host. No external broker, storage service, destination or load generator was used. Input files were loaded and encoded before timing. The test includes loopback framing and JSON serialization.

HUB ran its normal Project graph, input dispatch, ruleset workers, and output processing with a benchmark-only TCP bridge. Timestamp conversion used the input Grok parser and a Yaegi plugin that calls Go's time parser. Cribl used its native TCP JSON Source and Destination, Mask Function and Eval Function. The bridge emits the same `cribl_pipe` tag added by Cribl, so both sides serialize equal-size outputs. The [scenario directory](benchmarks/pipeline-ab/scenarios) contains both implementations.

Each scenario first ran a correctness check that replayed the full corpus through each product. The measured sequence was HUB, Cribl, Cribl, HUB, HUB, Cribl. Each measured run delivered 400,000 warm-up events before timing 3,000,000 events. Timing started immediately before sending and stopped when the receiver verified the final output. The receiver then kept checking for delayed duplicates for another 2.25 seconds. Startup, warm-up, and this final verification window are outside the timed result.

Throughput is verified outputs divided by elapsed wall time. CPU equivalents are cgroup CPU-seconds divided by wall time. Events per CPU-second describe CPU efficiency and are reported separately from wall-clock throughput. Results summarize three runs per engine and scenario. The machine, TCP buffering choices and workload definitions are part of the test result.

## Review and evidence

- The driver compared each reply with the independent Python oracle, checked every ID and scenario output field and rejected missing, duplicate, out-of-range or incorrect records. The full-corpus preflight and all measured runs passed these checks.
- The review checked the source manifest, Cribl image digest, benchmark binary and configuration digests, CPU limits, socket assignments, execution order, exact output counts and equal input and output sizes within each scenario. It recomputed the reported rates from the raw wall time and cgroup CPU counters.
- The [evidence directory](benchmarks/pipeline-ab/results/2026-12-08) includes the raw driver logs, cgroup limits, host CPU snapshots, subject log tails and the machine-readable review output. See the [review notes](benchmarks/pipeline-ab/results/2026-12-08/review-notes.md) for the findings and the adjustments made before collecting formal results.

## Reproduce

Use an x86-64 Linux Docker host with cgroup v2 and systemd, the same CPU layout, a working C compiler, Python 3, the `ss` utility, and the Go toolchain requested by `src/go.mod`. Run the benchmark with permission to launch a transient systemd service and a Docker container. The runner uses loopback ports 29160–29162.

```bash
bash docs/benchmarks/pipeline-ab/prepare.sh /var/tmp/hub-pipeline-ab
cd /var/tmp/hub-pipeline-ab
for scenario in passthrough mask timestamp detect; do
  HUB_AB_COUNT=25567 HUB_AB_WARMUP=1024 bash run-ab.sh "smoke/$scenario" "$scenario" hub cribl
  HUB_AB_COUNT=3000000 HUB_AB_WARMUP=400000 bash run-ab.sh "timed/$scenario" "$scenario" hub cribl cribl hub hub cribl
done
python3 review.py . --benchmark-root .
```

Run artifacts include the pinned source revision, fixture statistics and rule hashes needed to audit a rerun.
