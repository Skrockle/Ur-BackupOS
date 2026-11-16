#!/usr/bin/env python3
"""Qualifikation: S3-Multipart unter Object Lock (RustFS 1.0.5).

Reproduktionsrezept fuer docs/development/2026-11-15-s3-multipart-lock-qualification.md
(Issue #35); schliesst den offenen Punkt "Multipart mit Object Lock" aus
docs/development/2026-11-15-s3-object-lock-qualification.md. Fuehrt gegen die
lokale gepinnte Instanz RustFS 1.0.5 (TLS 127.0.0.1:9100):

  A) Lock-Bucket MIT Versionierung OHNE DefaultRetention (Bucket-Anlage mit
     Header x-amz-bucket-object-lock-enabled:true): PUT Objekt A;
     CreateMultipartUpload (POST ?uploads); UploadPart x3 (je 6 MB);
     CompleteMultipartUpload (POST ?uploadId); GET Objekt (Assemblierung
     byteweise, Bytelaenge, Multipart-ETag "-3"); GET ?versions;
     GET ?retention auf der fertigen Version.
  B) COMPLIANCE-Lock-Bucket (DefaultRetention 1 Tag): derselbe Flow; GET
     ?retention&versionId auf der fertigen Version (traegt sie die
     Default-Retention?); DELETE ?versionId auf der gesperrten Version mit und
     ohne Governance-Bypass (Erwartung 403 auch fuer root); DELETE Bucket
     (Erwartung 409).
  C) ListMultipartUploads (GET ?uploads) vor/nach AbortMultipartUpload
     (DELETE ?uploadId); GET auf den abgebrochenen Key (Erwartung 404).
  D) Cleanup: alle loeschbaren Objektversionen und der Bucket A werden
     entfernt; der COMPLIANCE-Bucket B bleibt bis zum Retentionsablauf
     bewusst bestehen (Residuum, im summary.json vermerkt).

Credentials werden ausschliesslich aus der 0600-Lab-Env-Datei gelesen und
niemals ausgegeben. Lab-Artefakte liegen unter ~/lab/qual-s3-multipart-lock/.
Synthetische Daten; keine Produktfreigabe.

Signatur: eigene Signaturvariante im Script. Der geteilte Helper
~/lab/rustfs-lab/sigv4.py war fuer Multipart-Subressourcen nicht ausreichend:
wertlose Parameter wie 'uploads' scheitern in der SigV4-Spec-Form (kanonisch
'uploads' ohne '=') mit 403 SignatureDoesNotMatch; die MinIO-kompatible Form
(kanonisch 'uploads=', dieselbe kanonische Query auch in der URL) funktioniert.
Das Script signiert daher selbst und laesst den geteilten Helper unmodifiziert
(Limitation im Qualifikationsdokument erfasst).
"""

import hashlib
import hmac
import json
import os
import ssl
import sys
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from datetime import datetime, timezone

sys.path.insert(0, os.path.expanduser("~/lab/rustfs-lab"))
import sigv4  # noqa: E402  (nur load_creds; Requests signiert das Script selbst)

HOST = "127.0.0.1:9100"
CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
ENV_FILE = os.path.expanduser("~/lab/rustfs-lab/rustfs.env")
LAB_DIR = os.path.expanduser("~/lab/qual-s3-multipart-lock")
MB = 1024 * 1024

CREDS = sigv4.load_creds(ENV_FILE)
CTX = ssl.create_default_context(cafile=CA)
TS = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
BUCKET_A = f"qual-multipart-ap35-a-{TS}"
BUCKET_B = f"qual-multipart-ap35-b-{TS}"


def expect(cond, msg):
    """Unerwartetes Ergebnis bricht den Lauf ab (kein stiller Abschluss)."""
    if not cond:
        raise RuntimeError(msg)


def _uri_encode(value):
    return urllib.parse.quote(value, safe="")


