# RustFS-Primärspeicher: S3-Multipart unter Object Lock — Qualifikation

15. November 2026, #35 (AP35). Umgebung: lokale gepinnte RustFS-1.0.5-Instanz (TLS `127.0.0.1:9100`), ausschließlich eigene Test-Buckets `qual-multipart-ap35-*`, nur synthetische Daten. Reproduktionsrezept: [scripts/qual-s3-multipart-lock.py](../../scripts/qual-s3-multipart-lock.py). Kontext: offener Punkt „Multipart mit Object Lock" aus der [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md); Vorläufer: [RustFS-Labornachweis](2026-11-14-rustfs-lab.md). Keine Produktfreigabe; dieses Dokument qualifiziert den Multipart-Teil des Abnahmekriteriums „Multipart und Konkurrenz", den der Object-Lock-Nachweis offen ließ.

## Kontext

Die [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md) belegt die COMPLIANCE-Semantik (Lock nur bei Bucket-Anlage mit Header `x-amz-bucket-object-lock-enabled: true`, DefaultRetention COMPLIANCE 1 Tag, DELETE gesperrter Versionen 403 auch für root), aber nur für direkte PUTs — Multipart war dort ohne Lock belegt. Dieser Lauf führt denselben Multipart-Flow (CreateMultipartUpload, UploadPart ×3 je 5–8 MB, CompleteMultipartUpload, ListMultipartUploads, AbortMultipartUpload) gegen Lock-Buckets aus und prüft, ob die fertige Objektversion die Default-Retention trägt. Getestet mit dem Root-Credential-Paar der Laborinstanz („auch für root" als stärkste Stufe, siehe dortige Einordnung); die Instanz wurde nicht modifiziert oder neu gestartet.

## Ergebnisse

Alle Requests per SigV4 über TLS (Lab-CA); Statuscodes wie beobachtet, Version-IDs/Upload-IDs gekürzt.

| Prüfung | Ergebnis |
| --- | --- |
| **Bucket-Anlage mit Header `x-amz-bucket-object-lock-enabled: true`** | ✓ 200; GET ?versioning → `<Status>Enabled</Status>` (Versionierung implizit durch den Lock-Header); GET ?object-lock → Enabled ohne DefaultRetention |
| **PutObjectLockConfiguration (COMPLIANCE, 1 Tag) auf Lock-Bucket** | ✓ 200; GET ?object-lock → Enabled + COMPLIANCE/1 Tag |
| **PUT Objekt A** (direkter PUT) | ✓ 200 mit neuer Version-ID |
| **CreateMultipartUpload (POST /{bucket}/{key}?uploads)** | ✓ 200, UploadId (124 Zeichen, alnumerisch) |
| **UploadPart ×3 (PUT ?partNumber=N&uploadId=…)** | ✓✓✓ je 200 mit ETag (Phase A je 6 MB; Phase B 5/6/7 MB) |
| **ListMultipartUploads (GET /{bucket}?uploads) vor Complete** | ✓ 200, genau 1 `Upload`-Eintrag (Key + UploadId) |
| **CompleteMultipartUpload (POST ?uploadId=…, XML je Teil-ETag)** | ✓ 200, Ergebnis-ETag `"<md5>-3"` (Multipart-Form); **die Version-ID steht NICHT im Complete-Ergebnis** — Beschaffung über GET ?versions |
| **GET Objekt nach Complete** (beide Buckets) | ✓ 200, Assemblierung **byteweise korrekt** (18 874 368 B = Summe der 3 Teile), ETag endet auf `-3` |
| **GET /{bucket}?versions** | ✓ 200, 2 `Version`-Einträge (Objekt A + Multipart-Objekt), kein Delete-Marker |
| **GET ?retention&versionId (Lock-Bucket ohne DefaultRetention)** | ✓ 200 mit leerem `<Retention></Retention>` — die fertige Multipart-Version trägt keine Retention |
| **GET ?retention&versionId (COMPLIANCE-Bucket)** | ✓ 200; **die fertige Version trägt `<Mode>COMPLIANCE</Mode><RetainUntilDate>2026-11-16T08:10:43.341Z</RetainUntilDate>`** = +24,0 h nach Complete — die Default-Retention gilt auch für Multipart-Ergebnisse |
| **GET ?retention auf direktem PUT** | ✓ COMPLIANCE (Default-Retention gilt gleichermaßen für direkte und multipart-geschriebene Versionen) |
| **DELETE ?versionId auf gesperrter Version** | **403 AccessDenied** — auch für root; GET ?versionId danach → 200, Version unverändert erhalten |
| **DELETE ?versionId mit `x-amz-bypass-governance-retention: true`** | **403** — COMPLIANCE auch bei Multipart-Ergebnissen nicht überwindbar (konsistent mit Object-Lock-Dokument) |
| **DELETE Bucket (COMPLIANCE)** | **409** — der Bucket ist bis zum Retentionsablauf nicht löschbar |
| **AbortMultipartUpload + ListMultipartUploads** | ✓ CreateMultipartUpload + UploadPart 1 → ListMPU: 1 Upload → Abort → 204; ListMPU danach: 0 Uploads; GET auf den abgebrochenen Key → 404 (nichts hinterlassen) |
| **Cleanup (Bucket ohne DefaultRetention)** | ✓ 2 Versionen gelöscht (je 204), DELETE Bucket → 204 |

## Verdict

**Ja — Multipart unter Object Lock funktioniert vollständig und erbt die Lock-Semantik.**

1. **Der komplette Multipart-Flow läuft auf Lock-Buckets:** CreateMultipartUpload, UploadPart (je 5–8 MB), CompleteMultipartUpload, ListMultipartUploads und AbortMultipartUpload verhalten sich wie auf nicht-gesperrten Buckets; die fertige Version ist ein reguläres versioniertes Objekt (Multipart-ETag `-3`, Assemblierung byteweise korrekt, Bytezahlen stimmen exakt).
2. **Die fertige Multipart-Version trägt die Default-Retention:** Auf dem COMPLIANCE-Bucket gilt `COMPLIANCE/1 Tag` ab Complete (RetainUntilDate +24,0 h) — permanente Löschung der Version → 403 auch für root und auch mit Governance-Bypass; der Bucket ist bis zum Retentionsablauf nicht löschbar (409). Damit gilt der Schutzumfang der Object-Lock-Qualifikation unverändert für multipart-geschriebene Backupdaten: vorhandene Versionen sind innerhalb des Retentionsfensters unveränderlich und undeletable.
3. **Adapter-Mapping:** RustFS 1.0.5 liefert die Version-ID nicht im CompleteMultipartUpload-Ergebnis; sie ist über GET ?versions zu beschaffen (der einzige Key-Eintrag der fertigen Version). Das ist für den S3-Backendadapter ein Mapping-Punkt, kein Schutzmangel.
4. **Aborte sind sauber:** AbortMultipartUpload entfernt den Upload vollständig (ListMPU → 0, GET → 404); ein abgebrochener Multipart-Upload hinterlässt keine retentionspflichtigen Reste.

Konsequenz für den Teilplan: der Multipart-Teil des Abnahmekriteriums „Multipart und Konkurrenz" ist unter Object Lock belegt; Append-only am S3-Pfad erstreckt sich damit auch auf Multipart-Schreibpfade.

## Offen

- **Konkurrenz unter Lock:** parallele Multipart-Uploads auf denselben Bucket wurden nicht getestet; der Nebenlauf der [Listenkonsistenz-Qualifikation](2026-11-15-s3-list-consistency-qualification.md) belegt Konkurrenz ohne Lock (restic-Locks). Ein Multipart-Konkurrenzlauf unter COMPLIANCE bleibt ein eigenes Kriterium der Anbindung.
- **restic-Lockdateien unter COMPLIANCE** bleiben der Anbindungspunkt (siehe Object-Lock-Dokument): restic entfernt seine Lock-Objekte nach Backupende; unter COMPLIANCE-DefaultRetention scheitert deren DELETE bis zum Retentionsablauf.
- **Wartungsidentität (IAM):** unverändert offener Punkt des Labornachweises; wer das Root-Credential hält, kann neue Buckets ohne Lock anlegen und Versionen nach Retentionsablauf löschen.
- **Legal Hold:** weiterhin nicht implementiert (500 „method not allowed", Object-Lock-Dokument); COMPLIANCE-Retention bleibt der einzige wirksame Mechanismus.

## Grenzen

Lokales Labor mit synthetischen Daten gegen die lokale gepinnte Instanz; das Latenzprofil eines entfernten S3 (verzögerte Sichtbarkeit von Parts, langsame Assemblierung) ist nicht abgedeckt.

**SigV4-Signatur (Helper-Limitation, nicht Engine-Verhalten):** der geteilte Helper `~/lab/rustfs-lab/sigv4.py` war für diesen Lauf nicht ausreichend — wertlose Subressourcen-Parameter (`uploads`, `versions`, `versioning`, `object-lock`) scheitern in der SigV4-Spec-Form (kanonisch `uploads` ohne `=`) mit 403 SignatureDoesNotMatch; die MinIO-kompatible Form (kanonisch `uploads=`, dieselbe kanonische Query auch in der URL) funktioniert. Das Repro-Script signiert daher selbst (eigene Signaturvariante, inkl. der mitzusignierenden Extra-Header für die Bucket-Anlage) und lässt den geteilten Helper unmodifiziert. Für einparametrige Queries ohne Sonderzeichen (z. B. `list-type=2&prefix=…`) bleibt der Helper verwendbar (Gegenprobe → 200).

**Laborreste:** der COMPLIANCE-Bucket `qual-multipart-ap35-b-20261115-081012` (erster Script-Lauf) und `qual-multipart-ap35-b-20261115-081042` (finaler Lauf) verbleiben bewusst bis zum jeweiligen Retentionsablauf (2026-11-16T08:10:12.787Z bzw. 2026-11-16T08:10:43.341Z) und sind danach löschbar — gleiche Präzedenz wie `qual-object-lock-6655ec35` aus dem Object-Lock-Dokument. Alle übrigen eigenen Buckets/Versionen wurden entfernt; keine Berührung von `src1`, `src2`. Credentials ausschließlich aus der 0600-Env-Datei, keine Secrets in diesem Dokument oder den Lab-Artefakten.
