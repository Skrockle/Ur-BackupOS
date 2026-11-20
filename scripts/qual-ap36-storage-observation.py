#!/usr/bin/env python3
"""Refresh one AP36 lab observation; never start Heal or change storage."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile

ROOT = Path("/opt/ubos-lab/ap36-clean-v1")
OUTPUT = Path("/etc/urbackupos-ap03/storage-observations/ap36.json")
PIN = "b0d323df3ba6593cf25d03b5a232c0ab35ba6799384f044f7b343421da2e1eab"


def require(ok, detail):
    if not ok:
        raise ValueError(detail)


def project(info, replacements, observed):
    backend = info["backend"]
    require(backend["standardSCParity"] == 2 and backend["totalDrivesPerSet"] == [8]
            and len(info["servers"]) == 1 and replacements <= set(range(8)), "unexpected set")
    rows = {}
    for d in info["servers"][0]["drives"]:
        i = d["disk_index"]
        require(type(i) is int and 0 <= i < 8 and i not in rows and d["pool_index"] == d["set_index"] == 0
                and d["endpoint"] == f"/mnt/ubos-ap36-clean/s{i}", "unexpected device")
        rows[i] = d
    require(set(rows) == set(range(8)), "incomplete device inventory")
    states = {"online": "online", "offline": "missing"}
    devices = [dict(slot=i+1, state=states.get(rows[i]["runtimeState"], "unknown"), replacement=i in replacements)
               for i in range(8)]
    out = dict(version=1, observed_at=observed, devices=devices)
    if all(d["runtimeState"] == "online" and d["capacityObservationSource"] == "live_probe"
           and 0 <= d["capacityObservationAgeSeconds"] <= 5
           and type(d["totalspace"]) is int and type(d["availspace"]) is int
           and 0 <= d["availspace"] <= d["totalspace"] for d in rows.values()):
        total = sum(rows[i]["totalspace"] for i in range(6))
        if total:
            out["capacity"] = dict(total_bytes=total, free_bytes=sum(rows[i]["availspace"] for i in range(6)))
    return out  # No independent Heal validator is invoked by this publisher.


def cmd(*args):
    return subprocess.check_output(args, text=True, timeout=5, stderr=subprocess.DEVNULL).strip()


def inspect():
    require(os.uname().nodename == "ur-backupos-dev" and os.geteuid() == 0, "wrong lab host or user")
    require(OUTPUT.parent.resolve(strict=True) == OUTPUT.parent, "unexpected output directory")
    info = OUTPUT.parent.stat()
    conf = Path("/etc/urbackupos-ap03/server.json")
    c = json.loads(conf.read_text())
    require(c.get("storage_observation_file") == str(OUTPUT) and c.get("listen") == "127.0.0.1:9300"
            and stat.S_IMODE(info.st_mode) == 0o700 and info.st_uid == conf.stat().st_uid, "output not provisioned")
    listener = cmd("ss", "-H", "-ltnp", "sport = :9112")
    require(len(listener.splitlines()) == 1 and "127.0.0.1:9112" in listener, "unexpected backend listener")
    match = re.search(r"pid=(\d+)", listener)
    require(match is not None, "backend owner unavailable")
    with Path(f"/proc/{match[1]}/exe").open("rb") as engine:
        require(hashlib.file_digest(engine, "sha256").hexdigest() == PIN, "wrong RustFS pin")
    # Reuse the qualified VM-local SigV4/TLS lab helper. Only authenticated GETs.
    sys.dont_write_bytecode = True
    sys.path.insert(0, "/opt/ubos-lab/matrix")
    import labapi
    labapi.HOST = "127.0.0.1:9112"
    rc, body = labapi.req("GET", "/minio/admin/v3/info")
    require(rc == 200, "admin observation unavailable")
    backend = json.loads(body)
    observed = datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")
    rc, body = labapi.req("GET", "/rustfs/admin/v4/heal/replacement-recovery")
    require(rc == 200, "replacement observation unavailable")
    recovery = json.loads(body)["local"]
    history = json.loads((ROOT/"ubos2-cold-v1/pair-6-7/result.json").read_text())
    task = [t for t in recovery["records"] if t["taskId"] == history["task"]]
    require(recovery["definitive"] and history["pair"] == [6, 7] and len(task) == 1
            and set(task[0]["targetSlots"]) == {"/mnt/ubos-ap36-clean/s6", "/mnt/ubos-ap36-clean/s7"},
            "replacement identity unavailable")
    for old in history["replacements"]:
        i = old["slot"]
        require(i in (6, 7), "unexpected replacement position")
        source = cmd("findmnt", "-rn", "-M", f"/mnt/ubos-ap36-clean/s{i}", "-o", "SOURCE,FSTYPE")
        require(source == f"/dev/mapper/ap36-lab-{i} xfs"
                and cmd("cryptsetup", "luksUUID", f"/dev/disk/by-id/virtio-vdisk{i+2}") == old["after_luks"]
                and cmd("blkid", "-p", "-s", "UUID", "-o", "value", source.split()[0]) == old["after_xfs"],
                "replacement filesystem changed")
    require(cmd("ss", "-H", "-ltnp", "sport = :9112") == listener, "backend listener changed")
    return project(backend, {6, 7}, observed), info


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--publish", action="store_true", help="atomically refresh the provisioned lab observation")
    args = parser.parse_args()
    try:
        row, owner = inspect()
        if args.publish:
            fd, name = tempfile.mkstemp(prefix=".ap36-", dir=OUTPUT.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "w") as file:
                    os.fchown(file.fileno(), owner.st_uid, owner.st_gid)
                    json.dump(row, file); file.write("\n"); file.flush(); os.fsync(file.fileno())
                subprocess.run(["restorecon", str(temp)], check=True, timeout=5, stdout=subprocess.DEVNULL)
                os.replace(temp, OUTPUT)
                directory = os.open(OUTPUT.parent, os.O_DIRECTORY)
                try:
                    os.fsync(directory)
                finally:
                    os.close(directory)
            finally:
                temp.unlink(missing_ok=True)
        print(json.dumps(row, sort_keys=True))
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError):
        print("AP36 storage observation unavailable; verify lab identity and observation source", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
