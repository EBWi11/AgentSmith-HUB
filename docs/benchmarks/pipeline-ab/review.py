#!/usr/bin/env python3
"""Validate the checked-in raw results and derive the report values."""

import argparse
import hashlib
import io
import json
import math
import pathlib
import statistics
import subprocess
import tarfile


PROFILES = ("passthrough", "mask", "timestamp", "detect")
ORDER = ("hub", "cribl", "cribl", "hub", "hub", "cribl")
IMAGE = "sha256:968a5d3e315b69a0276fcb35eed368750272f6fcdd234ce768aa564f26fea359"
REVISION = "c9c81a990b19424b3c03b5d611ff871d1f8aa60c"
GOLDEN = "c330eacf2382026ac13a21556c629bd7c028c18093ddd41c9d86f5a6ed216a76"
LIST_FIXTURE = {
    "golden_sha256": "da153e21313770c7b43256daf7eb60210c00dccdbcac88fab63d3b393cef5224",
    "lists_sha256": "f6c69d5c37c520b29b028a32ff3261d8f90137f7c4a158f1126c2b76d04d8d4d",
    "records": 25567,
    "coverage": {"allow_only": 871, "block_only": 860, "both": 323, "missing": 23159, "neither": 354},
    "decisions": {"allow": 1194, "block": 860, "unknown": 23513},
}
DEFAULT_FIXTURE = {
    "golden_sha256": GOLDEN, "mask_changes": 6125, "records": 25567,
    "signals": {"auth_failure": 3934, "kernel_fault": 241, "network": 3626, "other": 17766},
}


def require(condition, context):
    if not condition:
        raise SystemExit(f"Review failed: {context}")


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def read_variant(path, profile, subject, count, warmup):
    lines = path.read_text().splitlines()
    require(lines[-1] == "PASS" and len([line for line in lines if line.startswith("--- PASS: TestABDriver ")]) == 1,
            f"successful Go test exit for {path}")
    reports = [line.removeprefix("BENCH_AB ") for line in lines if line.startswith("BENCH_AB ")]
    require(len(reports) == 1, f"exactly one result in {path}")
    row = json.loads(reports[0])
    require(row["profile"] == profile and row["subject"] == subject, f"profile and subject in {path}")
    require(row["inputs"] == row["outputs"] == count and row["duplicates"] == 0, f"exact delivery in {path}")
    require(row["warmup"] == warmup and row["corpus_lines"] == 25567 and row["connections"] == 16,
            f"corpus and load settings in {path}")
    assignments = row["worker_connections"]
    require(sorted(assignments.values()) == ([8, 8] if subject == "cribl" else [16])
            and all(pid.isdigit() for pid in assignments), f"verified input worker assignment in {path}")
    limits = path.with_suffix(".limits").read_text().splitlines()
    require(limits == ["4-5", "200000 100000", "4294967296"], f"CPU affinity, quota and RAM in {path}")
    duration = row["elapsed_s"]
    cpu = row["cpu_seconds"]
    require(duration > 0 and 0 < row["cpu_equivalents"] <= 2.05, f"subject CPU limit in {path}")
    require(0 < row["load_cpu_equivalents"] < 3.25, f"load-driver CPU headroom in {path}")
    for key, derived in (
        ("records_per_s", count / duration),
        ("records_per_cpu_s", count / cpu),
        ("cpu_equivalents", cpu / duration),
    ):
        require(math.isclose(row[key], derived, rel_tol=1e-9), f"derived {key} in {path}")
    for suffix in ("host-before", "host-after"):
        cpus = path.with_suffix(f".{suffix}").read_text().splitlines()
        require({line.split()[0] for line in cpus} == {"cpu0", "cpu1", "cpu4", "cpu5", "cpu6", "cpu7"},
                f"host CPU samples in {path}")
    return row


