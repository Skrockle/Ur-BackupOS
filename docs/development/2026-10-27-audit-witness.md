# AP03: unabhängige Auditsicherung und Recoveryadministration

[Issue #13](https://github.com/Skrockle/Ur-BackupOS/issues/13), [Sicherheitsentscheidung](../architecture/2026-10-27-audit-witness.md). SEC-003/004/005/008/010/011/012/019/020/021; REQ-OPS-003/REQ-CLIENT-001. Entwicklungsstand, keine Produktions-/Backendfreigabe.

## Programme und Datenfluss

`urbackupos-witness` ist ein eigenes natives Go-Programm derselben Codebasis. Produktiv benötigt es unabhängig administrierten Host/Datenträger und getrennte Collector-/Recoveryidentitäten. Zwei Prozesse oder Verzeichnisse auf derselben VM erfüllen diese tatsächliche Trennung nicht. Die Tests verwenden ausdrücklich getrennte isolierte Dienste auf Loopback mit synthetischen Zertifikaten. SQLite, TLS/X.509 und SHA-256 bleiben vorhandene native Bibliotheken; der Inhaltsdigest ist eine Identifikation, keine eigene Signatur oder Root-Manipulationssicherung.

```mermaid
flowchart LR
  C[Controller: begrenzter Auditpuffer] -->|dauerhaft vorbereiteter Batch| W[Unabhängiger Go-Auditdienst]
  W -->|Quittung nach SQLite-Commit| C
  O[Getrennte Recoveryidentität] -->|Restore und neue Identitäten bestätigen| W
  W -->|aktuelle Epoche und Freigabe| R[Wiederhergestellter Controller]
  R --> A[Neuer Administrator: nur lesend]
  R --> B[Jobs und Secretfreigaben bleiben gesperrt]
```

Schema 5 ergänzt Instanzkennung, Epoche, bestätigte Grenzen, einen dauerhaft vorbereiteten Batch und begrenzte Quittungen. Bestehende Schema-1/2/3/4-Zustände ausschließlich mit `state-migrate --dir /ABS/state --backup /ABS/new-before` nach nativer geprüfter Vorherkopie migrieren. Kein automatischer Schemawechsel; Widerrufe, Joblocks und Secretversionen bleiben erhalten.

Pro Publikation höchstens 2048 Ereignisse jedes Stroms, insgesamt höchstens 4 MiB. Auch gleichzeitig volle Ledger mit maximal langen gültigen Kennungen bleiben so publizierbar. Verlorene Antworten bestätigen lokal nichts: derselbe gespeicherte Batch wird nach Neustart wiederholt. Sein Inhalt wird nochmals mit den tatsächlichen lokalen Ereignissen verglichen. Der Dienst prüft Instanz, Writer, Epoche, Vorgängergrenzen und Inhalt; gleiche ID/Inhalt ist idempotent, geänderter Inhalt/Lücken/alte Writer werden verweigert. Quittung erst nach dauerhaftem SQLite-Commit, lokale Rotation erst nach verifizierter Quittung. Der letzte bestätigte Datensatz bleibt als Sequenzanker erhalten. Lokale Audit-APIs zeigen anschließend den begrenzten Puffer; die historische Ablage liegt unabhängig. Intrinsische Widerrufe werden nicht gelöscht.

Grenzen: lokal Ledgerzeilen nach [Protokolle reichen zehn Jahre](../architecture/2026-12-27-ledger-limits.md) einschließlich Anker und 65536 Quittungen; extern 131072 Datensätze und höchstens 256 MiB SQLite. Volle/unklare externe Ablage erlaubt keine lokale Rotation. Beide Dienste teilen native Eigentums-/Lock-/Verbindungsschutzregeln: 64 Verbindungen, acht aktive Requests, feste Header-/Body-/Zeitlimits. Dateipfade zunächst Linux/macOS, unter Windows gesperrt. Keine Werte, Tokens, Ciphertexte oder privaten Schlüssel im Auditprotokoll; keine Collector-Löschroute.

## Einrichtung

Controllerinstanz mit `urbackupos-server audit-status --dir /ABS/state` anzeigen. Auf dem unabhängigen Host mit dieser Instanz und dem öffentlichen SHA-256-Fingerprint des Collector-Zertifikat-DER initialisieren:

```sh
urbackupos-witness init --dir /ABS/new-witness --instance INSTANCE_HEX --writer-fingerprint COLLECTOR_CERT_SHA256
urbackupos-witness serve --config /ABS/private-witness.json
```

Private Dienstkonfiguration, alle Pfade absolut:

```json
{"listen":"127.0.0.1:9443","certificate_file":"/ABS/witness-server.crt","key_file":"/ABS/witness-server.key","client_ca_file":"/ABS/collector-ca.pem","state_dir":"/ABS/new-witness","recovery_fingerprints":["RECOVERY_CERT_SHA256"]}
```

Listenadresse ausdrücklich Loopback oder private Management-IP, vom Serverzertifikat abgedeckt. Für getrennte Hosts eine tatsächlich abgesicherte Managementadresse verwenden. Recoveryidentität und Writer müssen verschieden sein. Clientkonfiguration für jede Identität separat:

```json
{"url":"https://127.0.0.1:9443","ca_file":"/ABS/witness-ca.pem","certificate_file":"/ABS/collector.crt","key_file":"/ABS/collector.key"}
```

Keine Proxys, Redirects, Cookies oder unsicheren Ersatzverbindungen. Frischer TLS-Handshake je Witness-Anfrage; Clientprofil und Ablauf zusätzlich je Request geprüft. Infrastrukturkeys nur aus geschützten Dateien. Die strenge kurzlebige ClientAuth-Prüfung wird nicht abgeschwächt; automatisierter Infrastrukturzertifikatsbetrieb/-rotation ist weiterhin vor Produktbetrieb zu qualifizieren.

Im Controller verweist `audit_witness_file` auf seine private Clientkonfiguration. Nach bestätigter Bindung verlangt der Server diese Konfiguration. Normaler Start gleicht zuerst den unabhängigen Head ab; ein alter leerer Puffer darf einen weiter fortgeschrittenen Head nicht als Erfolg werten. Ein einzelner Worker läuft sofort und alle 30 Sekunden, höchstens acht Präfixe/25 Sekunden je Zyklus. Ein laufender normaler Controller puffert bei Ausfall begrenzt weiter; volle Ledger sperren kritische Operationen. `/api/v1/status` zeigt unter `audit_progress` bestätigte/lokale Sequenzgrenzen und unbestätigte Publikation. Das bestätigt keinen Backendabschluss oder tatsächlichen RPO.

```sh
# Bei gestopptem Controller manuell publizieren.
urbackupos-server audit-publish --dir /ABS/state --config /ABS/private-collector.json
# Bei gestopptem Witness einen validierten externen Metadatensatz inspizieren.
urbackupos-witness record --dir /ABS/new-witness --id PUBLIC_BATCH_OR_RESTORE_ID
```

## Kontrollierter Recoveryweg

`vault-restore` bleibt isoliert und unterstützt Schema-4-/5-Archive. Schema 4 wird ausschließlich im neuen Teilziel geprüft und auf 5 gehoben; Originalbytes bleiben erhalten. Neue Restorekennung und Originalsnapshot-Digest binden weitere Freigaben. `recovery_pending=1` wird vor Veröffentlichung bestätigt. Bei vollem Ledger dokumentiert der zwingende Kontrollsatz die Isolation; fehlender Platz für einen optionalen zusätzlichen Stagingevent verhindert die Schlüsselrettung nicht.

```sh
urbackupos-server recovery-admin-request --dir /ABS/restored --recipient /ABS/separate-admin-key/recipient.txt --out /ABS/new-admin-request
```

Diese frische lokal erzeugte CSR enthält einen neuen Schlüssel; sein Privatteil liegt verschlüsselt. CSR über den bestehenden Offline-Client-CA-Pfad ausstellen. Ein älteres Zertifikat passt nicht zum gespeicherten neuen SPKI-Digest. Einen anderen Writer mit eigener privater Konfiguration bereitstellen und die getrennt gepinnte Recoveryautorität nutzen:

```sh
urbackupos-server recovery-admin-enable --dir /ABS/restored --authority-config /ABS/private-recovery-client.json --writer-config /ABS/private-new-writer.json --admin-certificate /ABS/fresh-admin.crt --client-ca /ABS/current-controller-client-ca.pem
```

Der Dienst bestätigt eine neue Epoche für genau Instanz, Restore, Snapshot, neuen Administrator und anderen Writer. Der alte Writer kann dort nicht weiter anhängen. Wiederholung nach verlorener Antwort ist idempotent, veränderte Anfrage/alte Freigabe nicht. Der lokale Commit widerruft konservativ alle wiederhergestellten verwalteten Identitäten; alte Einladungen können sie nicht reaktivieren. Externe Bestätigung und lokale Quittung sind verpflichtend.

Controllerkonfiguration danach mit genau einem neuen Administratorclient, dessen Zertifikatfp zur Freigabe gehört; `audit_witness_file` verweist auf den neuen Writer. Start und jeder Request prüfen die aktuelle unabhängige Bestätigung. Nur dieser Administrator darf lesen; POST/Schreibpfade, alte Identitäten sowie offline fehlende oder inzwischen ersetzte Bestätigungen werden verweigert. Ausgabe ausdrücklich `read_only=true`, `recovery_pending=true`: **keine neuen Jobclaims und keine Secretfreigaben**. Ein alter Backendprozess wird nicht für beendet erklärt. Tatsächliches Fencing/Abgleich/Backendrestore bleibt #14/#17/AP20.

## Nachweise und Grenzen

Neue Verträge zuerst RED→GREEN. Echte mTLS-Publikation, getrennte Rollen, idempotente Wiederholung/Neustart, verlorene Antwort nach Commit, neuer Administrator statt altem Zertifikat und alter Writer nach Epochenwechsel geprüft. Neue Claims bleiben gesperrt, POST wird verweigert; eine spätere externe Freigabe sperrt weitere GETs auf derselben Controllerverbindung. Sequenzanker, gleichzeitig volle lange Ledger, korrupter Pendinginhalt und alter leerer Puffer haben funktionale Regressionstests. Schema-4→5-Prozessverlust erhält Original/Jobs/Wertversionen; altes Schema-4-Recoveryarchiv wird nur im isolierten neuen Ziel angehoben. Gemeinsame Verbindungs-/Lock-Negativtests bleiben aktiv.

Lokal Go 1.27.3/Linux amd64: `go test -count=1 ./...`, `go vet ./...`, Format, Diff- und Dokumentlinkprüfung bestanden. [Code e5fd603](https://github.com/Skrockle/Ur-BackupOS/commit/e5fd60372ee1f87b43845744af67f948462a43ec), [CI 40597470033](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40597470033): alle acht Jobs erfolgreich, einschließlich nativer Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehendem Entwicklungspublisher. Beide nativen Programme `urbackupos-server` und `urbackupos-witness` melden exakt diesen Commit mit `modified=false`. Lokal fehlen C-Compiler/CGO für Race; Windows-Datei-/Stateintegration bleibt gesperrt/übersprungen. Nachfolgende Nachweispflege ändert nur Dokumentation.

Ausschließlich temporäre synthetische Daten. Tatsächliche Host-/Unixrechte-/LUKS-/Datenträgertrennung, Infrastrukturzertifikatsbetrieb/-rotation, Aufbewahrung/Quotenalarme, vor einem Crash unpublizierte Historie und unabhängiger Sicherheitsreview bleiben Freigabegates. Aussteller-/PKI-Audit und Browseradministration bleiben in #13 offen. Server und Witness sind außerhalb des signierten Checker-/Updater-Programmsatzes; kein automatisches Deployment.
