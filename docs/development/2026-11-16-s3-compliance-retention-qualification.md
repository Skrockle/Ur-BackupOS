# COMPLIANCE Object Lock mit Default Retention und locks/-Lifecycle (RustFS 1.0.5, echte Instanz)

16. November 2026, #35 (Beta-Schutzstufe). Umgebung: VM ur-backupos-dev, gepinnte RustFS-1.0.5-Instanz (8er-EC:2-Set) hinter SSH-Tunnel `127.0.0.1:19110 → VM:9110` (TLS, Lab-CA), Admin-Identität = Adapter-Credentials aus der 0600-Env-Datei des Labs, ausschließlich eigene Test-Buckets/User/Policyen, nur synthetische Daten. Repro: [`scripts/qual-s3-compliance-retention.py`](../../scripts/qual-s3-compliance-retention.py) (+ Offline-Unit-Tests). Löst die Nutzerentscheidung vom 16.11.: [Architekturentscheidung](../architecture/2026-11-16-s3-compliance-retention.md). Keine Produktfreigabe.

## Ergebnis: alle 29 Schritte bestanden (Lauf qual-compliance-ap35-20261116-112352)

### A) Beta-Standard-Bucket-Anlage (Ziel-/Retention-Vertrag)
- ✓ Bucket-Anlage mit Header `x-amz-bucket-object-lock-enabled: true` (200).
- ✓ Default Retention COMPLIANCE/24 h am Bucket gesetzt (200) — bildet das native 24-h-Retentionsfenster ab.
- ✓ Lifecycle-Regel `Filter prefix locks/, Days=1` gesetzt (200) — SEC-015-konform (keine Objektalter-Löschung auf Daten).
- ✓ `GET ?object-lock` verifiziert Mode=COMPLIANCE, Days=24; `GET ?lifecycle` verifiziert die `locks/`-Regel.
- ✓ **Formbefund:** die ObjectLockConfiguration braucht auf RustFS 1.0.5 die Form ohne xmlns, mit `<ObjectLockEnabled>Enabled</ObjectLockEnabled>` und `<Days>` — die xmlns- bzw. `<UntilDate>`-Variante antwortet mit 400 MalformedXML (im Repro dokumentiert).
- ✓ **Bucket-Löschung:** leere COMPLIANCE-Lock-Buckets mit gesetzter Default-Retention sind nicht löschbar (`DELETE Bucket` → 409) — die Bereinigung erfordert das Retentionsablauf-Fenster (Residuum-Buckets aus fehlgeschlagenen Repro-Läufen, im Repro vermerkt).

### B) Versionierung und Unveränderlichkeit geschützter Versionen
- ✓ PUT auf bestehenden Key: **neue aktuelle Version**, die alte Version bleibt (2 Versionen).
- ✓ plain DELETE: **Delete-Marker (204)**, aktuelle Ansicht verborgen (GET → 404).
- ✓ `DELETE ?versionId` unter COMPLIANCE: **403** — auch für die Admin-Identität.
- ✓ `PUT ?retention&versionId`: **403 AccessDenied** („Object is under COMPLIANCE retention and …") — der Schutz ist **weder verkürzbar noch verlängerbar** (frühere Nachweise führten 405; auf dieser Version antwortet der Version-Level-Pfad mit 403 — beides strikt fail-closed, im Repro akzeptiert).
- ✓ Versioning-Suspend: **409** unter COMPLIANCE.
- ✓ `DELETE ?versionId` mit Governance-Bypass: **403** — der GOVERNANCE-Bypass ist unter COMPLIANCE unwirksam.

### C) Angriffsmodell: kompromittierter Source-User
- ✓ Source-User (canned Policy: Get/Put/List auf eigenem Prefix, `DeleteObject` nur `locks/*`; Bindung via `set-user-or-group-policy`) schreibt eigenes Prefix (200).
- ✓ **Recovery bleibt verfügbar:** der Source-User liest geschützte Versionen via `?versionId` (200) — die Verfügbarkeit der Wiederherstellung ist nicht beeinträchtigt.
- ✓ **Kein Löschen:** Datenobjekt-DELETE **403**, `DELETE ?versionId` **403**, Bulk-Delete-Versuch **501** (kein Delete-Marker auf Daten möglich).
- ✓ **Keine Konfigurations-/Schutzänderung:** `PUT ?object-lock` **403**, `PUT ?lifecycle` **403**, `PUT ?versioning` **403**, Admin-API (`remove-canned-policy`) **403**.
- ✓ **Berechtigungstrennung vollständig:** Source-User kann Bucket-Konfiguration, Object Lock, Retention, Lifecycle und administrative Policies nicht verändern.

### D) restic unter aktiver Retention (COMPLIANCE/24 h aktiv)
- ✓ `restic init` am Lock-Bucket (exit 0); Backups 1+2 (exit 0) — COMPLIANCE verhindert das Schreiben neuer Versionen nicht.
- ✓ Restore **byte-identisch** aus geschütztem Speicher (exit 0).
- ✓ `restic forget` (exit 0, Snapshot-Metadaten); `restic prune` (exit 0).
- ✓ **Rest-Report (kein stiller Erfolg):** nach dem Prune bleiben **16 Versionen / 8 Delete-Marker** bis zum Retentionsablauf — der Platzverlust wird **explizit gemeldet**, kein stillschweigender Erfolg bei nicht freigegebenem Platz.
- ✓ Die `locks/`-Lifecycle-Regel bleibt nach den restic-Läufen aktiv (restic-Lockdateien self-clean, SEC-015-konform).

### E) Recovery aus geschützter Version (absichtliche Überschreibung + logische Beschädigung)
- ✓ Der `config`-Key wird absichtlich mit Fremdinhalt überschrieben (neue aktuelle Version durch die Admin-Identität) → **restic-Kommandos scheitern** (logische Beschädigung der aktuellen Ansicht belegt, exit ≠ 0).
- ✓ `GET ?versionId` liefert die **alte config-Version** aus der Versionshistory; zurückgespielt → restic-Zugriff wiederhergestellt, **Restore byte-identisch** (exit 0).
- ✓ **Restrisiko inklusive Retentionsfenster:** die Recovery läuft über die Versionshistory **innerhalb der COMPLIANCE/24 h**; nach Ablauf sind administrativ bereinigte Versionen endgültig weg. Die aktuelle Ansicht bleibt gegen die Schreibidentität angreifbar (dokumentiertes Restrisiko der Entscheidung).

### F) Cleanup
- ✓ Source-User und Policy entfernt (keine residualen Credentials); löschbare Versionen entfernt.
- Residuum: der COMPLIANCE-Bucket `qual-compliance-ap35-20261116-112352` bleibt bis zum Retentionsablauf bewusst bestehen (Versionen-Bereinigung danach via `DELETE ?versionId`); im Repro vermerkt.

## Abgrenzung (nicht bestanden in diesem Teil)
- Die **physische Ausfallmatrix** (#36: Stromausfall, HDD-Ausfall, physisch getrennte Hosts) ist hier **nicht** bestanden — separates Hardware-Gate.
- Der **produktive Adapter-/Provisionierungslauf** (Bucket-Anlage mit Lock aus dem Adapterpfad, konfigurierbare Retention aus dem Zielvertrag) bleibt ein eigener offener Nachweis; diese Qualifikation belegt die Schutzstufe am S3-Backend.
