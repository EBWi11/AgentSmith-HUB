# Benchmark review

## Preflight findings

1. Cribl initially returned the unchanged records without the timestamp field. The receiver rejected the output. Moving the pipeline into `pipelines/ab_shift/conf.yml` loaded the intended pipeline and the full-corpus check passed.
2. The receiver's wire byte counters showed that Cribl appended 24 bytes per record. A capture on the benchmark loopback port identified the `cribl_pipe` field. The HUB adapter now emits the same field and value, and the reviewer checks equal input and output bytes per scenario.
3. A worker socket inspection during a preliminary run showed a 12-to-4 split despite 16 equal input streams. The driver now checks Linux socket ownership before sending traffic and selects eight connections for each Cribl worker. The formal driver logs record the PID-to-connection counts. HUB accepts 16 connections in one process and uses its ruleset workers inside that process.

The three adjustments above preceded the accepted performance runs.

## Independent checks

- [Preflight review log](preflight-review.txt) records the source-manifest comparison against the pinned Git tree, a rerun of the corpus oracle, and checks of all eight full-corpus runs. The verifier rejected deliberate changes to copies of smoke logs that simulated missing output, a duplicate, uneven worker assignment and unequal wire bytes.
- The [runtime configuration review](runtime-config-review.txt) compared all 16 Cribl launches against the checked-in worker, route, TCP and scenario definitions. The 32 smoke and timed subject log tails contained four notification-license startup warnings and no error or fatal entries.
- The [timed logs](timed/) retain every result used by the report. Each run has its effective cgroup limits, subject startup log tail and snapshots from the CPUs used by the subject and driver. The [review output](review.json) derives the rates and medians from the recorded events, wall time and CPU time.
- The [clean build](build-review.txt) included only the pinned production snapshot and this benchmark harness. The timed executable came from a working benchmark checkout that also held earlier test-only fixtures, with no extra `init` or `TestMain` entry points. The explicit Go test filters selected only the A/B harness. The independent [clean replay](clean-replay-review.txt) reproduced exact outputs and wire sizes for every workload.
- The [clean-source package tests](package-tests.txt) passed for the input, output, project and rules engine packages. The existing CEP stress test used its documented duration override of five seconds. The [focused rule tests](rules-focused-tests.txt) also passed. Both checks ran after the timed measurements.
- Cribl used its native transport and pipeline functions. HUB used its production processing components behind the included benchmark TCP adapter. Both setups used the same loopback workload and shared receiver. The published numbers describe these configurations and the four documented workloads.
