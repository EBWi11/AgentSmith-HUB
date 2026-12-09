#!/usr/bin/env python3
"""Merge the detection and allow/blocklist oracles into one expectation set.

The combined scenario asks both engines to classify the record, look the
extracted peer address up in two 64-entry lists, and derive a fingerprint,
masked text and shifted timestamp for the same record. Each column is computed
here by an independent Python implementation.
"""
import argparse
import hashlib
import json
from collections import Counter
from pathlib import Path

from make_fixture import expected
from make_list_fixture import peer_ip, read_lists

CORPUS_SHA = "b541078328bf5402c254e7e8971a95963c464858031889ff6e15b6d1a857d490"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("corpus", type=Path)
    parser.add_argument("golden", type=Path)
    parser.add_argument("--sample", type=Path)
    args = parser.parse_args()

    raw = args.corpus.read_bytes()
    if hashlib.sha256(raw).hexdigest() != CORPUS_SHA:
        raise SystemExit("Loghub Linux.log digest mismatch")

    lists = read_lists()
    allow, block = set(lists["allow"]), set(lists["block"])

    rows, sample = [], {}
    signals, decisions, combos = Counter(), Counter(), Counter()
    for raw_line in raw.split(b"\n")[:-1]:
        line = raw_line.decode("utf8", errors="replace")
        row = expected(line)
        key = peer_ip(line)
        in_allow, in_block = key in allow, key in block
        decision = "allow" if in_allow else "block" if in_block else "unknown"
        row["list_key"] = key
        row["list_decision"] = decision
        rows.append(row)
        signals[row["signal"]] += 1
        decisions[decision] += 1
        combos[(row["signal"], decision)] += 1
        sample.setdefault((row["signal"], decision), row)

    # The rule contract is static (4 branches x 3 verdicts), but a corpus only
    # exercises the pairs that actually occur in it. Both dimensions must be
    # fully covered; the pair count is reported rather than asserted at 12.
    if len(rows) != 25567 or len(signals) != 4 or len(decisions) != 3 or len(combos) < 6:
        raise SystemExit("unexpected corpus size or incomplete coverage")

    def write(path, data):
        with path.open("w", encoding="utf8", newline="\n") as handle:
            for item in data:
                handle.write(json.dumps(item, ensure_ascii=False, separators=(",", ":")) + "\n")

    write(args.golden, rows)
    if args.sample:
        write(args.sample, sample.values())

    print(json.dumps({
        "records": len(rows),
        "signals": signals,
        "decisions": decisions,
        "pairs": len(combos),
        "matrix": {f"{signal}/{decision}": count for (signal, decision), count in sorted(combos.items())},
        "golden_sha256": hashlib.sha256(args.golden.read_bytes()).hexdigest(),
    }, sort_keys=True))


if __name__ == "__main__":
    main()
