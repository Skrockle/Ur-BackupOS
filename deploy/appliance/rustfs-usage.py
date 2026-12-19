#!/usr/bin/env python3 -I
"""Read-only RustFS usage collector.

Reads the engine's own numbers with a read-only admin account (policy with
admin:ServerInfo, admin:StorageInfo and admin:DataUsageInfo, plus the bucket
read rights listed at bucket_details for the per-bucket facts) and prints
a JSON object with the optional pool usage fields of storage observation v3.
Prints nothing and exits 1 on any failure, so the web shows "Unbekannt".
The key file holds two lines: access key, secret key (optionally name=value). Never printed.
"""
import datetime, hashlib, hmac, http.client, json, re, ssl, sys

HOST, PORT, REGION = "127.0.0.1", 9120, "us-east-1"
KEYFILE = sys.argv[1] if len(sys.argv) > 1 else "/var/lib/ubos-lab-keys/ubos-dashboard.key"


def sign(k, m):
    return hmac.new(k, m.encode(), hashlib.sha256).digest()


def get(path, ak, sk, query="", raw=False):
    now = datetime.datetime.now(datetime.timezone.utc)
    amz, day = now.strftime("%Y%m%dT%H%M%SZ"), now.strftime("%Y%m%d")
    empty = hashlib.sha256(b"").hexdigest()
    host = f"{HOST}:{PORT}"
    headers = {"host": host, "x-amz-content-sha256": empty, "x-amz-date": amz}
    names = ";".join(sorted(headers))
    canon = "\n".join(["GET", path, query, "".join(f"{k}:{headers[k]}\n" for k in sorted(headers)), names, empty])
    scope = f"{day}/{REGION}/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amz, scope, hashlib.sha256(canon.encode()).hexdigest()])
    k = sign(sign(sign(sign(("AWS4" + sk).encode(), day), REGION), "s3"), "aws4_request")
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    headers["authorization"] = f"AWS4-HMAC-SHA256 Credential={ak}/{scope}, SignedHeaders={names}, Signature={sig}"
    # The engine speaks TLS with its own certificate on loopback only.
    ctx = ssl.create_default_context()
    ctx.check_hostname, ctx.verify_mode = False, ssl.CERT_NONE
    c = http.client.HTTPSConnection(HOST, PORT, timeout=5, context=ctx)
    c.request("GET", path + ("?" + query if query else ""), headers=headers)
    r = c.getresponse()
    body = r.read(1 << 20)
    if r.status != 200:
        raise SystemExit(1)
    return body if raw else json.loads(body)


BUCKET = re.compile(r"^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$")


def xml_text(body, tag):
    m = re.search(rb"<(?:\w+:)?" + tag.encode() + rb">([^<]{1,32})</", body)
    return m.group(1).decode() if m else None


def optional(fn):
    """One field the account may not read: absent instead of failing the run."""
    try:
        return fn()
    except (SystemExit, Exception):
        return None


def bucket_details(use, ak, sk):
    """Per-bucket facts for the targets page (observation v3 bucket_details).
    Needs s3:GetBucketQuota, s3:GetBucketObjectLockConfiguration and
    s3:GetBucketVersioning on arn:aws:s3:::* in the read-only policy; a
    missing right leaves that field out."""
    usage = use.get("buckets_usage") or {}
    out = []
    for name in sorted(usage)[:64]:
        if not BUCKET.match(name):
            continue
        row = {"name": name}
        b = usage[name] or {}
        for key, src in (("size_bytes", "size"), ("objects", "objects_count")):
            if isinstance(b.get(src), int) and b[src] >= 0:
                row[key] = b[src]
        quota = optional(lambda: get(f"/rustfs/admin/v3/quota/{name}", ak, sk))
        if isinstance(quota, dict):
            q = quota.get("quota")
            row["quota_bytes"] = q if isinstance(q, int) and q >= 0 else 0
        lock = optional(lambda: get(f"/{name}", ak, sk, "object-lock=", raw=True))
        if lock is not None:
            mode, days = xml_text(lock, "Mode"), xml_text(lock, "Days")
            if mode in ("COMPLIANCE", "GOVERNANCE") and days and days.isdigit() and 1 <= int(days) <= 36500:
                row["lock_mode"], row["lock_days"] = mode, int(days)
        ver = optional(lambda: get(f"/{name}", ak, sk, "versioning=", raw=True))
        if ver is not None and xml_text(ver, "Status") in ("Enabled", "Suspended"):
            row["versioning"] = xml_text(ver, "Status")
        out.append(row)
    return out


STATES = {"waiting_for_replacement", "running", "incomplete", "unrecoverable", "cleanup_pending", "completed", "unknown"}


def short(text):
    text = "".join(c if " " <= c <= "~" else " " for c in str(text or ""))
    return text[:160]


def recovery(info, ak, sk):
    """Replacement recovery view (observation v3 pool.recovery). The engine
    asks admin:Heal for this read; without it the block is left out."""
    rec = optional(lambda: get("/rustfs/admin/v4/heal/replacement-recovery", ak, sk))
    if not isinstance(rec, dict):
        return None
    cluster = rec.get("cluster") or {}
    out = {"definitive": cluster.get("definitive") is True, "records": [], "blocked": []}
    for r in (cluster.get("records") or [])[:16]:
        state = r.get("state")
        out["records"].append({"state": state if state in STATES else "unknown",
                               "targets": min(len(r.get("targetSlots") or []), 25),
                               "reason": short(r.get("reason"))})
    for b in (rec.get("localBlocked") or [])[:16]:
        since = b.get("blockedSince")
        if not isinstance(since, int) or since <= 0:
            continue
        out["blocked"].append({"reason": short(b.get("reason")) or "unknown",
                               "since": datetime.datetime.fromtimestamp(since, datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
                               "reserves_targets": b.get("reservesTargets") is True})
    drives = [d for s in (info.get("servers") or []) for d in (s.get("drives") or [])]
    if drives:
        out["unidentified_drives"] = sum(1 for d in drives if d.get("state") == "ok" and not d.get("uuid"))
    return out


def main():
    try:
        vals = [l.split("=", 1)[-1].strip() for l in open(KEYFILE).read().split("\n") if l.strip()]
        ak, sk = vals[0], vals[1]
        info = get("/rustfs/admin/v3/info", ak, sk)
        info = info.get("info", info)
        use = get("/rustfs/admin/v3/datausageinfo", ak, sk)
        out = {}
        for key, val in (("buckets", (info.get("buckets") or {}).get("count")),
                         ("objects", (info.get("objects") or {}).get("count")),
                         ("data_bytes", (info.get("usage") or {}).get("size")),
                         ("usable_bytes", use.get("total_capacity")),
                         ("used_raw_bytes", use.get("total_used_capacity"))):
            if isinstance(val, int) and val >= 0:
                out[key] = val
        rec = recovery(info, ak, sk)
        if rec is not None:
            out["recovery"] = rec
        details = bucket_details(use, ak, sk)
        if details:
            out["bucket_details"] = details
        parity = (info.get("backend") or {}).get("standardSCParity")
        if isinstance(parity, int) and parity >= 1:
            out["parity"] = parity
        print(json.dumps(out))
    except SystemExit:
        raise
    except Exception:
        raise SystemExit(1)


main()
