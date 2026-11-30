"""Shared selection and manifest checks for RustFS development tooling."""
import json
from pathlib import Path
import re

PROFILE = re.compile(r"rustfs-([0-9]+\.[0-9]+\.[0-9]+)-ubos\.[1-9][0-9]*")


def manifest(path):
    path = Path(path)
    pin = json.loads(path.read_text(encoding="utf-8"))
    profile = path.stem
    match = PROFILE.fullmatch(profile)
    if (not match or path.suffix != ".json" or pin.get("profile") != profile
            or pin.get("upstream_version") != match[1] or pin.get("name") != "rustfs"
            or pin.get("format") != 1 or pin.get("status") != "development-only" or pin.get("platform") != "linux/amd64"
            or not re.fullmatch(r"[0-9a-f]{64}", pin.get("binary_sha256", ""))
            or type(pin.get("binary_bytes")) is not int or pin["binary_bytes"] < 1):
        raise ValueError("invalid RustFS development manifest")
    return pin


def active_path(directory):
    selector = (directory / "rustfs-active.conf").read_text(encoding="ascii").strip()
    if not PROFILE.fullmatch(selector):
        raise ValueError("invalid RustFS active selector")
    return directory / (selector + ".json")
