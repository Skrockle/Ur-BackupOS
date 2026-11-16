# RustFS-Primärspeicher: Object-Lock- und Versionierungsqualifikation

15. November 2026, #35 (AP04/AP14). Umgebung: VM „ur-backupos-dev“ (RustFS 1.0.5), SSH-Tunnel 127.0.0.1:19110, ausschließlich eigene Test-Buckets `qual-object-lock-*`, nur synthetische Daten. Referenzen: [Entscheidungsvorlage](../architecture/2026-11-14-rustfs-primary-storage.md) und der [Labornachweis vom 14.11.](2026-11-14-rustfs-lab.md). Keine Produktfreigabe; dieses Dokument qualifiziert den offenen Punkt „Schreiben über vorhandene Backupobjekte“ (Kandidaten Object-Lock/Versioning) aus dem Abschnitt „Offen“ des Labornachweises.

## Kontext

Der Labornachweis vom 14.11. belegt die serverseitige Löschablehnung über Bucket-Policy-Deny (DELETE → 403 AccessDenied, auch für root); ein PutObject-Verbot vorhandener Backupobjekte ist über S3-Policies nicht direkt ausdrückbar. Getestet wurde hier ausschließlich mit dem Root-Credential-Paar der Laborinstanz — RustFS 1.0.5 hat keine weitere Identität (Admin-User-Verwaltung → 501, siehe Labornachweis 14.11.), „auch für root“ ist damit die stärkste auf 1.0.5 prüfbare Stufe. Die VM-RustFS-Instanz wurde nicht modifiziert oder neu gestartet.

## Ergebnisse

Alle Requests per SigV4 über TLS (Lab-CA); Statuscodes und Bodies wie beobachtet, Version-IDs gekürzt.

| Prüfung | Ergebnis |
| --- | --- |
| **Gegenprobe ohne Versioning** (eigener Bucket, bereinigt) | |
| PUT Objekt (A); PUT dasselbe Objekt (B) | ✓✓ je 200 — stiller In-place-Überschrieb; GET → Inhalt B, Daten A weg |
| DELETE → GET | ✓ 204 (kein Delete-Marker); GET → 404 NoSuchKey |
| GET /{bucket}?versions | ✓ 200, leeres ListVersionsResult (keine History) |
| **Versioning** (eigener Bucket, bereinigt) | |
| PUT ?versioning (Status Enabled) → GET ?versioning | ✓ 200; ✓ `<Status>Enabled</Status>` |
| PUT Objekt (A); PUT dasselbe Objekt (B) | ✓✓ je 200 mit NEUER Version-Id je PUT (`009ea614-…`, `def845c9-…`) — keine Überschreibung, neue Version |
| GET ?versions | ✓ 200, zwei `Version`-Einträge |
| GET ?versionId= (alte Version) | ✓ 200, Inhalt A — alte Version lesbar/wiederherstellbar |
| DELETE (latest) | ✓ 204, `x-amz-delete-marker: true` + Delete-Marker-Version-Id; GET → 404 NoSuchKey |
| DELETE ?versionId= (permanente Löschung) | ✓ 204 — **erlaubt**; GET ?versionId → 404 NoSuchVersion (Daten endgültig weg) |
| **Object Lock, COMPLIANCE** (eigener Bucket) | |
| Bucket-Anlage mit Header `x-amz-bucket-object-lock-enabled: true` | ✓ 200 |
| PUT ?object-lock (DefaultRetention COMPLIANCE, 1 Tag) → GET ?object-lock | ✓ 200; ✓ Enabled + COMPLIANCE/1 Tag |
| PUT ?object-lock auf existierendem Bucket (ohne Header angelegt) | **409 InvalidBucketState** „Object Lock configuration cannot be enabled on existing buckets“; GET ?object-lock → 404 ObjectLockConfigurationNotFoundError |
| PUT Objekt (A) → GET ?retention | ✓ 200 + Version-Id; ✓ `<Mode>COMPLIANCE</Mode><RetainUntilDate>2026-11-16T00:21:59Z</RetainUntilDate>` |
| PUT dasselbe Objekt (B, Überschreiben) | ✓ 200 mit NEUER Version-Id — alter Stand bleibt als gesperrte Version erhalten |
| DELETE (latest) | ✓ 204, `x-amz-delete-marker: true` — Delete-Marker ist erlaubt |
| DELETE ?versionId= auf gesperrter Version | **403 AccessDenied** „Object is under COMPLIANCE retention and cannot be deleted until 2026-11-16 0:21:59 …“ — auch für root; GET ?versionId danach → 200, Inhalt unverändert |
| PUT ?legal-hold (Status ON) → GET ?legal-hold | **500 InternalError** „method not allowed“; GET → 200, Status OFF |
| PUT ?retention (RetainUntilDate verkürzt) | **405 MethodNotAllowed** („The specified method is not allowed against this resource.“) |
| PUT ?retention (leeres XML) | **400 MalformedXML** — Retention ist nicht leerbar |
| DELETE ?versionId= mit `x-amz-bypass-governance-retention: true` | **403 AccessDenied** — COMPLIANCE ist nicht überwindbar |
| DELETE ?object-lock (Lock-Config entfernen) | **409 BucketNotEmpty** (als Bucket-Löschung interpretiert); GET ?object-lock danach → weiterhin Enabled + COMPLIANCE |
| PUT ?versioning (Suspended) auf Lock-Bucket | **409 InvalidBucketState** „An Object Lock configuration is present on this bucket, versioning cannot be suspended.“; GET ?versioning → weiterhin Enabled |
| **Gegenprobe GOVERNANCE** (eigener Bucket, bereinigt) | |
| PUT ?object-lock (GOVERNANCE, 1 Tag); DELETE ?versionId ohne Bypass | ✓ 200; **403 AccessDenied** (GOVERNANCE-Retention) |
| DELETE ?versionId mit `x-amz-bypass-governance-retention: true` | ✓ 204 — **erlaubt** (Standard-Semantik: GOVERNANCE ist überwindbar) |