def sign_request(method, path, query, payload, extra=None):
    """MinIO-kompatible SigV4: JEDES Paar als k=v (auch leerer Wert -> 'k='),
    nach Keys sortiert, Wert URI-encoded; die kanonische Query steht auch in
    der URL. Extra x-amz-* Header (Bucket-Anlage mit Lock-Header) werden
    mit signiert und gesendet."""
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
    key = h(h(h(h(("AWS4" + CREDS["RUSTFS_SECRET_KEY"]).encode(), datestamp), "us-east-1"), "s3"), "aws4_request")
    sig = hmac.new(key, string_to_sign.encode(), hashlib.sha256).hexdigest()
    out = {
        "Authorization": f"AWS4-HMAC-SHA256 Credential={CREDS['RUSTFS_ACCESS_KEY']}/{scope}, "
                         f"SignedHeaders={signed_headers}, Signature={sig}",
        "x-amz-date": amzdate,
        "x-amz-content-sha256": phash,
    }
    out.update(extra or {})
    url = f"https://{HOST}{path}" + (("?" + canonical_query) if canonical_query else "")
    return out, url


def s3(method, path, query=(), payload=b"", extra=None):
    """Ein SigV4-Request ueber TLS; liefert (status, body, headers-lowercase)."""
    headers, url = sign_request(method, path, list(query), payload, extra)
    data = payload if (payload or method in ("POST", "PUT")) else None
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=60, context=CTX) as r:
            return r.status, r.read(), {k.lower(): v for k, v in r.headers.items()}
    except urllib.error.HTTPError as e:
        return e.code, e.read(), {k.lower(): v for k, v in e.headers.items()}


def xml_root(body):
    return ET.fromstring(body)


def first_text(body, tag):
    """Erster Textinhalt von <tag> (Namespace-unabhaengig) oder None."""
    el = xml_root(body).find(f".//{{*}}{tag}")
    return el.text if el is not None and el.text else None


def has_element(body, tag):
    return xml_root(body).find(f".//{{*}}{tag}") is not None


def list_versions(bucket):
    """GET ?versions; liefert [{key, version_id, is_latest}] und DeleteMarker-Zahl."""
    st, body, _ = s3("GET", f"/{bucket}", query=[("versions", "")])
    expect(st == 200, f"GET ?versions {bucket} -> HTTP {st}: {body[:200]!r}")
    root = xml_root(body)
    versions = [
        {
            "key": v.findtext("{*}Key") or "",
            "version_id": v.findtext("{*}VersionId") or "",
            "is_latest": v.findtext("{*}IsLatest") or "",
        }
        for v in root.findall(".//{*}Version")
    ]
    return versions, len(root.findall(".//{*}DeleteMarker"))


def version_id_of(bucket, key):
    """Version-Id des (einzigen) Version-Eintrags eines Keys; RustFS 1.0.5
    liefert die Version-Id NICHT im CompleteMultipartUpload-Ergebnis."""
    versions, _ = list_versions(bucket)
    matches = [v["version_id"] for v in versions if v["key"] == key]
    expect(len(matches) == 1, f"GET ?versions: {len(matches)} Eintraege fuer {key}, erwartet 1")
    return matches[0]


