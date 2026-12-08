# Allowlist/blocklist benchmark review

## Rule and fixture audit

HUB and Cribl classify the same pre-extracted IPv4 field. Each rule uses the same ordered literal entries and the same precedence. Both lists contain 64 entries with 16 in common. The output contains the original message and key plus one verdict. The independent Python oracle uses set membership and verifies the public corpus digest before evaluating any row. [Shared entries](../../scenarios/lists/lists.json), [sample records](../../scenarios/lists/sample.ndjson), [fixture digests and coverage](fixture-lists.json).

The peer field is the first complete IPv4 found in a whitespace-delimited `rhost` token. A preliminary fixture treated 10 hostnames beginning with an IPv4-looking prefix as addresses. The archived fixture treats those names as missing. A preliminary Cribl run also failed the exact raw-message check for a record containing the Unicode replacement character. The archived runs use the same JSON Unicode escape on both sides for that character. Decoding this escape preserves the expected message. [Rejected preliminary run](preliminary-rejection.txt).

The recorded rule audit checks the actual generated HUB XML and Cribl filters against the common list and checks all verdicts, including overlap, missing keys, and addresses outside either list. [Rule contract audit](rule-contract-audit.txt).

## Execution audit

- The benchmark binary was compiled on `root@test` from the same pinned production sources as the four-scenario benchmark. The clean archive was checked against the source manifest before adding the benchmark harness. [Linux build](build.txt), [source manifest](source-manifest.sha256).
- The smoke runs replayed all 25,567 records through both engines. The timed runs alternate the order in three pairs, with 3,000,000 measured events per run. The driver validates each message, key, verdict and ID against the oracle through loopback TCP, and checks for late duplicates. [Smoke logs](smoke/lists), [timed logs](timed/lists).
- The offline reviewer recalculates rates from elapsed time and cgroup CPU use. It checks the measured rules, list fixture and binary hashes, socket assignments, CPU and memory limits and equal wire sizes for the two engines. The mounted Cribl pipeline was compared byte-for-byte with the generated rule. [Computed results](review.json), [runtime configuration check](runtime-config-review.txt).
- All eight subject log tails were checked for errors and fatal entries. A copy of the timed evidence with its output count reduced by one was rejected by the offline reviewer. The four original results were also recalculated from their archived harness and matched the recorded review byte-for-byte.
