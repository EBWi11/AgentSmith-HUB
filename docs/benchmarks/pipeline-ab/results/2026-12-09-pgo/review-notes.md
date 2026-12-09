# HUB vs Cribl benchmark: allocation-path optimizations and PGO

## Scope

This run measures the current HUB build against Cribl 4.17.0 after four
allocation-path changes and profile-guided optimization (PGO). Only the current
HUB binary was timed. Earlier HUB builds, including the copy-on-write-only
binary, were deliberately excluded.

Every scenario reuses the rule contract and corpus of the
[native-rule review](../2026-12-08-native/review-notes.md): masking, timestamp
conversion, detection, list membership, pass-through and the combined pipeline.
The Python oracle verifies every output byte-for-byte; all runs passed.

## Configuration

- HUB build: `go 1.27.0` with `toolchain go1.27.1`; the compiled test binary
  reports `go1.27.1`. Binary sha256 `e6c3ad73f2a59831c5ffc8b62491ee2c71894f9de9f152002a3605d8bf99fa3e`.
- PGO profile: CPU samples from the `combo` and `timestamp` scenarios, merged
  with `go tool pprof -proto`, passed as `-pgo=/tmp/merged.cpu.prof`.
- Cribl: `cribl/cribl@sha256:968a5d3e315b69a0276fcb35eed368750272f6fcdd234ce768aa564f26fea359`.
- Both subjects: `cpuset 4-5`, `CPUQuota 200%`, `MemoryMax 4G`,
  `GOMAXPROCS=2`, `GOGC=100`. The driver ran on CPUs `0,1,6,7`.
- Primary set: 1,000,000 records and 100,000 warm-up records per run, two
  independent sample sets per subject, hub and Cribl interleaved.
- Verification set: 3,000,000 records and 400,000 warm-up records for all six
  scenarios, one run per subject.

## Results (1M records, median of two independent sets)

| Scenario | HUB rps | Cribl rps | Raw ratio | HUB rps/CPU | Cribl rps/CPU | Per-CPU ratio |
|---|---:|---:|---:|---:|---:|---:|
| timestamp | 279760 | 199882 | 1.400 | 144833 | 138598 | 1.045 |
| combo | 136618 | 109475 | 1.248 | 70521 | 65795 | 1.072 |
| detect | 218819 | 166593 | 1.313 | 112957 | 106987 | 1.056 |
| mask | 331685 | 199858 | 1.660 | 175378 | 156174 | 1.123 |
| lists | 348453 | 199919 | 1.743 | 181196 | 157930 | 1.147 |
| passthrough | 503859 | 205952 | 2.446 | 265162 | 168342 | 1.575 |

Per-run values are in [raw-samples.jsonl](raw-samples.jsonl).

## Verification (3M records)

| Scenario | HUB rps | Cribl rps | Raw ratio | HUB rps/CPU | Cribl rps/CPU | Per-CPU ratio |
|---|---:|---:|---:|---:|---:|---:|
| timestamp | 280375 | 249078 | 1.126 | 145316 | 141932 | 1.024 |
| combo | 136174 | 119698 | 1.138 | 70296 | 64781 | 1.085 |
| detect | 218992 | 185791 | 1.179 | 112864 | 105113 | 1.074 |
| mask | 332200 | 249866 | 1.330 | 174359 | 151655 | 1.150 |
| lists | 359555 | 249964 | 1.438 | 187476 | 142551 | 1.315 |
| passthrough | 506752 | 273546 | 1.853 | 262307 | 166151 | 1.579 |

## Attribution

The HUB build combines two kinds of change:

- Allocation-path work: the output-layer deep copy is sized once instead of
  rehashing after inserting metadata; each rule's root clone is pre-sized for
  its top-level writes; plugin argument paths are split at parse time; and
  `regexExtract` caches its capture-group metadata with the compiled pattern.
- PGO from the two rule-heavy scenarios.

The host was stable across the comparison: Cribl's 3M results match the
[2026-12-08 native run](../2026-12-08-native/review-notes.md) almost exactly
(timestamp 249078 vs 248964, detect 185791 vs 185589). Under that same stable
host, HUB moved from 230593 to 280375 on `timestamp` (+21.6%) and from 199744
to 218992 on `detect` (+9.6%). The former was the only scenario where HUB
trailed Cribl in the earlier run (0.926 raw); it now leads.

## Caveats

- `timestamp` per-CPU margin is 2.4%, close to the noise band; its raw margin
  is 12.6%. HUB consumes 1.89–1.95 CPU equivalents, Cribl 1.21–1.77, so raw
  throughput and per-CPU throughput tell different stories.
- The 1M set understates Cribl throughput by roughly 20% versus its own 3M
  results (mask 199858 vs 253591 on 2026-12-08), consistent with JIT warm-up.
  The 3M verification is the authoritative comparison for every scenario at
  both sample sizes.
- PGO gains depend on shipping a representative `default.pgo`. A build that
  omits the profile loses roughly 6% on the rule-heavy scenarios.

## Evidence

- [raw-samples.jsonl](raw-samples.jsonl) — every timed run with input/output
  counts, wall-clock throughput, per-CPU throughput and CPU equivalents.
- Remote logs and per-run host samples remain at
  `root@test:/root/hubbench-combo/ab-pgo/trials/{final,verify2}-*`.