def multipart_flow(bucket, key, parts, label):
    """CreateMultipartUpload -> UploadPart je Teil -> ListMultipartUploads-
    Zwischenstand -> CompleteMultipartUpload. Liefert Beobachtungen."""
    st, body, _ = s3("POST", f"/{bucket}/{key}", query=[("uploads", "")])
    expect(st == 200, f"CreateMultipartUpload ({label}) -> HTTP {st}: {body[:200]!r}")
    upload_id = first_text(body, "UploadId")
    expect(bool(upload_id), f"CreateMultipartUpload ({label}) ohne UploadId: {body[:200]!r}")
    etags = []
    for i, part in enumerate(parts, 1):
        st, body, hd = s3("PUT", f"/{bucket}/{key}",
                          query=[("partNumber", str(i)), ("uploadId", upload_id)], payload=part)
        expect(st == 200, f"UploadPart {i} ({label}) -> HTTP {st}: {body[:200]!r}")
        etag = hd.get("etag")
        expect(bool(etag), f"UploadPart {i} ({label}): kein ETag in der Antwort")
        etags.append(etag)
    st, body, _ = s3("GET", f"/{bucket}", query=[("uploads", "")])
    expect(st == 200, f"ListMultipartUploads ({label}) -> HTTP {st}: {body[:200]!r}")
    open_uploads = len(xml_root(body).findall(".//{*}Upload"))
    expect(open_uploads == 1, f"ListMultipartUploads ({label}): {open_uploads} offene Uploads, erwartet 1")
    complete_xml = "<CompleteMultipartUpload>" + "".join(
        f"<Part><PartNumber>{i}</PartNumber><ETag>{e}</ETag></Part>"
        for i, e in enumerate(etags, 1)) + "</CompleteMultipartUpload>"
    t_complete = datetime.now(timezone.utc)
    st, body, _ = s3("POST", f"/{bucket}/{key}", query=[("uploadId", upload_id)], payload=complete_xml.encode())
    expect(st == 200, f"CompleteMultipartUpload ({label}) -> HTTP {st}: {body[:250]!r}")
    return {
        "upload_id_laenge": len(upload_id),
        "teile": len(parts),
        "teil_groessen_mb": [round(len(p) / MB, 1) for p in parts],
        "open_uploads_vor_complete": open_uploads,
        "complete_etag": first_text(body, "ETag") or "",
        "version_id_im_complete_ergebnis": first_text(body, "VersionId"),
        "t_complete": t_complete.isoformat(),
    }