## Verdict

**Präzisierung vom 16. November:** Die nachfolgende positive Aussage betrifft die Unveränderlichkeit einzelner Versionen. Der [ergänzende per-Source-/restic-Nachweis](2026-11-16-rustfs-multipart-object-lock.md) zeigt, dass die Backupidentität einen bestehenden Key durch eine neue aktuelle Version ersetzen und dadurch das Repository unbenutzbar machen kann. Das ausdrückliche #35-Kriterium, solche Schreibvorgänge abzuweisen, bleibt unerfüllt; keine Beta-Freigabe daraus ableiten.

**Ja für den befristeten Erhalt vorhandener Versionen, nicht für die vollständige Append-only-Anforderung.** RustFS 1.0.5 schützt mit **Object Lock (COMPLIANCE) und Versionierung** einzelne Versionen; es weist den überschreibenden PUT nicht ab:

1. **Object Lock ist unterstützt, aber nur bei Bucket-Anlage.** PutObjectLockConfiguration → 200, wenn der Bucket mit `x-amz-bucket-object-lock-enabled: true` angelegt wurde; auf existierenden Buckets → 409 InvalidBucketState. Backup-Buckets müssen deshalb von der Anlage an Lock-Buckets sein — die Bucket-Anlage gehört in die (künftig getrennte) Wartungsidentität bzw. in den Adapter, nicht in nachträgliche Handarbeit.
2. **COMPLIANCE-Retention schützt Versionen auch gegen root.** Permanente Löschung → 403 AccessDenied; Retentionsverkürzung → 405; Governance-Bypass-Header → 403; Versioning-Suspend → 409 InvalidBucketState; Entfernen der Lock-Konfiguration ist nicht möglich. Innerhalb des Retentionsfensters sind vorhandene Versionen unveränderlich und undeletable — die Garantie ist zeitlich an das Retentionsfenster gebunden.
3. **Ein PutObject-Verbot auf vorhandene Objekte bleibt unausdrückbar.** PUT auf vorhandenen Key wird nicht abgewiesen — es entsteht eine neue Version; die alte bleibt während der Retention geschützt. Das erhält die alte Version, schützt aber nicht die aktuelle Ansicht: Wie der Folgetest zeigt, kann die Quellidentität so die restic-Konfiguration beschädigen. Ein eigenständiger Nachweis des Schutzes und der Wiederherstellbarkeit des vollständigen Backuppfads bleibt offen.
4. **Versioning allein genügt nicht.** Ohne Lock ist die permanente Löschung einzelner Versionen erlaubt (DELETE ?versionId → 204); ohne Versioning ist PUT ein stiller In-place-Überschrieb und DELETE unwiederbringlich. Erst die Kombination Lock-Bucket + Versioning + COMPLIANCE-DefaultRetention trägt die Garantie.

Konsequenz für den Teilplan: Lock-Buckets (COMPLIANCE) schützen den alten Versionsstand gegen permanenten Versionsdelete. Sie belegen nicht den geforderten Negativfall „Überschreiben vorhandener Backupobjekte wird abgewiesen“; hierfür ist ein weiterer qualifizierter Mechanismus erforderlich.

