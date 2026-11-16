# COMPLIANCE Object Lock mit Default Retention und locks/-Lifecycle (RustFS 1.0.5, echte Instanz)

16. November 2026, #35 (Beta-Schutzstufe). Umgebung: VM ur-backupos-dev, gepinnte RustFS-1.0.5-Instanz (8er-EC:2-Set) hinter SSH-Tunnel `127.0.0.1:19110 → VM:9110` (TLS, Lab-CA), Admin-Identität = Adapter-Credentials aus der 0600-Env-Datei des Labs, ausschließlich eigene Test-Buckets/User/Policyen, nur synthetische Daten. Repro: [`scripts/qual-s3-compliance-retention.py`](../../scripts/qual-s3-compliance-retention.py) (+ Offline-Unit-Tests). Löst die Nutzerentscheidung vom 16.11.: [Architekturentscheidung](../architecture/2026-11-16-s3-compliance-retention.md). Keine Produktfreigabe. Finale Läufe nach dem unabhängigen Review (4 nicht-blockierende Befunde, alle bestätigt und behoben) und zwei materialien Formkorrekturen: die S3-Days-Einheit ist Tage (Days=1 = das 24-h-native Fenster; ein erster Lauf lief mit Days=24 = 24 Tage — verworfen) und put-object-retention auf COMPLIANCE-Versionen ist flaky (Verkürzung konsequent verweigert, Verlängerung inkonsistent — 200 und 403 beobachtet). Zweiter unabhängiger Review über die deep-Route (gpt-6.1-sol/openai-codex, zur Laufzeit verifiziert): 7 Befunde, alle bestätigt und behoben — dieser Stand ist der Re-Run mit dem korrigierten Repro.

## Ergebnis: alle 33 Schritte bestanden (finaler Lauf qual-compliance-ap35-20261116-134617, Days=1; Zähler programmatisch aus der AST der step()-Aufrufe verifiziert)