def main():
    os.makedirs(LAB_DIR, exist_ok=True)
    mode = os.stat(ENV_FILE).st_mode & 0o777
    expect(mode == 0o600, f"Env-Datei nicht 0600: {oct(mode)} - Credentials nur aus der 0600-Env-Datei")
    results = {
        "umgebung": {"host": HOST, "engine": "RustFS 1.0.5", "tls": True},
        "buckets": {"a_ohne_default_retention": BUCKET_A, "b_compliance": BUCKET_B},
    }

    # --- Phase A: Lock-Bucket MIT Versionierung OHNE DefaultRetention ---
    st, body, _ = s3("PUT", f"/{BUCKET_A}", extra={"x-amz-bucket-object-lock-enabled": "true"})
    expect(st == 200, f"CreateBucket A (Lock-Header) -> HTTP {st}: {body[:200]!r}")
    st, body, _ = s3("GET", f"/{BUCKET_A}", query=[("versioning", "")])
    expect(st == 200, f"GET ?versioning A -> HTTP {st}: {body[:200]!r}")
    expect(first_text(body, "Status") == "Enabled",
           f"Bucket A nicht versioniert (Lock-Header): {body[:200]!r}")
    st, body, _ = s3("GET", f"/{BUCKET_A}", query=[("object-lock", "")])
    expect(st == 200, f"GET ?object-lock A -> HTTP {st}: {body[:200]!r}")
    expect(first_text(body, "ObjectLockEnabled") == "Enabled", f"Bucket A Lock nicht Enabled: {body[:200]!r}")
    expect(not has_element(body, "DefaultRetention"), "Bucket A traegt unerwartet eine DefaultRetention")
    results["phase_a_anlage"] = {"create": 200, "versioning": "Enabled (implizit durch Lock-Header)",
                                 "object_lock": "Enabled ohne DefaultRetention"}

    objekt_a = os.urandom(64 * 1024)
    st, body, _ = s3("PUT", f"/{BUCKET_A}/objekt-a", payload=objekt_a)
    expect(st == 200, f"PUT objekt-a -> HTTP {st}: {body[:200]!r}")

    parts_a = [os.urandom(6 * MB) for _ in range(3)]
    flow_a = multipart_flow(BUCKET_A, "multipart-ziel", parts_a, "A")
    results["phase_a_multipart_flow"] = flow_a

    vid_a = version_id_of(BUCKET_A, "multipart-ziel")
    st, body, hd = s3("GET", f"/{BUCKET_A}/multipart-ziel")
    expect(st == 200, f"GET multipart-ziel -> HTTP {st}: {body[:200]!r}")
    assembliert = body == b"".join(parts_a)
    expect(assembliert, "GET multipart-ziel: Inhalt nicht die Assemblierung der 3 Teile")
    expect(len(body) == 3 * 6 * MB, f"GET multipart-ziel: {len(body)} B, erwartet {3 * 6 * MB}")
    objekt_laenge_a = len(body)  # sichern, bevor body vom Retention-GET ueberschrieben wird
    etag = hd.get("etag", "")
    expect(etag.endswith('-3"'), f"ETag kein Multipart-ETag '-3': {etag[:30]!r}")
    st, body, _ = s3("GET", f"/{BUCKET_A}/multipart-ziel", query=[("retention", ""), ("versionId", vid_a)])
    expect(st == 200, f"GET ?retention A -> HTTP {st}: {body[:200]!r}")
    expect(not has_element(body, "Mode"), f"Bucket A: fertige Version traegt unerwartet Retention: {body[:200]!r}")
    versions_a, markers_a = list_versions(BUCKET_A)
    expect(len(versions_a) == 2, f"GET ?versions A: {len(versions_a)} Version-Eintraege, erwartet 2")
    expect(markers_a == 0, f"GET ?versions A: {markers_a} DeleteMarker, erwartet 0")
    results["phase_a_ergebnis"] = {
        "assemblierung_byteweise": True,
        "bytelange": objekt_laenge_a,
        "multipart_etag": etag,
        "retention_auf_fertiger_version": "200, leeres Retention-Element (keine DefaultRetention)",
        "version_eintraege": [v["key"] for v in versions_a],
        "delete_marker": markers_a,
    }
    print(f"[A] {BUCKET_A}: Complete ok, GET byteweise korrekt ({objekt_laenge_a} B, ETag '-3'), "
          f"2 Version-Eintraege, keine Retention auf der fertigen Version")

    # --- Phase B: COMPLIANCE-Lock-Bucket (DefaultRetention 1 Tag) ---
    st, body, _ = s3("PUT", f"/{BUCKET_B}", extra={"x-amz-bucket-object-lock-enabled": "true"})
    expect(st == 200, f"CreateBucket B (Lock-Header) -> HTTP {st}: {body[:200]!r}")
    lock_xml = (b"<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled>"
                b"<Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>1</Days></DefaultRetention>"
                b"</Rule></ObjectLockConfiguration>")
    st, body, _ = s3("PUT", f"/{BUCKET_B}", query=[("object-lock", "")], payload=lock_xml)
    expect(st == 200, f"PUT ?object-lock B -> HTTP {st}: {body[:200]!r}")
    st, body, _ = s3("GET", f"/{BUCKET_B}", query=[("object-lock", "")])
    expect(st == 200, f"GET ?object-lock B -> HTTP {st}: {body[:200]!r}")
    expect(first_text(body, "Mode") == "COMPLIANCE" and first_text(body, "Days") == "1",
           f"Lock-Konfiguration B nicht COMPLIANCE/1 Tag: {body[:250]!r}")
    results["phase_b_anlage"] = {"create": 200, "object_lock": "COMPLIANCE, DefaultRetention 1 Tag"}

    objekt_b = os.urandom(64 * 1024)
    st, body, _ = s3("PUT", f"/{BUCKET_B}/objekt-a", payload=objekt_b)
    expect(st == 200, f"PUT objekt-a (B) -> HTTP {st}: {body[:200]!r}")

    parts_b = [os.urandom(5 * MB), os.urandom(6 * MB), os.urandom(7 * MB)]
    flow_b = multipart_flow(BUCKET_B, "multipart-ziel", parts_b, "B")
    results["phase_b_multipart_flow"] = flow_b

    vid_b = version_id_of(BUCKET_B, "multipart-ziel")
    st, body, hd = s3("GET", f"/{BUCKET_B}/multipart-ziel")
    expect(st == 200, f"GET multipart-ziel (B) -> HTTP {st}: {body[:200]!r}")
    expect(body == b"".join(parts_b), "GET multipart-ziel (B): Inhalt nicht die Assemblierung der 3 Teile")
    expect(len(body) == 18 * MB, f"GET multipart-ziel (B): {len(body)} B, erwartet {18 * MB}")
    objekt_laenge_b = len(body)  # sichern, bevor body von spaeteren GETs ueberschrieben wird
    st, body, _ = s3("GET", f"/{BUCKET_B}/multipart-ziel", query=[("retention", ""), ("versionId", vid_b)])
    expect(st == 200, f"GET ?retention B -> HTTP {st}: {body[:200]!r}")
    retain_mode = first_text(body, "Mode")
    retain_until = first_text(body, "RetainUntilDate")
    expect(retain_mode == "COMPLIANCE", f"Bucket B: fertige Version ohne COMPLIANCE-Retention: {body[:250]!r}")
    expect(bool(retain_until), "Bucket B: RetainUntilDate fehlt")
    retain_dt = datetime.fromisoformat(retain_until.replace("Z", "+00:00"))
    delta_h = (retain_dt - datetime.fromisoformat(flow_b["t_complete"])).total_seconds() / 3600
    expect(20 <= delta_h <= 36, f"RetainUntilDate nicht ~1 Tag nach Complete: {delta_h:.1f} h")
    st, body, _ = s3("GET", f"/{BUCKET_B}/objekt-a", query=[("retention", "")])
    plain_retention = first_text(body, "Mode") if st == 200 else f"HTTP {st}"
    st, body, _ = s3("DELETE", f"/{BUCKET_B}/multipart-ziel", query=[("versionId", vid_b)])
    expect(st == 403, f"DELETE ?versionId auf gesperrter Version -> HTTP {st}, erwartet 403")
    st, body, _ = s3("DELETE", f"/{BUCKET_B}/multipart-ziel", query=[("versionId", vid_b)],
                     extra={"x-amz-bypass-governance-retention": "true"})
    bypass_status = st
    expect(st == 403, f"DELETE ?versionId mit Governance-Bypass -> HTTP {st}, erwartet 403")
    st, body, _ = s3("GET", f"/{BUCKET_B}/multipart-ziel", query=[("versionId", vid_b)])
    expect(st == 200, f"GET ?versionId nach 403 -> HTTP {st}, Version muss erhalten bleiben")
    st, body, _ = s3("DELETE", f"/{BUCKET_B}")
    expect(st == 409, f"DELETE Bucket B -> HTTP {st}, erwartet 409 (BucketNotEmpty)")
    results["phase_b_ergebnis"] = {
        "assemblierung_byteweise": True,
        "bytelange": objekt_laenge_b,
        "retention_auf_fertiger_version": {"mode": retain_mode, "retain_until": retain_until,
                                           "delta_h": round(delta_h, 2)},
        "retention_auf_plain_put": plain_retention,
        "delete_gesperrte_version": 403,
        "delete_gesperrte_version_mit_bypass": bypass_status,
        "version_erhalten_nach_403": True,
        "delete_bucket": 409,
    }
    print(f"[B] {BUCKET_B}: fertige Version traegt COMPLIANCE-Retention bis {retain_until} "
          f"(+{delta_h:.1f} h); DELETE ?versionId -> 403 (auch mit Bypass), DELETE Bucket -> 409")

    # --- Phase C: ListMultipartUploads + AbortMultipartUpload ---
    st, body, _ = s3("POST", f"/{BUCKET_A}/abort-ziel", query=[("uploads", "")])
    expect(st == 200, f"CreateMultipartUpload (abort-ziel) -> HTTP {st}: {body[:200]!r}")
    uid_abort = first_text(body, "UploadId")
    st, body, hd = s3("PUT", f"/{BUCKET_A}/abort-ziel",
                      query=[("partNumber", "1"), ("uploadId", uid_abort)], payload=os.urandom(6 * MB))
    expect(st == 200, f"UploadPart (abort-ziel) -> HTTP {st}: {body[:200]!r}")
    st, body, _ = s3("GET", f"/{BUCKET_A}", query=[("uploads", "")])
    expect(st == 200, f"ListMultipartUploads vor Abort -> HTTP {st}: {body[:200]!r}")
    uploads_vor = xml_root(body).findall(".//{*}Upload")
    expect(len(uploads_vor) == 1, f"ListMultipartUploads vor Abort: {len(uploads_vor)} Uploads, erwartet 1")
    expect((uploads_vor[0].findtext("{*}Key") or "") == "abort-ziel",
           f"ListMultipartUploads: falscher Key: {body[:200]!r}")
    st, body, _ = s3("DELETE", f"/{BUCKET_A}/abort-ziel", query=[("uploadId", uid_abort)])
    expect(st == 204, f"AbortMultipartUpload -> HTTP {st}, erwartet 204")
    st, body, _ = s3("GET", f"/{BUCKET_A}", query=[("uploads", "")])
    expect(st == 200, f"ListMultipartUploads nach Abort -> HTTP {st}: {body[:200]!r}")
    uploads_nach = len(xml_root(body).findall(".//{*}Upload"))
    expect(uploads_nach == 0, f"ListMultipartUploads nach Abort: {uploads_nach} Uploads, erwartet 0")
    st, body, _ = s3("GET", f"/{BUCKET_A}/abort-ziel")
    expect(st == 404, f"GET abort-ziel nach Abort -> HTTP {st}, erwartet 404")
    results["phase_c_abort"] = {
        "list_vor_abort": 1, "abort": 204, "list_nach_abort": 0, "get_nach_abort": 404,
    }
    print(f"[C] AbortMultipartUpload: 1 offener Upload gelistet, Abort 204, danach 0 offen, GET -> 404")

    # --- Phase D: Cleanup - alle loeschbaren Objektversionen und Bucket A ---
    st, body, _ = s3("GET", f"/{BUCKET_A}", query=[("uploads", "")])
    offen = xml_root(body).findall(".//{*}Upload")
    expect(len(offen) == 0, f"Bucket A: {len(offen)} offene Uploads vor Cleanup")
    versions_a, _ = list_versions(BUCKET_A)
    geloescht = []
    for v in versions_a:
        st, body, _ = s3("DELETE", f"/{BUCKET_A}/{v['key']}", query=[("versionId", v["version_id"])])
        expect(st == 204, f"DELETE ?versionId {v['key']} -> HTTP {st}, erwartet 204")
        geloescht.append(v["key"])
    versions_rest, _ = list_versions(BUCKET_A)
    expect(len(versions_rest) == 0, f"Bucket A: {len(versions_rest)} Versionen nach Cleanup")
    st, body, _ = s3("DELETE", f"/{BUCKET_A}")
    expect(st == 204, f"DELETE Bucket A -> HTTP {st}, erwartet 204")
    results["cleanup"] = {
        "bucket_a": {"geloeschte_versionen": sorted(geloescht), "delete_bucket": 204},
        "bucket_b_residuum": {
            "bucket": BUCKET_B,
            "grund": "COMPLIANCE-Retention bis zum Retentionsablauf nicht loeschbar (bewusst belassen)",
            "versionen": ["objekt-a", "multipart-ziel"],
            "loeschbar_ab": retain_until,
        },
    }
    with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
        json.dump(results, f, indent=2)
    print(f"[D] Cleanup: Bucket A vollstaendig entfernt (2 Versionen geloescht, Bucket 204); "
          f"COMPLIANCE-Bucket {BUCKET_B} verbleibt bis {retain_until} (dokumentiert)")
    print("[done] summary.json geschrieben nach", LAB_DIR)


if __name__ == "__main__":
    main()
