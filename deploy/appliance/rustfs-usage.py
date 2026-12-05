#!/usr/bin/env python3 -I
"""Read-only RustFS usage collector.

Reads the engine's own numbers with a read-only admin account (policy with
admin:ServerInfo, admin:StorageInfo and admin:DataUsageInfo only) and prints
a JSON object with the optional pool usage fields of storage observation v3.
Prints nothing and exits 1 on any failure, so the web shows "Unbekannt".
The key file holds two lines: access key, secret key (optionally name=value). Never printed.
"""
import datetime, hashlib, hmac, http.client, json, ssl, sys

HOST, PORT, REGION = "127.0.0.1", 9120, "us-east-1"
KEYFILE = sys.argv[1] if len(sys.argv) > 1 else "/var/lib/ubos-lab-keys/ubos-dashboard.key"


def sign(k, m):
    return hmac.new(k, m.encode(), hashlib.sha256).digest()


def get(path, ak, sk):
    now = datetime.datetime.now(datetime.timezone.utc)
    amz, day = now.strftime("%Y%m%dT%H%M%SZ"), now.strftime("%Y%m%d")
    empty = hashlib.sha256(b"").hexdigest()
    host = f"{HOST}:{PORT}"
    headers = {"host": host, "x-amz-content-sha256": empty, "x-amz-date": amz}
    names = ";".join(sorted(headers))
    canon = "\n".join(["GET", path, "", "".join(f"{k}:{headers[k]}\n" for k in sorted(headers)), names, empty])
    scope = f"{day}/{REGION}/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amz, scope, hashlib.sha256(canon.encode()).hexdigest()])
    k = sign(sign(sign(sign(("AWS4" + sk).encode(), day), REGION), "s3"), "aws4_request")
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    headers["authorization"] = f"AWS4-HMAC-SHA256 Credential={ak}/{scope}, SignedHeaders={names}, Signature={sig}"
    # The engine speaks TLS with its own certificate on loopback only.
    ctx = ssl.create_default_context()
    ctx.check_hostname, ctx.verify_mode = False, ssl.CERT_NONE
    c = http.client.HTTPSConnection(HOST, PORT, timeout=5, context=ctx)
    c.request("GET", path, headers=headers)
    r = c.getresponse()
    body = r.read(1 << 20)
    if r.status != 200:
        raise SystemExit(1)
    return json.loads(body)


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
        parity = (info.get("backend") or {}).get("standardSCParity")
        if isinstance(parity, int) and parity >= 1:
            out["parity"] = parity
        print(json.dumps(out))
    except SystemExit:
        raise
    except Exception:
        raise SystemExit(1)


main()
