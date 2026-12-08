# Native-rule benchmark review

## Rule parity

Both sets of configuration files are generated from [one contract](../../render_rules.py). The reviewed build ran `render_rules.py --check` before preparing the corpus. The [preflight review](preflight-review.txt) also confirmed that an intentional change to either product's mask rule makes that check fail.

- IPv4 masking uses the same expression, global replacement and literal replacement text.
- Timestamp conversion uses the same anchored regex and three operations on both sides. It extracts the timestamp, prefixes the same year, and parses the value in UTC with a 3,600-second offset. HUB uses the native `regexExtract` and `parseTimestamp` built-ins.
- Detection declares the same four predicate sets and the same precedence on both sides. Cribl's filter expressions evaluate both terms of each conjunction. The products may optimize repeated calculations inside their engines. Exactly one rule returns the label and SHA-1 fingerprint for each event.

The Python oracle computes the expected output separately from either runtime. The wire projection, input dataset, replay order and TCP loopback addresses are shared.

The [rule contract audit](rule-contract-audit.txt) independently checked the regex literals, branch labels, fingerprint, timestamp parameters and mask replacement.

## Runtime and evidence

- [Build and focused Linux tests](build-tests.txt) confirm the native plugins and targeted rule paths. The benchmark source was extracted from the pinned Git revision into a clean directory and the A/B test file was the sole harness added before compilation.
- [Clean-source package tests](unit-tests.txt) also passed on Darwin arm64. The existing CEP stress test used its documented five-second override.
- The [preflight review](preflight-review.txt) reconciles the Git source, public corpus, rule files and full-corpus checks. Each engine processed every source record under every rule before throughput collection.
- [Timed logs](timed/) retain the output counts, byte sizes, accepted socket ownership, wall time and cgroup CPU use. The [machine-readable review](review.json) independently recalculates the final table and requires equal wire sizes, exact delivery counts and fixed CPU limits.
- The [runtime configuration review](runtime-config-review.txt) compares the Cribl configuration mounted for each execution with the benchmark sources.
- The 32 subject log tails had no error or fatal entries. Four warnings concerned notifications disabled under the container license.