### A) Beta-Standard-Bucket-Anlage (Ziel-/Retention-Vertrag)
- ✓ Bucket-Anlage mit Header `x-amz-bucket-object-lock-enabled: true` (200).
- ✓ Default Retention COMPLIANCE/**Days=1** am Bucket gesetzt (200) — 1 Tag = das native 24-h-Retentionsfenster (**Formbefund: die S3-Days-Einheit ist Tage**, nicht Stunden; ein erster Lauf mit Days=24 qualifizierte versehentlich 24 Tage und wurde verworfen). **Am Lauf asserted:** `GET ?object-lock` prüft Mode UND Days=1 (Review-Befund: zuvor nur gelesen, nicht asserted).
- ✓ Lifecycle-Regel `Filter prefix locks/, Days=1` gesetzt (200) — SEC-015-konform (keine Objektalter-Löschung auf Daten).
- ✓ `GET ?object-lock` verifiziert Mode=COMPLIANCE, Days=1; `GET ?lifecycle` verifiziert die `locks/`-Regel.
- ✓ **Formbefund:** die ObjectLockConfiguration braucht auf RustFS 1.0.5 die Form ohne xmlns, mit `<ObjectLockEnabled>Enabled</ObjectLockEnabled>` und `<Days>` — die xmlns- bzw. `<UntilDate>`-Variante antwortet mit 400 MalformedXML (im Repro dokumentiert).
- ✓ **Bucket-Löschung:** leere COMPLIANCE-Lock-Buckets mit gesetzter Default-Retention sind nicht löschbar (`DELETE Bucket` → 409) — die Bereinigung erfordert das Retentionsablauf-Fenster (Residuum-Buckets aus fehlgeschlagenen Repro-Läufen, im Repro vermerkt).

### B) Versionierung und Unveränderlichkeit geschützter Versionen
- ✓ PUT auf bestehenden Key: **neue aktuelle Version**, die alte Version bleibt (2 Versionen).
- ✓ plain DELETE: **Delete-Marker (204)**, aktuelle Ansicht verborgen (GET → 404).
- ✓ `DELETE ?versionId` unter COMPLIANCE: **403** — auch für die Admin-Identität.
- ✓ `PUT ?retention&versionId` **Verkürzung (+1 h): 403 AccessDenied** — die sicherheitsrelevante Eigenschaft (Schutz nicht verkürzbar) ist in **jeder Beobachtung** verweigert (403 dreimal, 405 am Bucket-Level-Pfad).
- ✓ `PUT ?retention&versionId` **Verlängerung (+48 h): beobachtet** — RustFS 1.0.5 verhält sich hier **inkonsistent** (200 mit verifiziertem neuem RetainUntil in einem Lauf, 403 in einem Fokusprobe; im finalen Lauf angenommen, RetainUntil verifiziert verlängert) — im Repro beobachtend dokumentiert, nicht asserted; die Verlängerung ist unbedenklich (stärkt nur den Schutz). **Review-Korrektur:** der PUT-Status wird im Repro separat erfasst und nie durch ein nachfolgendes GET überschrieben (zuvor wurde der GET-Status als „extension code" protokolliert).
- ✓ Versioning-Suspend: **409** unter COMPLIANCE.
- ✓ `DELETE ?versionId` mit Governance-Bypass: **403** — der GOVERNANCE-Bypass ist unter COMPLIANCE unwirksam.

### C) Angriffsmodell: kompromittierter Source-User
- ✓ Source-User (canned Policy: Get/Put/List auf eigenem Prefix, `DeleteObject` nur `locks/*`; Bindung via `set-user-or-group-policy`) schreibt eigenes Prefix (200).
- ✓ **Recovery bleibt verfügbar:** der Source-User liest geschützte Versionen via `?versionId` (200) — die Verfügbarkeit der Wiederherstellung ist nicht beeinträchtigt.
- ✓ **Kein Löschen:** Datenobjekt-DELETE **403**, `DELETE ?versionId` **403**, Bulk-Delete über die **kanonische Form `POST /{bucket}?delete` (mit Content-MD5): HTTP 200 mit je-Objekt-`<Error><Code>AccessDenied`** für `data/alpha` — die Verweigerung ist **rechtebasiert je Objekt** (Admin-Gegenprobe: 200 mit `<Deleted>`, erlaubt); kein Delete-Marker auf Daten möglich. **Korrektur (deep-Review):** die frühere 501-Klassifikation („Endpoint unimplementiert, strukturell") stammte von der unkanonischen Objektpfad-Form `POST /{bucket}/{key}?delete` — sie antwortet 501, belegt aber nicht das Verhalten des echten Endpoints.
- ✓ **Keine Konfigurations-/Schutzänderung:** `PUT ?object-lock` **403**, `PUT ?lifecycle` **403**, `PUT ?versioning` **403**, `PUT ?retention&versionId` (Verkürzung) **403** — PutObjectRetention nicht gewährt (im finalen Lauf am Engine-Pfad getestet, zuvor nur behauptet), Admin-API (`remove-canned-policy`) **403**.
- ✓ **Berechtigungstrennung vollständig:** Source-User kann Bucket-Konfiguration, Object Lock, Retention, Lifecycle und administrative Policies nicht verändern.

### D) restic unter aktiver Retention (COMPLIANCE/24 h aktiv)
- ✓ `restic init` am Lock-Bucket (exit 0); Backups 1+2 (exit 0) — COMPLIANCE verhindert das Schreiben neuer Versionen nicht.
- ✓ Restore **byte-identisch** aus geschütztem Speicher (exit 0).
- ✓ `restic forget` (exit 0, Snapshot-Metadaten); `restic prune` (exit 0).
- ✓ **Rest-Report (kein stiller Erfolg):** nach dem Prune bleiben **16 Versionen / 9 Delete-Marker** bis zum Retentionsablauf (der zusätzliche Marker stammt aus der Admin-Bulk-Delete-Gegenprobe) — der Platzverlust wird **explizit gemeldet**, kein stillschweigender Erfolg bei nicht freigegebenem Platz.
- ✓ Die `locks/`-Lifecycle-Regel bleibt nach den restic-Läufen aktiv (geprüft: Regel lesbar); **Self-Clean zeitlich begrenzt:** Lock-Objekte erben die Bucket-Default-Retention COMPLIANCE/24 h — die Days=1-Regel entfernt sie erst nach Retentionsablauf (Lock-Retention-Nachweis 15.11); ein direkter Nachweis des Bereinigungseffekts nach Ablauf gehört in den geplanten produktiven Betriebslauf.

### E) Recovery aus geschützter Version (absichtliche Überschreibung + logische Beschädigung)
- ✓ Der `config`-Key wird absichtlich mit Fremdinhalt überschrieben (neue aktuelle Version durch die Admin-Identität) → **restic-Kommandos scheitern** (logische Beschädigung der aktuellen Ansicht belegt, exit ≠ 0).
- ✓ `GET ?versionId` liefert die **alte config-Version** aus der Versionshistory; zurückgespielt → restic-Zugriff wiederhergestellt, **Restore byte-identisch** (exit 0).
- ✓ **Restrisiko inklusive Retentionsfenster:** die Recovery läuft über die Versionshistory **innerhalb der COMPLIANCE/24 h**; nach Ablauf sind administrativ bereinigte Versionen endgültig weg. Die aktuelle Ansicht bleibt gegen die Schreibidentität angreifbar (dokumentiertes Restrisiko der Entscheidung).

### F) Cleanup
- ✓ Source-User und Policy entfernt (keine residualen Credentials); löschbare Versionen entfernt.
- Residuum: der COMPLIANCE-Bucket `qual-compliance-ap35-20261116-134617` (Days=1, finaler Lauf) bleibt bis zum Retentionsablauf bewusst bestehen (Versionen-Bereinigung danach via `DELETE ?versionId`); dazu `...-120624` (vorangehender Lauf) und `...-134424` (abgebrochener Re-Run vor der Bulk-Delete-Korrektur — User/Policy entfernt, `list-users`/`list-canned-policies` verifiziert 0 residual) sowie 6 leere Buckets mit Days=24-Konfiguration aus den verworfenen Läufen (nicht löschbar, DELETE Bucket → 409); im Repro vermerkt.

### G) Produktiver Provisionierungslauf (Adapterpfad, 16.11.)

- **Vertrag:** das Binding trägt den optionalen Object-Lock-Vertrag (`S3ObjectLock{Mode, Days}`) — die Retention kommt aus dem Zielvertrag (REQ-RET-001), nicht aus dem Repro-Script. GOVERNANCE und Days=0 werden fail-closed abgewiesen (Einheiten-Vertragsprüfung).
- **Fail-closed-Verhalten:** fehlender Bucket → Anlage mit Header `x-amz-bucket-object-lock-enabled: true` + `PUT ?object-lock` (die bewährte Form ohne xmlns, mit `ObjectLockEnabled` und `Days`); vorhandener Bucket → `GET ?object-lock` muss den Vertrag erfüllen — jede Abweichung bricht die Adapterinitialisierung, die qualifizierte Schutzstufe wird nie still übersprungen.
- **Authority:** die Anlage läuft unter der Owner-Authority des Adapters (Adapter-Identität = Wartungsrolle, Nutzerentscheidung 15.11.); SigV4 auf stdlib-Primitiven nach AWS-Spec (kanonische Query in der MinIO-kompatiblen Form `k=` auch für wertlose Parameter).
- **Verifikation:** Lock-Probe auf dem provisionierten Bucket zeigt COMPLIANCE/Days=1; der Backup läuft über den gemeinsamen Runner gegen den provisionierten Bucket und committet die dauerhafte Referenz (SEC-012). Test: `internal/nativelab/s3_provisioning_test.go` (Opt-in, Lauf 14,9 s).

## Abgrenzung (nicht bestanden in diesem Teil)
- Die **physische Ausfallmatrix** (#36: Stromausfall, HDD-Ausfall, physisch getrennte Hosts) ist hier **nicht** bestanden — separates Hardware-Gate.
- Der **produktive Adapter-/Provisionierungslauf** (Bucket-Anlage mit Lock aus dem Adapterpfad, konfigurierbare Retention aus dem Zielvertrag) ist am 16.11. am Adapterpfad nachgeholt: `TestS3BucketProvisionierungMitLockAusDemAdapterpfad` (Opt-in, echte Instanz) — der Adapter provisioniert den fehlenden Bucket mit dem Lock-Vertrag aus dem Binding (`S3ObjectLock{Mode: COMPLIANCE, Days: 1}`) unter der Owner-Authority (Nutzerentscheidung 15.11.), verifiziert die Schutzstuktur fail-closed (`GET ?object-lock`; Abweichung bricht die Initialisierung), und der Backup läuft über den gemeinsamen Runner mit dauerhafter Referenz (SEC-012). Details siehe Abschnitt G.