def review_group(path, profile, order, count, warmup, benchmark_root):
    host = (path / "host.txt").read_text()
    require(IMAGE in host, f"pinned Cribl image in {path}")
    digests = {}
    for line in host.splitlines():
        parts = line.split()
        if len(parts) == 2 and len(parts[0]) == 64:
            digest, remote = parts
            digests[pathlib.Path(remote).name] = digest

    for local in [
        benchmark_root / "ab_tcp_test.go",
        benchmark_root / "scenarios" / profile / "hub.xml",
        benchmark_root / "scenarios" / profile / "cribl.yml",
    ]:
        require(digests.get(local.name) == sha(local), f"measured file fingerprint {local.name}")
    if profile == "lists":
        require(digests.get("golden-lists.ndjson") == LIST_FIXTURE["golden_sha256"], f"golden result fingerprint in {path}")
        require(digests.get("lists.json") == LIST_FIXTURE["lists_sha256"] == sha(benchmark_root / "scenarios/lists/lists.json"),
                f"shared list fingerprint in {path}")
    else:
        require(digests.get("golden.ndjson") == GOLDEN, f"golden result fingerprint in {path}")
    require("ab.test" in digests, f"binary fingerprint in {path}")
    require(sorted(f.name for f in path.glob("[1-6]-*.txt") if not f.name.endswith(".subject.txt"))
            == sorted(f"{i}-{product}.txt" for i, product in enumerate(order, 1)), f"complete run set in {path}")
    rows = [
        read_variant(path / f"{i}-{product}.txt", profile, product, count, warmup)
        for i, product in enumerate(order, 1)
    ]
    first = rows[0]
    for field in ("mean_event_bytes", "mean_wire_input_bytes", "mean_wire_output_bytes"):
        require(all(row[field] == first[field] for row in rows), f"equal wire workload {field} in {path}")

    return rows, digests["ab.test"]


def summarize(rows):
    values = [row["records_per_s"] for row in rows]
    return {
        "events_s_median": statistics.median(values),
        "events_s_min": min(values),
        "events_s_max": max(values),
        "cpu_equivalents_median": statistics.median(row["cpu_equivalents"] for row in rows),
        "events_cpu_s_median": statistics.median(row["records_per_cpu_s"] for row in rows),
        "elapsed_s_median": statistics.median(row["elapsed_s"] for row in rows),
        "driver_cpu_max": max(row["load_cpu_equivalents"] for row in rows),
    }


def review_source(manifest, checkout):
    expected = {}
    for line in manifest.read_text().splitlines():
        digest, name = line.split("  ", 1)
        require(name not in expected and len(digest) == 64, f"source manifest entry {name}")
        expected[name] = digest
    require(bool(expected), "nonempty source manifest")
    if checkout is not None:
        repo = subprocess.check_output(
            ["git", "-C", str(checkout), "rev-parse", "--show-toplevel"], text=True
        ).strip()
        archive = subprocess.check_output(
            ["git", "-C", repo, "archive", REVISION, "src", "lib/linux/amd64", "VERSION"]
        )
        with tarfile.open(fileobj=io.BytesIO(archive)) as bundle:
            actual = {
                member.name: hashlib.sha256(bundle.extractfile(member).read()).hexdigest()
                for member in bundle if member.isfile()
            }
        require(actual == expected, "production source manifest matches pinned Git archive")
    return len(expected)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("evidence", type=pathlib.Path)
    parser.add_argument("--benchmark-root", type=pathlib.Path, default=pathlib.Path(__file__).resolve().parent)
    parser.add_argument("--checkout", type=pathlib.Path, help="Verify the source manifest against this Git checkout")
    parser.add_argument("--lists", action="store_true", help="Review the allow/block scenario")
    args = parser.parse_args()
    root = args.evidence
    require((root / "revision.txt").read_text().strip() == REVISION, "HUB source revision")
    source_files = review_source(root / "source-manifest.sha256", args.checkout)
    fixture_name = "fixture-lists.json" if args.lists else "fixture.json"
    fixture = json.loads((root / fixture_name).read_text())
    require(fixture == (LIST_FIXTURE if args.lists else DEFAULT_FIXTURE), "fixture identity and coverage")
    report = {}
    binaries = set()
    profiles = ("lists",) if args.lists else PROFILES
    count, warmup = 3000000, 400000
    for profile in profiles:
        _, smoke_binary = review_group(root / "smoke" / profile, profile, ("hub", "cribl"), 25567, 1024, args.benchmark_root)
        rows, timed_binary = review_group(root / "timed" / profile, profile, ORDER, count, warmup, args.benchmark_root)
        binaries.update((smoke_binary, timed_binary))
        report[profile] = {
            "hub": summarize([row for row in rows if row["subject"] == "hub"]),
            "cribl": summarize([row for row in rows if row["subject"] == "cribl"]),
            "input_bytes_per_event": rows[0]["mean_wire_input_bytes"],
            "output_bytes_per_event": rows[0]["mean_wire_output_bytes"],
        }
    require(len(binaries) == 1, "same benchmark binary for every run")
    measured = len(profiles) * len(ORDER)
    print(json.dumps({"measured_executions": measured, "smoke_executions": len(profiles) * 2,
                      "validated_timed_outputs": measured * count, "validated_warmup_outputs": measured * warmup,
                      "profiles": report,
                      "source_files": source_files, "source_rechecked_against_git": args.checkout is not None,
                      "binary_sha256": binaries.pop()}, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
