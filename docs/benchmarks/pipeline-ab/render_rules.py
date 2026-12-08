#!/usr/bin/env python3
"""Render both engines' rule files from the same workload definitions."""
import argparse
import json
import re
import xml.etree.ElementTree as ET
from pathlib import Path

from make_fixture import AUTH_ERROR, AUTH_SOURCE, IP, KERNEL_ERROR, KERNEL_SOURCE, NETWORK, STAMP
from make_list_fixture import read_lists

ROOT = Path(__file__).resolve().parent / "scenarios"
PREDICATES = {
    "auth_source": AUTH_SOURCE.pattern,
    "auth_error": AUTH_ERROR.pattern,
    "kernel_source": KERNEL_SOURCE.pattern,
    "kernel_error": KERNEL_ERROR.pattern,
    "network": NETWORK.pattern,
}
AUTH = "(auth_source and auth_error)"
KERNEL = "(kernel_source and kernel_error)"
BRANCHES = [
    ("auth_failure", AUTH),
    ("kernel_fault", f"not {AUTH} and {KERNEL}"),
    ("network", f"not {AUTH} and not {KERNEL} and network"),
    ("other", f"not {AUTH} and not {KERNEL} and not network"),
]
LIST_BRANCHES = [
    ("allow", "allow_list"),
    ("block", "not allow_list and block_list"),
    ("unknown", "not allow_list and not block_list"),
]
OUTPUT_FIELDS = {"passthrough": [], "mask": [], "timestamp": ["shifted"], "detect": ["signal", "fingerprint"],
                 "lists": ["list_key", "signal"]}


def hub(profile):
    root = ET.Element("root", {"type": "DETECTION" if profile in ("timestamp", "detect", "lists") else "EXCLUDE", "name": profile})
    if profile == "mask":
        rule = ET.SubElement(root, "rule", id="mask_ipv4")
        ET.SubElement(rule, "mask", field="_raw", pattern=IP.pattern).text = "[IP]"
    elif profile == "timestamp":
        rule = ET.SubElement(root, "rule", id="shift")
        ET.SubElement(rule, "append", field="bench_stamp", type="PLUGIN").text = f'regexExtract(_raw, "{STAMP}")'
        ET.SubElement(rule, "append", field="bench_parse_input").text = "2000 _$bench_stamp"
        ET.SubElement(rule, "append", field="shifted", type="PLUGIN").text = (
            'parseTimestamp(bench_parse_input, "2006 Jan _2 15:04:05", 3600)'
        )
    elif profile == "detect":
        for label, condition in BRANCHES:
            rule = ET.SubElement(root, "rule", id=label)
            checklist = ET.SubElement(rule, "checklist", condition=condition)
            for name, pattern in PREDICATES.items():
                if re.search(rf"\b{re.escape(name)}\b", condition):
                    ET.SubElement(checklist, "check", id=name, type="REGEX", field="_raw").text = pattern
            ET.SubElement(rule, "append", field="signal").text = label
            ET.SubElement(rule, "append", field="fingerprint", type="PLUGIN").text = "hashSHA1(_raw)"
    elif profile == "lists":
        lists = read_lists()
        for label, condition in LIST_BRANCHES:
            rule = ET.SubElement(root, "rule", id=label)
            checklist = ET.SubElement(rule, "checklist", condition=condition)
            for name, entries in lists.items():
                check_id = f"{name}_list"
                if check_id in condition.split():
                    ET.SubElement(checklist, "check", id=check_id, type="EQU", field="list_key",
                                  logic="OR", delimiter=",").text = ",".join(entries)
            ET.SubElement(rule, "append", field="signal").text = label
    ET.indent(root, space="  ")
    return ET.tostring(root, encoding="unicode") + "\n"


def evaluation(fields, condition="true"):
    return {"id": "eval", "filter": condition, "disabled": False,
            "conf": {"add": [{"name": key, "value": value} for key, value in fields]}}


def cribl(profile):
    functions = []
    if profile == "mask":
        functions.append({
            "id": "mask", "filter": "true", "disabled": False,
            "conf": {"rules": [{"matchRegex": f"/{IP.pattern}/g", "replaceExpr": "'[IP]'"}], "fields": ["_raw"]},
        })
    elif profile == "timestamp":
        functions.extend([
            evaluation([("bench_stamp", f"_raw.match(/{STAMP}/)[0]")]),
            evaluation([("bench_parse_input", "'2000 ' + bench_stamp")]),
            evaluation([("shifted", "Date.parse(bench_parse_input + ' GMT') / 1000 + 3600")]),
        ])
    elif profile == "detect":
        for label, condition in BRANCHES:
            # Bitwise AND evaluates both boolean terms, matching an eager HUB
            # checklist. Both engine configurations declare the same checks.
            def expand(match):
                token = match[0]
                if token in PREDICATES:
                    return f"/{PREDICATES[token]}/.test(_raw)"
                return {"and": "&", "not": "!"}[token]

            condition = re.sub(r"\b\w+\b", expand, condition)
            functions.append(evaluation([("signal", json.dumps(label)), ("fingerprint", "C.Mask.sha1(_raw)")],
                                        f"(({condition}) === 1)"))
    elif profile == "lists":
        checks = {
            f"{name}_list": f"{json.dumps(entries, separators=(',', ':'))}.includes(list_key)"
            for name, entries in read_lists().items()
        }
        # Bitwise AND evaluates both membership tests, like a HUB checklist.
        tokens = {**checks, "and": "&", "not": "!"}
        for label, condition in LIST_BRANCHES:
            expression = " ".join(tokens[token] for token in condition.split())
            functions.append(evaluation([("signal", json.dumps(label))], f"Boolean({expression})"))
    functions.append({
        "id": "eval", "filter": "true", "disabled": False,
        "conf": {"keep": ["_raw", "bench_id", *OUTPUT_FIELDS[profile]], "remove": ["*"]},
    })
    return json.dumps({"output": "default", "groups": {}, "asyncFuncTimeout": 1000, "functions": functions}, indent=2) + "\n"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    for profile in OUTPUT_FIELDS:
        for filename, content in [("hub.xml", hub(profile)), ("cribl.yml", cribl(profile))]:
            path = ROOT / profile / filename
            if args.check:
                if path.read_text() != content:
                    raise SystemExit(f"Rule does not match workload contract: {path}")
            else:
                path.write_text(content)


if __name__ == "__main__":
    main()
