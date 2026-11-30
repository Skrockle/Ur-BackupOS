"""Shared selection and manifest checks for RustFS development tooling."""
import json
from pathlib import Path
import re

DISTRIBUTIONS = ("local-patched-build", "release-binary")
PROFILE = re.compile(r"rustfs-([0-9]+\.[0-9]+\.[0-9]+)-ubos\.[1-9][0-9]*")


def regular_file(path):
    path = Path(path).absolute()
    if path.resolve(strict=True) != path or not path.is_file():
        raise ValueError("expected a regular file without symlinks")
    return path


def manifest(path):
    path = regular_file(path)
    pin = json.loads(path.read_text(encoding="utf-8"))
    profile = path.stem
    match = PROFILE.fullmatch(profile)
    if (not isinstance(pin, dict) or not match or path.suffix != ".json" or pin.get("profile") != profile
            or pin.get("upstream_version") != match[1] or pin.get("name") != "rustfs"
            or type(pin.get("format")) is not int or pin["format"] != 1 or pin.get("status") != "development-only" or pin.get("platform") != "linux/amd64"
            or pin.get("distribution") not in DISTRIBUTIONS or not isinstance(pin.get("binary_sha256"), str)
            or not re.fullmatch(r"[0-9a-f]{64}", pin["binary_sha256"])
            or type(pin.get("binary_bytes")) is not int or pin["binary_bytes"] < 1):
        raise ValueError("invalid RustFS development manifest")
    return pin


def active_path(directory):
    selector = regular_file(directory / "rustfs-active.conf").read_text(encoding="ascii").strip()
    if not PROFILE.fullmatch(selector):
        raise ValueError("invalid RustFS active selector")
    return regular_file(directory / (selector + ".json"))
