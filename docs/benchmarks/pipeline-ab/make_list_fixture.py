#!/usr/bin/env python3
"""Prepare peer-IP inputs and an independent oracle for the allow/block scenario."""
import argparse
import hashlib
import ipaddress
import json
import re
from collections import Counter
from pathlib import Path

PEER = re.compile(r"(?<!\S)rhost=(\S+)", re.ASCII)
CORPUS_SHA = "b541078328bf5402c254e7e8971a95963c464858031889ff6e15b6d1a857d490"
LISTS = Path(__file__).resolve().parent / "scenarios" / "lists" / "lists.json"


def peer_ip(message):
    for match in PEER.finditer(message):
        try:
            return str(ipaddress.IPv4Address(match[1]))
        except ValueError:
            continue
    return ""


def read_lists():
    lists = json.loads(LISTS.read_text())
    allow, block = lists["allow"], lists["block"]
    if len(allow) != 64 or len(block) != 64 or len(set(allow) & set(block)) != 16:
        raise ValueError("expected two 64-entry lists with 16 shared keys")
    if not all(len(set(table)) == len(table) and all(str(ipaddress.IPv4Address(ip)) == ip for ip in table)
               for table in (allow, block)):
        raise ValueError("list entries must be unique canonical IPv4 addresses")
    return lists


def write_records(path, rows):
    with path.open("w", encoding="utf8", newline="\n") as output:
        for row in rows:
            output.write(json.dumps(row, ensure_ascii=False, separators=(",", ":")) + "\n")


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
    coverage = Counter()
    decisions = Counter()
    rows, sample = [], {}
    for raw_line in raw.split(b"\n")[:-1]:
        line = raw_line.decode("utf8", errors="replace")
        key = peer_ip(line)
        in_allow, in_block = key in allow, key in block
        category = ("both" if in_allow and in_block else "allow_only" if in_allow else
                    "block_only" if in_block else "neither" if key else "missing")
        decision = "allow" if in_allow else "block" if in_block else "unknown"
        row = {"raw": line, "list_key": key, "list_decision": decision}
        coverage[category] += 1
        decisions[decision] += 1
        rows.append(row)
        sample.setdefault(category, {"case": category, **row})

    if len(rows) != 25567 or len(coverage) != 5:
        raise SystemExit("unexpected corpus size or incomplete list coverage")
    write_records(args.golden, rows)
    if args.sample:
        write_records(args.sample, sample.values())
    print(json.dumps({
        "records": len(rows), "coverage": coverage, "decisions": decisions,
        "lists_sha256": hashlib.sha256(LISTS.read_bytes()).hexdigest(),
        "golden_sha256": hashlib.sha256(args.golden.read_bytes()).hexdigest(),
    }, sort_keys=True))


if __name__ == "__main__":
    main()
