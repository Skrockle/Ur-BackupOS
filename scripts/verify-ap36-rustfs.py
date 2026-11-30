#!/usr/bin/env python3
"""Verify the isolated AP36 development pin without executing the binary."""
import argparse
import hashlib
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile

from rustfs_pin import PROFILE, active_path, manifest, regular_file


PINS = Path(__file__).resolve().parents[1] / "deploy/backends"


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
    parser.add_argument("--fallback", action="store_true", help="verify the fallback declared by the active AP36 pin")
    args = parser.parse_args()
    try:
        path = active_path(PINS)
        pin = manifest(path)
        if args.fallback:
            fallback = pin.get("fallback_profile", "")
            if not PROFILE.fullmatch(fallback) or fallback == pin["profile"]:
                raise ValueError("invalid fallback profile")
            path = PINS / f"{fallback}.json"
            pin = manifest(path)
        if pin.get("distribution") == "local-patched-build":
            if pin["patch_file"] != f"{pin['profile']}.patch":
                raise ValueError("manifest profile mismatch")
            patch = regular_file(path.with_suffix(".patch")).read_bytes()
            if hashlib.sha256(patch).hexdigest() != pin["patch_sha256"]:
                raise ValueError("patch SHA-256 mismatch")
        else:
            patch = None
        if args.source is not None:
            if patch is None:
                raise ValueError("source verification requires a locally patched build")
            verify_source(args.source.resolve(strict=True), patch, pin)
        else:
            verify_binary(args.binary, pin)
    except (OSError, ValueError, TypeError, AttributeError, KeyError, subprocess.SubprocessError) as exc:
        print(f"AP36 pin verification FAILED: {exc}", file=sys.stderr)
        return 1
    print(f"{pin['profile']}: {'patched source tree' if args.source else 'binary'} verified")
    return 0


if __name__ == "__main__":
    sys.exit(main())
