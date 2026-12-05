#!/usr/bin/env python3 -I
"""Disk throughput from two /proc/diskstats samples.

usage: diskstats-rates.py STATE_FILE SLOT=MAJOR:MINOR ...
Reads /proc/diskstats (no root, no keys), compares with the sample saved in
STATE_FILE, saves the new sample and prints {"<slot>": {"read_bps": n,
"write_bps": n}}. Prints {} when there is no usable previous sample (first
run, counter reset, sample older than 10 minutes). Sectors are 512 bytes.
"""
import json, os, sys, time


def sample(want):
    out = {}
    with open("/proc/diskstats") as f:
        for line in f:
            p = line.split()
            if len(p) >= 10 and f"{p[0]}:{p[1]}" in want:
                out[f"{p[0]}:{p[1]}"] = (int(p[5]), int(p[9]))
    return out


def main():
    state, slots = sys.argv[1], dict(a.split("=", 1) for a in sys.argv[2:])
    now = time.time()
    cur = sample(set(slots.values()))
    res = {}
    try:
        prev = json.load(open(state))
        dt = now - prev["t"]
        if 5 <= dt <= 600:
            for slot, dev in slots.items():
                a, b = prev["s"].get(dev), cur.get(dev)
                if a and b and b[0] >= a[0] and b[1] >= a[1]:
                    res[slot] = {"read_bps": int((b[0] - a[0]) * 512 / dt), "write_bps": int((b[1] - a[1]) * 512 / dt)}
    except (OSError, ValueError, KeyError):
        pass
    tmp = state + ".tmp"
    with open(tmp, "w") as f:
        json.dump({"t": now, "s": cur}, f)
    os.replace(tmp, state)
    print(json.dumps(res))


main()
