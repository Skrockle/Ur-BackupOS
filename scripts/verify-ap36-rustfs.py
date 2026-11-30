#!/usr/bin/env python3
"""Verify the isolated AP36 development pin without executing the binary."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile


PINS = Path(__file__).resolve().parents[1] / "deploy/backends"
ACTIVE = "rustfs-1.0.7-ubos.2"
FALLBACK = "rustfs-1.0.5-ubos.2"


def verify_binary(path, pin):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_size != pin["binary_bytes"]:
            raise ValueError("unexpected binary type or size")
        if hashlib.file_digest(stream, "sha256").hexdigest() != pin["binary_sha256"]:
            raise ValueError("binary SHA-256 mismatch")


def verify_source(path, patch, pin):
    # Use the source Git objects, not any unstaged files or the caller's index.
    # Build the comparison tree in an isolated object database as well.
    with tempfile.TemporaryDirectory(prefix="ap36-rustfs-") as scratch:
        def git(*args, env=None, data=None):
            return subprocess.check_output(
                ["git", "--no-replace-objects", "-C", str(path), *args],
                env=env, input=data, stderr=subprocess.PIPE, timeout=60,
            )

        env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        objects = git("rev-parse", "--path-format=absolute", "--git-path", "objects", env=env).removesuffix(b"\n")
        work = Path(scratch)
        (work / "objects").mkdir()
        (work / "objects/info").mkdir()
        (work / "objects/info/alternates").write_bytes(objects + b"\n")
        env.update(GIT_INDEX_FILE=str(work / "index"), GIT_OBJECT_DIRECTORY=str(work / "objects"))
        base = pin["upstream_commit"]
        if git("rev-parse", f"{base}^{{commit}}", env=env).strip().decode() != base:
            raise ValueError("unexpected upstream commit")
        raw_lock = git("show", f"{base}:Cargo.lock", env=env)
        if hashlib.sha256(raw_lock).hexdigest() != pin["cargo_lock_sha256"]:
            raise ValueError("Cargo.lock SHA-256 mismatch")
        git("read-tree", base, env=env)
        git("apply", "--cached", "--whitespace=nowarn", "-", env=env, data=patch)
        if git("write-tree", env=env).strip().decode() != pin["source_tree"]:
            raise ValueError("patched source tree mismatch")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    choice = parser.add_mutually_exclusive_group(required=True)
    choice.add_argument("--source", type=Path)
    choice.add_argument("--binary", type=Path)
    parser.add_argument("--fallback", action="store_true", help="verify the former 1.0.5 AP36 development pin")
    args = parser.parse_args()
    try:
        profile = FALLBACK if args.fallback else ACTIVE
        path = PINS / f"{profile}.json"
        pin = json.loads(path.read_text(encoding="utf-8"))
        if pin["profile"] != profile or pin["patch_file"] != f"{profile}.patch":
            raise ValueError("manifest profile mismatch")
        patch = path.with_suffix(".patch").read_bytes()
        if hashlib.sha256(patch).hexdigest() != pin["patch_sha256"]:
            raise ValueError("patch SHA-256 mismatch")
        if args.source is not None:
            verify_source(args.source.resolve(strict=True), patch, pin)
        else:
            verify_binary(args.binary, pin)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as exc:
        print(f"AP36 pin verification FAILED: {exc}", file=sys.stderr)
        return 1
    print(f"{pin['profile']}: {'patched source tree' if args.source else 'binary'} verified")
    return 0


if __name__ == "__main__":
    sys.exit(main())
