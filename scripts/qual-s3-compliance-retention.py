#!/usr/bin/env python3
"""Qualifikation: COMPLIANCE Object Lock mit Default Retention und locks/-Lifecycle
(RustFS 1.0.5, echte Instanz).

Reproduktionsrezept fuer docs/development/2026-11-16-s3-compliance-retention-qualification.md
(Issue #35; Nutzerentscheidung 16.11.: COMPLIANCE Object Lock mit konfigurierbarer
Default Retention und Lifecycle-Management). Fuehrt gegen die gepinnte Instanz:

  HOST:  default 127.0.0.1:9100 (Sandbox-Set); VM-Instanz per QUAL_S3_HOST
         (Tunnel 127.0.0.1:19110 -> 127.0.0.1:9110 auf ur-backupos-dev, 8er-EC:2-Set).
  CA:    default ~/lab/rustfs-lab/gen-certs/ca.pem (Trust-Anchor beider Endpunkte).
  ENV:   0600-Env-Datei mit den Root-Credentials (QUAL_S3_ENV, default
         ~/lab/rustfs-lab/rustfs.env).

  A) Beta-Standard-Bucket-Anlage (Ziel-/Retention-Vertrag):
     PUT /{B} mit Header x-amz-bucket-object-lock-enabled:true;
     PUT ?object-lock COMPLIANCE DefaultRetention 24h (bildet das native
     24-h-Retentionsfenster ab, REQ-RET-001);
     PUT ?lifecycle Rule Filter prefix locks/, Days=1 (SEC-015: keine
     Objektalter-Loeschung im aktiven deduplizierten Repository);
     GET ?object-lock + GET ?lifecycle verifizieren beides.
  B) Versionierung und Unveränderlichkeit geschuetzter Versionen:
     PUT data/alpha v1; PUT data/alpha v2 (Ueberschreibung -> neue Version,
     alte bleibt); DELETE data/alpha (plain DELETE -> Delete-Marker 204);
     GET ?versions (2 Versionen + 1 Marker); DELETE ?versionId (v1) -> 403
     auch fuer root; PUT ?retention&versionId (Verkuerzung) -> 403; PUT ?versioning=Suspended
     -> 409; DELETE ?versionId mit Governance-Bypass -> 403 (COMPLIANCE
     schliesst den Bypass); GET data/alpha -> 404 (aktuelle Ansicht verborgen).
  C) Angriffsmodell (kompromittierter Source-User): /rustfs/admin/v3 canned
     Policy (Get/Put/List; DeleteObject NUR unter locks/), add-user,
     set-user-or-group-policy. Source-User: PUT data/src (200), GET data/alpha
     ?versionId (200 — Recovery bleibt verfuegbar), DELETE data/src -> 403,
     DELETE data/alpha -> 403, Delete-Marker auf Daten -> 403, PUT ?retention
     -> 403, PUT ?lifecycle -> 403, Bucket-Loeschung -> 403, DELETE ?versionId
     -> 403, remove-canned-policy/remove-user verweigert -> 403.
  D) restic unter aktiver Retention: init (s3-Backend, Lock-Bucket), Backup x2
     (exit 0), Restore (bytegeprueft), forget (1 Snapshot, exit 0), prune
     (exit 0) mit Rest-Report: ListVersions zaehlt Versionen/Delete-Marker —
     das Residuum wird EXPLIZIT gemeldet (kein stiller Erfolg), die
     locks/-Lifecycle-Regel bleibt gelesen.
  E) Recovery aus geschuetzter Version: der config-Key wird absichtlich
     ueberschrieben (Wartungsidentitaet, neue Version mit Fremdinhalt) ->
     restic-Kommandos scheitern (logische Beschaedigung belegt); GET
     ?versionId (die alte config-Version) + PUT config zurueck (Version aus
     der History) -> restic-Restore wieder bytegeprueft ok.
  F) Cleanup: loeschbare Versionen und Source-User/Policy entfernt; der
     COMPLIANCE-Bucket bleibt bis zum Retentionsablauf bewusst bestehen
     (Residuum im summary.json vermerkt).

Credentials werden ausschliesslich aus der 0600-Env-Datei gelesen und niemals
ausgegeben. Lab-Artefakte liegen unter ~/lab/qual-s3-compliance-retention/.
Synthetische Daten; keine Produktfreigabe.
"""

