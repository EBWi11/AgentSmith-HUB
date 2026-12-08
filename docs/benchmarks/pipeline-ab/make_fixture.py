#!/usr/bin/env python3
"""Build the expected results from an independently specified Python oracle."""
import argparse
import datetime as dt
import hashlib
import json
import pathlib
import re
from collections import Counter

STAMP = r"^[A-Z][a-z]{2} +[0-9]{1,2} [0-9]{2}:[0-9]{2}:[0-9]{2}"
IP = re.compile(r"\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b", re.ASCII)
AUTH_SOURCE = re.compile(STAMP + r" [^ ]+ (?:sshd|su)(?:\(|\[|:)")
AUTH_ERROR = re.compile(r"authentication failure|Failed password|Failed publickey|FAILED LOGIN|authentication error|Illegal user")
KERNEL_SOURCE = re.compile(STAMP + r" [^ ]+ kernel:")
KERNEL_ERROR = re.compile(r"(?:^|[^A-Za-z0-9_])(?:error|failed|segfault|timeout|denied|failure)(?:$|[^A-Za-z0-9_])")
NETWORK = re.compile(r"(?:^|[^A-Za-z0-9_])(?:nfs|eth[0-9]|port|connection|network)(?:$|[^A-Za-z0-9_])")
MONTH = {abbr: i + 1 for i, abbr in enumerate("Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split())}


def expected(raw):
    if AUTH_SOURCE.search(raw) and AUTH_ERROR.search(raw):
        signal = "auth_failure"
    elif KERNEL_SOURCE.search(raw) and KERNEL_ERROR.search(raw):
        signal = "kernel_fault"
    elif NETWORK.search(raw):
        signal = "network"
    else:
        signal = "other"
    month, day, stamp = raw[:15].split()
    hour, minute, second = map(int, stamp.split(":"))
    timestamp = dt.datetime(2000, MONTH[month], int(day), hour, minute, second, tzinfo=dt.timezone.utc)
    return {
        "raw": raw,
        "masked": IP.sub("[IP]", raw),
        "shifted": int(timestamp.timestamp()) + 3600,
        "signal": signal,
        "fingerprint": hashlib.sha1(raw.encode()).hexdigest(),
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("corpus", type=pathlib.Path)
    parser.add_argument("golden", type=pathlib.Path)
    parser.add_argument("--sample", type=pathlib.Path)
    args = parser.parse_args()
    raw = args.corpus.read_bytes()
    if hashlib.sha256(raw).hexdigest() != "b541078328bf5402c254e7e8971a95963c464858031889ff6e15b6d1a857d490":
        raise SystemExit("Loghub Linux.log digest mismatch")
    data = [expected(line.decode("utf8", errors="replace")) for line in raw.split(b"\n")[:-1]]
    signals = Counter(row["signal"] for row in data)
    mask_changes = sum(row["masked"] != row["raw"] for row in data)
    if len(data) != 25567 or len(signals) != 4 or not mask_changes:
        raise SystemExit("Unexpected corpus size or coverage")

    def write(path, rows):
        with path.open("w", encoding="utf8", newline="\n") as handle:
            for row in rows:
                handle.write(json.dumps(row, ensure_ascii=False, separators=(",", ":")) + "\n")

    write(args.golden, data)
    if args.sample:
        picked = {}
        for row in data:
            key = (row["signal"], row["masked"] != row["raw"])
            picked.setdefault(key, row)
        write(args.sample, picked.values())
    print(json.dumps({"records": len(data), "mask_changes": mask_changes, "signals": signals,
                      "golden_sha256": hashlib.sha256(args.golden.read_bytes()).hexdigest()}, sort_keys=True))


if __name__ == "__main__":
    main()
