"""Shared selection and manifest checks for RustFS development tooling."""
import json
from pathlib import Path
import re

DISTRIBUTIONS = ("local-patched-build", "release-binary")
PROFILE = re.compile(r"rustfs-([0-9]+\.[0-9]+\.[0-9]+)-ubos\.[1-9][0-9]*")

# Verteilungsspezifische Pflichtfelder: ein Manifest muss die Felder seiner
# Distribution vollstaendig tragen und darf keine Felder der anderen tragen.
PATCH_FIELDS = {
    "patch_file": r"[^\s]+",
    "patch_sha256": r"[0-9a-f]{64}",
    "cargo_lock_sha256": r"[0-9a-f]{64}",
    "upstream_commit": r"[0-9a-f]{40}",
    "source_tree": r"[0-9a-f]{40}",
}
RELEASE_FIELDS = {
    "asset_url": r"https://\S+",
    "sha256_sums_url": r"https://\S+",
    "sha512_sums_url": r"https://\S+",
    "sbom_url": r"https://\S+",
    "sums_signature": r".+",
    "binary_note": r".+",
    "zip_sha256": r"[0-9a-f]{64}",
    "zip_sha512": r"[0-9a-f]{128}",
}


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
    required = PATCH_FIELDS if pin["distribution"] == "local-patched-build" else RELEASE_FIELDS
    forbidden = RELEASE_FIELDS if pin["distribution"] == "local-patched-build" else PATCH_FIELDS
    for field, shape in required.items():
        value = pin.get(field)
        if not isinstance(value, str) or not re.fullmatch(shape, value):
            raise ValueError(f"invalid RustFS development manifest: {pin['distribution']} needs a valid {field}")
    if any(field in pin for field in forbidden):
        raise ValueError(f"invalid RustFS development manifest: contradictory {pin['distribution']} fields")
    if pin["distribution"] == "local-patched-build" and pin["patch_file"] != f"{profile}.patch":
        raise ValueError("invalid RustFS development manifest: patch file does not match the profile")
    return pin


def active_path(directory):
    selector = regular_file(directory / "rustfs-active.conf").read_text(encoding="ascii").strip()
    if not PROFILE.fullmatch(selector):
        raise ValueError("invalid RustFS active selector")
    return regular_file(directory / (selector + ".json"))