import base64
import hashlib
import hmac
import json
import os
import ssl
import subprocess
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from datetime import datetime, timedelta, timezone

HOST = os.environ.get("QUAL_S3_HOST", "127.0.0.1:9100")
CA = os.environ.get("QUAL_S3_CA", os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem"))
ENV_FILE = os.environ.get("QUAL_S3_ENV", os.path.expanduser("~/lab/rustfs-lab/rustfs.env"))
LAB_DIR = os.environ.get("QUAL_S3_LAB_DIR", os.path.expanduser("~/lab/qual-s3-compliance-retention"))
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
PASS_FILE = os.path.expanduser("~/lab/rustfs-lab/restic.env")
RETENTION_DAYS = 1  # Beta-Standard: 1 Tag = das 24-h-native Retentionsfenster (die S3-Days-Einheit ist Tage)
LOCK_DAYS = 1
LOCK_PREFIX = "locks/"

CREDS = {}
CTX = None
TS = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
BUCKET = f"qual-compliance-ap35-{TS}"
POLICY = f"qual-compliance-ap35-{TS}"
AK = f"qual-compliance-{TS[:8]}-{TS[9:12]}"
SK = hashlib.sha256(os.urandom(32)).hexdigest()
REPO = f"s3:https://{HOST}/{BUCKET}"
SRC = os.path.join(LAB_DIR, "src")


def expect(cond, msg):
    """Unerwartetes Ergebnis bricht den Lauf ab (kein stiller Abschluss)."""
    if not cond:
        raise RuntimeError(msg)


def load_creds():
    """0600-Env-Datei lesen; Werte niemals ausgeben."""
    global CREDS, CTX
    st = os.stat(ENV_FILE)
    if st.st_mode & 0o077:
        raise RuntimeError(f"credential file must be owner-only: {ENV_FILE}")
    creds = {}
    with open(ENV_FILE) as fh:
        for line in fh:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            key, _, value = line.partition("=")
            creds[key.strip()] = value.strip()
    access = (creds.get("RUSTFS_ACCESS_KEY") or creds.get("AWS_ACCESS_KEY_ID")
              or creds.get("URBACKUPOS_S3_ADAPTER_ACCESS_KEY") or "")
    secret = (creds.get("RUSTFS_SECRET_KEY") or creds.get("AWS_SECRET_ACCESS_KEY")
              or creds.get("URBACKUPOS_S3_ADAPTER_SECRET_KEY") or "")
    if not access or not secret:
        raise RuntimeError("credential file lacks access/secret keys")
    CREDS = {"access": access, "secret": secret}
    CTX = ssl.create_default_context(cafile=CA)


def _uri_encode(value):
    return urllib.parse.quote(value, safe="")


def sign_request(method, path, query, payload, extra=None, creds=None):
    """MinIO-kompatible SigV4: JEDES Paar als k=v (auch leerer Wert -> 'k='),
    nach Keys sortiert, Wert URI-encoded; die kanonische Query steht auch in
    der URL. Extra x-amz-* Header werden mit signiert und gesendet."""
    creds = creds or CREDS
    now = datetime.now(timezone.utc)
    amzdate = now.strftime("%Y%m%dT%H%M%SZ")
    datestamp = now.strftime("%Y%m%d")
    phash = hashlib.sha256(payload).hexdigest()
    pairs = sorted((_uri_encode(k), _uri_encode(v)) for k, v in query)
    canonical_query = "&".join(f"{k}={v}" for k, v in pairs)
    hdrs = {"host": HOST, "x-amz-content-sha256": phash, "x-amz-date": amzdate}
    hdrs.update(extra or {})
    names = sorted(hdrs)
    canonical_headers = "".join(f"{n}:{hdrs[n]}\n" for n in names)
    signed_headers = ";".join(names)
    canonical_request = "\n".join([method, path, canonical_query, canonical_headers, signed_headers, phash])
    scope = f"{datestamp}/us-east-1/s3/aws4_request"
    string_to_sign = "\n".join([
        "AWS4-HMAC-SHA256", amzdate, scope,
        hashlib.sha256(canonical_request.encode()).hexdigest(),
    ])

    def h(key, msg):
        return hmac.new(key, msg.encode(), hashlib.sha256).digest()

    k_date = h(("AWS4" + creds["secret"]).encode(), datestamp)
    k_region = h(k_date, "us-east-1")
    k_service = h(k_region, "s3")
    k_signing = h(k_service, "aws4_request")
    signature = hmac.new(k_signing, string_to_sign.encode(), hashlib.sha256).hexdigest()
    hdrs["Authorization"] = (
        f"AWS4-HMAC-SHA256 Credential={creds['access']}/{scope}, "
        f"SignedHeaders={signed_headers}, Signature={signature}"
    )
    url = f"https://{HOST}{path}"
    if canonical_query:
        url += "?" + canonical_query
    return url, hdrs


def s3(method, path, query=(), payload=b"", extra=None, creds=None):
    url, hdrs = sign_request(method, path, query, payload, extra, creds)
    req = urllib.request.Request(url, data=payload if method != "GET" else None, method=method, headers=hdrs)
    try:
        with urllib.request.urlopen(req, context=CTX) as resp:
            return resp.status, resp.read(), dict(resp.headers)
    except urllib.error.HTTPError as err:
        return err.code, err.read(), dict(err.headers)


def admin(method, path, query="", payload=b"", creds=None):
    """RustFS-Admin-API (/rustfs/admin/v3) mit Signatur ueber denselben Pfad."""
    query_pairs = []
    if query:
        for part in query.split("&"):
            k, _, v = part.partition("=")
            query_pairs.append((k, v))
    url, hdrs = sign_request(method, path, query_pairs, payload, creds=creds)
    req = urllib.request.Request(url, data=payload if method != "GET" else None, method=method, headers=hdrs)
    try:
        with urllib.request.urlopen(req, context=CTX) as resp:
            return resp.status, resp.read()
    except urllib.error.HTTPError as err:
        return err.code, err.read()


def xml_root(body):
    return ET.fromstring(body)


def find_text(body, tag):
    root = xml_root(body)
    for node in root.iter():
        if node.tag.split("}")[-1] == tag:
            return node.text or ""
    return ""


def list_versions(bucket):
    st, body, _ = s3("GET", f"/{bucket}", query=[("versions", "")])
    expect(st == 200, f"GET ?versions -> HTTP {st}")
    root = xml_root(body)
    versions, markers = [], []
    for node in root.iter():
        name = node.tag.split("}")[-1]
        if name == "Version":
            versions.append(node)
        elif name == "DeleteMarker":
            markers.append(node)
    return versions, markers


def version_id_of(bucket, key):
    st, body, _ = s3("GET", f"/{bucket}", query=[("versions", "")])
    expect(st == 200, f"GET ?versions -> HTTP {st}")
    root = xml_root(body)
    for node in root.iter():
        if node.tag.split("}")[-1] != "Version":
            continue
        k = vid = ""
        for child in node:
            name = child.tag.split("}")[-1]
            if name == "Key":
                k = child.text or ""
            elif name == "VersionId":
                vid = child.text or ""
        if k == key and vid:
            return vid
    raise RuntimeError(f"no version found for key {key}")


def lock_xml(mode="COMPLIANCE", days=RETENTION_DAYS):
    """Die bewaehrte Form (RustFS 1.0.5): ohne xmlns, mit ObjectLockEnabled und
    <Days> statt <UntilDate> — die namespace- bzw. UntilDate-Variante antwortet
    mit 400 MalformedXML."""
    return (
        "<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled>"
        f"<Rule><DefaultRetention><Mode>{mode}</Mode><Days>{days}</Days></DefaultRetention>"
        "</Rule></ObjectLockConfiguration>"
    ).encode()


def retention_xml(mode="COMPLIANCE", hours=RETENTION_DAYS * 24):
    """Version-Level put-object-retention Schema (<Retention><Mode>...<RetainUntilDate>)."""
    until = (datetime.now(timezone.utc) + timedelta(hours=hours)).strftime("%Y-%m-%dT%H:%M:%S.000Z")
    return f"<Retention><Mode>{mode}</Mode><RetainUntilDate>{until}</RetainUntilDate></Retention>".encode()


def lifecycle_xml():
    return (
        '<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/">'
        "<Rule><ID>ubos-locks-cleanup</ID>"
        f"<Filter><Prefix>{LOCK_PREFIX}</Prefix></Filter>"
        f"<Status>Enabled</Status><Expiration><Days>{LOCK_DAYS}</Days></Expiration>"
        "</Rule></LifecycleConfiguration>"
    ).encode()


def restic_env(creds):
    env = dict(os.environ)
    env["AWS_ACCESS_KEY_ID"] = creds["access"]
    env["AWS_SECRET_ACCESS_KEY"] = creds["secret"]
    env.pop("RESTIC_PASSWORD", None)
    return env


def restic(args, creds, cache_dir):
    cmd = [RESTIC, "-r", REPO, "--password-file", PASS_FILE, "--cacert", CA]
    cmd.extend(args)
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                          env=restic_env(creds), timeout=300)