## Offene Punkte und Restrisiken

- **Legal Hold ist nicht implementiert:** PUT ?legal-hold → 500 InternalError „method not allowed“. COMPLIANCE-Retention ist der einzige wirksame Mechanismus; ein objektbezogener Halter ohne Frist existiert nicht.
- **Retention ist weder verkürzbar noch verlängerbar** (PUT ?retention → 405/400). Das Retentionsfenster wird allein durch die DefaultRetention bei Bucket-Anlage festgelegt und muss die Schutzfristen (SEC-013) abdecken; welches Fenster für Backupdaten und restic-Lockobjekte gilt, entscheidet die Anbindung — dieser Lauf legte es nicht fest.
- **restic-Lockdateien unter COMPLIANCE (ungeprüft):** restic entfernt seine Lock-Objekte nach Backupende (Labornachweis 14.11.: „danach entfernt“). Unter COMPLIANCE-DefaultRetention scheitert deren DELETE bis zum Retentionsablauf; ob ein kürzeres Fenster, S3-Lifecycle-Regeln je Prefix oder ein anderes Muster nötig ist, ist ein Anbindungskriterium und hier nicht getestet. **Korrektur (15.11., [Lock-Retention-Qualifikation](2026-11-15-s3-lockretention-qualification.md)):** qualifiziert gegen die lokale gepinnte 1.0.5-Instanz — restic 0.19.1 entfernt Objekte als plain DELETE ohne `versionId`, RustFS antwortet unter Versionierung mit Delete-Marker (204), nicht mit 403: der Current-View bleibt sauber, die Version bleibt als verdeckter Rest in `?versions` stehen. Die oben angenommene Sperre trifft die restic-Entfernung damit nicht: der restic-Fluss (init/Backup/snapshots/exklusiver Check) läuft unter COMPLIANCE-DefaultRetention exit 0 ohne Warnungen; die verdeckten Reste wachsen je Entfernung (Version + Marker), sind bis zum Retentionsablauf undeletable (403) und werden über eine Lifecycle-Regel je Prefix `locks/` (Days=1) nach dem Retentionsablauf selbstgereinigt (Lifecycle umgeht COMPLIANCE nicht). Welches Retentionsfenster für restic-Lockobjekte gilt, bleibt das Anbindungskriterium.
- **Multipart mit Object Lock:** Der [isolierte Nachweis vom 16. November](2026-11-16-rustfs-multipart-object-lock.md) prüft privilegierte konkurrierende und quellgebundene Uploads, Abbruch, Retention und kontrollierten Neustart. Die Quellidentität kann vorhandene Datenkeys per Multipart und den `config`-Key per PUT durch neue aktuelle Versionen ersetzen; letzteres machte ein echtes restic-Repository unbenutzbar, bis die privilegierte Identität den früheren Inhalt zurückspielte. Ein Daten-Abort wird ihr nach der getesteten Policy verweigert. Ein Delete-Marker kann die aktuelle Ansicht ebenfalls verbergen, obwohl die geschützte Version gezielt lesbar bleibt. Ein restic-Multipart-Upload wurde nicht beobachtet; tatsächlicher Adapter-/Commitpfad und Ausfallmatrix bleiben offen. Das #35-Kriterium zur Ablehnung des Überschreibens ist nicht erfüllt.
- **Wartungsidentität:** Wer die Admin-API/das Root-Credential hält, kann weiterhin neue Buckets ohne Lock anlegen und Versionen nach Retentionsablauf löschen. Die getrennte Wartungsidentität bleibt der offene IAM-Punkt (501) des Labornachweises 14.11. **Korrektur (15.11., [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md)):** der 501-Befund ist für den dokumentierten Admin-Pfad `/rustfs/admin/v3` widerlegt — User-Verwaltung und Policy-Bindung sind implementiert; die getrennte Wartungsidentität ist auf der lokalen gepinnten Instanz (dieselbe 1.0.5-ZIP) ausdrückbar, und der restic-Betriebsfluss mit per-Source-User ist durch die [per-Source-IAM-Qualifikation](2026-11-15-s3-persource-iam-qualification.md) belegt. Das Restrisiko oben bleibt unverändert.
- **Laborreste:** Alle eigenen Test-Buckets wurden entfernt (DELETE → 204); der COMPLIANCE-Bucket `qual-object-lock-6655ec35` verbleibt bewusst bis zum Retentionsablauf (2026-11-16T00:21:59Z) und ist danach löschbar. Keine Berührung von `adapter-s3-backups`, `src1`, `src2`, `ubos-lab-*`; keine Secrets in diesem Dokument.