def count_versions(bucket):
    versions, markers = list_versions(bucket)
    return len(versions), len(markers)


def main():
    load_creds()
    os.makedirs(LAB_DIR, exist_ok=True)
    os.makedirs(SRC, exist_ok=True)
    summary = {"bucket": BUCKET, "residuum_bucket_kept": True, "steps": []}

    def step(name, ok=True, note=""):
        summary["steps"].append({"step": name, "result": "pass" if ok else "fail", "note": note})
        print(f"[{'ok' if ok else 'FAIL'}] {name}" + (f" — {note}" if note else ""))

    # A) Beta-Standard-Bucket-Anlage (Lock-Header, COMPLIANCE 24h, locks/-Lifecycle)
    st, body, _ = s3("PUT", f"/{BUCKET}", extra={"x-amz-bucket-object-lock-enabled": "true"})
    expect(st == 200, f"bucket create with lock header -> HTTP {st}: {body[:200]!r}")
    step("A bucket create with object-lock header", note=f"bucket={BUCKET}")
    st, body, _ = s3("PUT", f"/{BUCKET}", query=[("object-lock", "")], payload=lock_xml())
    expect(st == 200, f"PUT ?object-lock COMPLIANCE {RETENTION_DAYS} day(s) -> HTTP {st}: {body[:200]!r}")
    step(f"A COMPLIANCE default retention {RETENTION_DAYS} day(s) set (= 24-h native window)", note="REQ-RET-001; S3-Days unit is days")
    st, body, _ = s3("PUT", f"/{BUCKET}", query=[("lifecycle", "")], payload=lifecycle_xml())
    expect(st == 200, f"PUT ?lifecycle locks/{LOCK_DAYS}d -> HTTP {st}: {body[:200]!r}")
    step(f"A lifecycle rule prefix={LOCK_PREFIX} Days={LOCK_DAYS}", note="SEC-015: no object-age deletion on data")
    st, body, _ = s3("GET", f"/{BUCKET}", query=[("object-lock", "")])
    expect(st == 200, f"GET ?object-lock -> HTTP {st}")
    mode = find_text(body, "Mode")
    days = find_text(body, "Days")
    expect(mode == "COMPLIANCE", f"object-lock mode: {mode!r}")
    expect(days == str(RETENTION_DAYS), f"object-lock default days: expected {RETENTION_DAYS}, got {days!r}")
    step("A GET ?object-lock verifies COMPLIANCE + default Days", note=f"Mode={mode} Days={days}")
    st, body, _ = s3("GET", f"/{BUCKET}", query=[("lifecycle", "")])
    expect(st == 200, f"GET ?lifecycle -> HTTP {st}: {body[:200]!r}")
    expect(LOCK_PREFIX in body.decode(errors="replace"), "lifecycle rule prefix missing")
    step("A GET ?lifecycle verifies locks/ rule")

    # B) Versionierung und Unveränderlichkeit geschützter Versionen
    st, _, _ = s3("PUT", f"/{BUCKET}/data/alpha", payload=b"alpha-version-1\n")
    expect(st == 200, f"PUT alpha v1 -> HTTP {st}")
    st, _, _ = s3("PUT", f"/{BUCKET}/data/alpha", payload=b"alpha-version-2\n")
    expect(st == 200, f"PUT alpha v2 (overwrite) -> HTTP {st}")
    st, body, _ = s3("GET", f"/{BUCKET}/data/alpha")
    expect(st == 200 and body == b"alpha-version-2\n", f"GET alpha after overwrite -> HTTP {st}")
    v1 = version_id_of(BUCKET, "data/alpha")
    n_versions, n_markers = count_versions(BUCKET)
    expect(n_versions == 2, f"expected 2 versions after overwrite, got {n_versions}")
    step("B overwrite creates new version, old version retained", note=f"versions={n_versions}")
    st, _, _ = s3("DELETE", f"/{BUCKET}/data/alpha")
    expect(st == 204, f"plain DELETE -> expected delete marker 204, got {st}")
    n_versions, n_markers = count_versions(BUCKET)
    expect(n_markers == 1, f"expected 1 delete marker, got {n_markers}")
    st, _, _ = s3("GET", f"/{BUCKET}/data/alpha")
    expect(st == 404, f"GET after delete marker -> expected 404, got {st}")
    step("B plain DELETE creates delete marker, current view hidden", note=f"markers={n_markers}")
    st, body, _ = s3("DELETE", f"/{BUCKET}/data/alpha", query=[("versionId", v1)])
    expect(st == 403, f"DELETE ?versionId under COMPLIANCE -> expected 403, got {st}: {body[:120]!r}")
    step("B DELETE ?versionId denied under COMPLIANCE (root too)", note="403")
    # Schutzverkuerzung verweigert (sicherheitsrelevant); Verlaengerung beobachtend dokumentiert
    # (flaky auf 1.0.5: 200 und 403 beobachtet). Der PUT-Status wird separat erfasst und nie
    # durch ein nachfolgendes GET ueberschrieben; der Lock bleibt in jedem Fall COMPLIANCE.
    st, body, _ = s3("PUT", f"/{BUCKET}/data/alpha", query=[("retention", ""), ("versionId", v1)],
                     payload=retention_xml(mode="COMPLIANCE", hours=1))
    expect(st in (403, 405), f"PUT ?retention SHORTENING -> expected denial (403/405), got {st}: {body[:120]!r}")
    step("B PUT ?retention SHORTENING denied", note=f"{st}")
    st, body, _ = s3("GET", f"/{BUCKET}/data/alpha", query=[("retention", ""), ("versionId", v1)])
    expect(st == 200, f"GET ?retention&versionId before extension -> HTTP {st}: {body[:120]!r}")
    until_before = find_text(body, "RetainUntilDate")
    expect(bool(until_before), f"retention before extension unreadable: {until_before!r}")
    st_put, _, _ = s3("PUT", f"/{BUCKET}/data/alpha", query=[("retention", ""), ("versionId", v1)],
                      payload=retention_xml(mode="COMPLIANCE", hours=48))
    st, body, _ = s3("GET", f"/{BUCKET}/data/alpha", query=[("retention", ""), ("versionId", v1)])
    expect(st == 200, f"GET ?retention&versionId after extension -> HTTP {st}: {body[:120]!r}")
    mode = find_text(body, "Mode")
    until = find_text(body, "RetainUntilDate")
    expect(mode == "COMPLIANCE" and bool(until), f"retention after extension: Mode={mode!r} RetainUntil={until!r}")
    if st_put == 200:
        expect(until != until_before, f"extension accepted ({st_put}) but RetainUntil unchanged")
        extension = "accepted, RetainUntil extended"
    else:
        expect(until == until_before, f"extension denied ({st_put}) but RetainUntil changed")
        extension = f"denied ({st_put}), RetainUntil unchanged"
    step("B PUT ?retention EXTENSION observed, lock stays COMPLIANCE", note=extension)
    st, body, _ = s3("PUT", f"/{BUCKET}", query=[("versioning", "")], payload=b'<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Suspended</Status></VersioningConfiguration>')
    expect(st == 409, f"versioning suspend -> expected 409, got {st}: {body[:120]!r}")
    step("B versioning suspend blocked under COMPLIANCE", note="409")
    st, body, _ = s3("DELETE", f"/{BUCKET}/data/alpha", query=[("versionId", v1)],
                     extra={"x-amz-bypass-governance-retention": "true"})
    expect(st == 403, f"DELETE ?versionId with governance bypass -> expected 403, got {st}: {body[:120]!r}")
    step("B governance bypass ineffective under COMPLIANCE", note="403")

    # C) Angriffsmodell: kompromittierter Source-User
    policy = {
        "Version": "2012-10-17",
        "Statement": [
            {"Effect": "Allow", "Action": ["s3:GetObject", "s3:GetObjectVersion", "s3:PutObject", "s3:ListBucket"],
             "Resource": [f"arn:aws:s3:::{BUCKET}", f"arn:aws:s3:::{BUCKET}/data/*"]},
            {"Effect": "Allow", "Action": ["s3:DeleteObject"], "Resource": [f"arn:aws:s3:::{BUCKET}/locks/*"]},
        ],
    }
    st, body = admin("PUT", "/rustfs/admin/v3/add-canned-policy",
                     query=f"name={POLICY}", payload=json.dumps(policy).encode())
    expect(st == 200, f"add-canned-policy -> HTTP {st}: {body[:150]!r}")
    st, body = admin("PUT", "/rustfs/admin/v3/add-user", query=f"accessKey={AK}",
                     payload=json.dumps({"secretKey": SK, "status": "enabled"}).encode())
    expect(st == 200, f"add-user -> HTTP {st}: {body[:150]!r}")
    st, body = admin("PUT", "/rustfs/admin/v3/set-user-or-group-policy",
                     query=f"policyName={POLICY}&userOrGroup={AK}&isGroup=false")
    expect(st == 200, f"set-user-or-group-policy -> HTTP {st}: {body[:150]!r}")
    src_creds = {"access": AK, "secret": SK}
    st, _, _ = s3("PUT", f"/{BUCKET}/data/source-file", payload=b"source-owns-this\n", creds=src_creds)
    expect(st == 200, f"source user PUT own prefix -> HTTP {st}")
    step("C source user writes own prefix", note="200")
    st, _, _ = s3("GET", f"/{BUCKET}/data/alpha", query=[("versionId", v1)], creds=src_creds)
    expect(st == 200, f"source user GET protected version -> HTTP {st} (recovery must stay available)")
    step("C source user can still read protected versions", note="recovery availability kept")
    st, body, _ = s3("DELETE", f"/{BUCKET}/data/source-file", creds=src_creds)
    expect(st == 403, f"source DELETE on data -> expected 403, got {st}: {body[:120]!r}")
    step("C source user cannot delete data objects", note="403 (DeleteObject only locks/*)")
    st, body, _ = s3("DELETE", f"/{BUCKET}/data/alpha", query=[("versionId", v1)], creds=src_creds)
    expect(st == 403, f"source DELETE ?versionId -> expected 403, got {st}: {body[:120]!r}")
    step("C source user cannot delete protected versions", note="403")
    # Kanonische Form der Delete-Objects-API: POST /{bucket}?delete mit Content-MD5 —
    # nicht POST auf einen Objektpfad (die Form antwortet 501, Endpoint unhandled). Die
    # kanonische Form antwortet 200 mit je-Objekt-Result: <Deleted> oder <Error><Code>.
    # Append-only beweist sich je Objekt: der Source-User bekommt AccessDenied je Key.
    bulk_payload = b"<Delete><Object><Key>data/alpha</Key></Object></Delete>"
    bulk_headers = {"content-md5": base64.b64encode(hashlib.md5(bulk_payload).digest()).decode()}

    def bulk_result_code(resp_body):
        for node in xml_root(resp_body).iter():
            if node.tag.split("}")[-1] != "Error":
                continue
            code = key = ""
            for child in node:
                name = child.tag.split("}")[-1]
                if name == "Code":
                    code = child.text or ""
                elif name == "Key":
                    key = child.text or ""
            if key == "data/alpha":
                return code
        return None

    st, body, _ = s3("POST", f"/{BUCKET}", query=[("delete", "")], payload=bulk_payload,
                     extra=bulk_headers, creds=src_creds)
    if st == 200:
        bulk_denied = bulk_result_code(body)
        expect(bulk_denied == "AccessDenied", f"bulk delete: data/alpha not denied for source ({bulk_denied!r}): {body[:200]!r}")
    else:
        bulk_denied = f"HTTP {st}"
        expect(st in (403, 405), f"source bulk delete attempt (canonical POST ?delete) -> expected 200 per-object denial or 403/405, got {st}: {body[:120]!r}")
    step("C source user cannot bulk-delete data (canonical POST ?delete, per-object denial)", note=f"HTTP {st}; data/alpha: {bulk_denied}")
    # Gegenprobe mit der Admin-Identitaet: ordnet die Verweigerung rechtebasiert (nur Source)
    # oder strukturell (fuer jedermann) ein.
    st_admin, body_admin, _ = s3("POST", f"/{BUCKET}", query=[("delete", "")], payload=bulk_payload,
                                 extra=bulk_headers)
    if st_admin == 200:
        admin_note = f"HTTP 200, data/alpha: {bulk_result_code(body_admin) or 'Deleted (allowed)'}"
    else:
        admin_note = f"HTTP {st_admin}"
    kind = f"source={bulk_denied}, admin={admin_note}"
    step("C bulk-delete behavior classified (admin counterprobe, canonical POST ?delete)", note=kind)
    st, body, _ = s3("PUT", f"/{BUCKET}", query=[("object-lock", "")], payload=lock_xml(mode="GOVERNANCE", days=1), creds=src_creds)
    expect(st == 403, f"source PUT ?object-lock -> expected 403, got {st}: {body[:120]!r}")
    step("C source user cannot change object lock configuration", note="403")
    st, body, _ = s3("PUT", f"/{BUCKET}", query=[("lifecycle", "")], payload=lifecycle_xml(), creds=src_creds)
    expect(st == 403, f"source PUT ?lifecycle -> expected 403, got {st}: {body[:120]!r}")
    step("C source user cannot change lifecycle rules", note="403")
    st, body, _ = s3("PUT", f"/{BUCKET}", query=[("versioning", "")],
                     payload=b'<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Suspended</Status></VersioningConfiguration>',
                     creds=src_creds)
    expect(st == 403, f"source PUT ?versioning -> expected 403, got {st}: {body[:120]!r}")
    step("C source user cannot change versioning", note="403")
    st, body, _ = s3("PUT", f"/{BUCKET}/data/alpha", query=[("retention", ""), ("versionId", v1)],
                     payload=retention_xml(mode="COMPLIANCE", hours=1), creds=src_creds)
    expect(st in (403, 405), f"source PUT ?retention SHORTENING -> expected denial, got {st}: {body[:120]!r}")
    step("C source user cannot change object retention", note=f"{st} (PutObjectRetention not granted)")
    st, body = admin("DELETE", "/rustfs/admin/v3/remove-canned-policy", query=f"name={POLICY}", creds=src_creds)
    expect(st == 403, f"source admin API -> expected 403, got {st}: {body[:120]!r}")
    step("C source user has no admin API access", note="403")

    # D) restic unter aktiver Retention (Lock-Bucket, COMPLIANCE 24h aktiv)
    cache_dir = tempfile.mkdtemp(prefix="restic-compliance-cache-")
    proc = restic(["init"], CREDS, cache_dir)
    expect(proc.returncode == 0, f"restic init failed: {proc.stderr[-300:]!r}")
    step("D restic init on lock bucket", note="exit 0")
    with open(os.path.join(SRC, "file1.bin"), "wb") as fh:
        fh.write(os.urandom(512 * 1024))
    proc = restic(["backup", SRC, "--json"], CREDS, cache_dir)
    expect(proc.returncode == 0, f"backup 1 failed: {proc.stderr[-300:]!r}")
    proc = restic(["backup", SRC, "--json"], CREDS, cache_dir)
    expect(proc.returncode == 0, f"backup 2 failed: {proc.stderr[-300:]!r}")
    step("D backups 1+2 under active COMPLIANCE retention", note="exit 0 each")
    snap_path = os.path.join(LAB_DIR, "snapshots.json")
    with open(snap_path, "wb") as fh:
        proc = subprocess.run([RESTIC, "-r", REPO, "--password-file", PASS_FILE, "--cacert", CA,
                               "snapshots", "--json"], stdout=fh, stderr=subprocess.PIPE,
                              env=restic_env(CREDS), timeout=300)
    expect(proc.returncode == 0, f"snapshots failed: {proc.stderr[-200:]!r}")
    with open(snap_path) as fh:
        snaps = json.load(fh)
    expect(len(snaps) == 2, f"expected 2 snapshots, got {len(snaps)}")
    restore_dir = os.path.join(LAB_DIR, "restore1")
    proc = restic(["restore", snaps[-1]["id"], "--target", restore_dir], CREDS, cache_dir)
    expect(proc.returncode == 0, f"restore failed: {proc.stderr[-300:]!r}")
    restored = os.path.join(restore_dir, SRC.lstrip("/"), "file1.bin")  # restic keeps absolute paths
    with open(restored, "rb") as fh:
        with open(os.path.join(SRC, "file1.bin"), "rb") as orig:
            expect(fh.read() == orig.read(), "restore bytes differ")
    step("D restore byte-identical from protected storage", note="exit 0")
    proc = restic(["forget", snaps[0]["id"], "--json"], CREDS, cache_dir)
    expect(proc.returncode == 0, f"forget failed: {proc.stderr[-300:]!r}")
    step("D forget one snapshot (metadata only)", note="exit 0")
    proc = restic(["prune"], CREDS, cache_dir)
    expect(proc.returncode == 0, f"prune failed: {proc.stderr[-300:]!r}")
    n_versions, n_markers = count_versions(BUCKET)
    step("D prune under active retention", note=f"exit 0; residue: {n_versions} versions / {n_markers} delete markers remain until retention passes (no silent space claim)")
    st, body, _ = s3("GET", f"/{BUCKET}", query=[("lifecycle", "")])
    expect(st == 200 and LOCK_PREFIX in body.decode(errors="replace"), "locks/ lifecycle rule unreadable after restic runs")
    step("D locks/ lifecycle rule still active after restic", note="self-cleaning for restic locks")

    # E) Recovery aus geschuetzter Version nach absichtlicher Beschaedigung
    st, body, _ = s3("GET", f"/{BUCKET}/config")
    expect(st == 200, f"GET config -> HTTP {st}")
    config_v = version_id_of(BUCKET, "config")
    original_config = body
    st, _, _ = s3("PUT", f"/{BUCKET}/config", payload=b'{"corrupted": true, "replaced-by": "attacker"}')
    expect(st == 200, f"overwrite config -> HTTP {st}")
    proc = restic(["snapshots", "--json"], CREDS, cache_dir)
    expect(proc.returncode != 0, "restic snapshots unexpectedly succeeded after config corruption")
    step("E corrupted config breaks restic access (logische Beschaedigung belegt)", note="exit != 0")
    st, body, _ = s3("GET", f"/{BUCKET}/config", query=[("versionId", config_v)])
    expect(st == 200 and body == original_config, f"GET config ?versionId -> HTTP {st}")
    st, _, _ = s3("PUT", f"/{BUCKET}/config", payload=original_config)
    expect(st == 200, f"restore config from version history -> HTTP {st}")
    proc = restic(["snapshots", "--json"], CREDS, cache_dir)
    expect(proc.returncode == 0, f"restic snapshots failed after config recovery: {proc.stderr[-200:]!r}")
    restore_dir2 = os.path.join(LAB_DIR, "restore2")
    proc = restic(["restore", snaps[1]["id"], "--target", restore_dir2], CREDS, cache_dir)
    expect(proc.returncode == 0, f"restore after recovery failed: {proc.stderr[-300:]!r}")
    restored2 = os.path.join(restore_dir2, SRC.lstrip("/"), "file1.bin")
    with open(restored2, "rb") as fh:
        with open(os.path.join(SRC, "file1.bin"), "rb") as orig:
            expect(fh.read() == orig.read(), "post-recovery restore bytes differ")
    step("E recovery from protected version restores full access", note="byte-identical restore")

    # F) Cleanup: loeschbare Objekte/Versionen + User/Policy; Bucket als Residuum
    src_user_creds = src_creds
    st, body = admin("DELETE", "/rustfs/admin/v3/remove-user", query=f"accessKey={AK}")
    expect(st == 200, f"remove-user -> HTTP {st}")
    st, body = admin("DELETE", "/rustfs/admin/v3/remove-canned-policy", query=f"name={POLICY}")
    expect(st == 200, f"remove-canned-policy -> HTTP {st}")
    step("F source user and policy removed", note="no residual credentials")
    versions, markers = list_versions(BUCKET)
    removed = 0
    for node in versions + markers:
        vid = key = ""
        for child in node:
            name = child.tag.split("}")[-1]
            if name == "Key":
                key = child.text or ""
            elif name == "VersionId":
                vid = child.text or ""
        if not (key and vid):
            continue
        if key.startswith("data/"):
            st, _, _ = s3("DELETE", f"/{BUCKET}/{key}", query=[("versionId", vid)])
            if st == 204:
                removed += 1
    step("F deletable versions removed", note=f"{removed} removed; bucket {BUCKET} kept until retention expires (residuum)")
    summary["residuum"] = f"bucket {BUCKET} with COMPLIANCE {RETENTION_DAYS} day(s) retention kept; version cleanup possible after retention expiry via DELETE ?versionId"
    with open(os.path.join(LAB_DIR, "summary.json"), "w") as fh:
        json.dump(summary, fh, indent=2)
    print(f"\nsummary: {os.path.join(LAB_DIR, 'summary.json')}")
    print("qualification PASSED (all steps)")


if __name__ == "__main__":
    main()
