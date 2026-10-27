# AP03: Offline-Client-CA und verschlüsselte Schlüsseldateien

Entwicklungsstand vom 27. Oktober 2026, [Arbeitspaket #13](https://github.com/Skrockle/Ur-BackupOS/issues/13), [Sicherheitsentscheidung](../architecture/2026-10-27-offline-pki.md). SEC-003/004/008/009/010/011/019/020/021; REQ-CLIENT-001 und REQ-OPS-003. Begrenzter lokaler Provisionierungsweg auf Linux/macOS, keine Produktfreigabe und noch kein vollständiger Secret-Vault.

## Aktuelle Fortschreibung

Seit dem [Browser-/Ausstellerauditblock vom 28. Oktober](2026-10-28-browser-and-issuer-audit.md) verlangen CA-Erzeugung und Ausstellung `--audit-dir` mit initialisiertem Schema-6-State. Die folgenden Bedienbefehle wurden entsprechend ergänzt; die Erstnachweise unten bleiben historisch. Der versionierte Vault und die unabhängige Auditsicherung sind inzwischen in den verlinkten Folgeberichten implementiert.

## Gemeinsamer Ablauf

`internal/privatefs` teilt Eigentümer-, Rechte-, Link- und Ancestorregeln mit SQLite. Neue Bundleverzeichnisse erhalten 0700, Mitglieder 0600. Bestehende Ausgaben werden abgewiesen. Jeder Dateiabschluss und Verzeichnis-Flush wird vor der positiven CLI-Antwort geprüft. Der zuletzt geschriebene `.complete`-Marker kennzeichnet den Bundletyp; beim Laden werden zusätzlich alle benötigten Dateien und ihre kryptografischen Bindungen geprüft. Der Marker allein beweist keine Integrität. Nach fehlgeschlagenem Schreiben/Flush bleibt das eigene Verzeichnis erhalten; es wird nicht überschrieben oder automatisch als CA aktiviert. Bei unbekanntem Ergebnis erst prüfen, nicht dieselbe Ausgabe ersetzen.

Ein Fehler beim letzten Flush kann bereits vollständig lesbare Dateien samt Marker hinterlassen. Der Aufruf meldet trotzdem keinen Erfolg; bestätigte Dauerhaftigkeit und später überprüfbare Vollständigkeit sind verschiedene Aussagen. Der Marker ist kein Transaktions- oder Stromausfallnachweis.

`internal/secrets` verwendet die unveränderte age-Bibliothek mit genau einem nativen X25519-Empfänger. Klartext ist auf 16 KiB, Ciphertext auf 32 KiB begrenzt. Entschlüsselung liefert erst nach vollständig authentifiziertem EOF ein Ergebnis; Manipulation, zusätzliche Daten, Trunkierung, falsche Identity und Größenüberschreitung liefern keinen Klartext. Es gibt keine Passphrase-/SSH-/Plugin- oder Klartextausweichroute. Der private age-Entschlüsselungsschlüssel ist selbst eine geschützte Datei und muss unabhängig vom verschlüsselten CA-/Clientbundle aufbewahrt werden. Seine Kopie ist zur Rettung erforderlich.

`internal/pki` erzeugt P-256-Schlüssel, PKCS#8-in-age-Dateien und PKCS#10-CSRs. Die Client-CA wird lokal erzeugt und ausschließlich durch den Offline-Ausstellungsaufruf entschlüsselt. Der Client erzeugt seinen Schlüssel selbst und übergibt nur die öffentliche CSR. Die CA verlangt eine gültig signierte, begrenzte CSR und das gemeinsame erlaubte öffentliche Schlüsselprofil. Subject, SANs, Erweiterungen und Rollenbehauptungen der CSR werden nicht übernommen. Zertifikate besitzen nur DigitalSignature/ClientAuth, eine feste unprivilegierte Benennung, zufällige Seriennummer und zwölf Stunden Gültigkeit, durch CA-Ablauf begrenzt. Die CA gilt fünf Jahre; produktive Erneuerungs-/Betriebsstrategie und unabhängige Abnahme stehen aus.

Der gemeinsame Clientloader prüft CA-/Clientprofil, CSR-Schlüsselbindung und Zertifikat-/Privatschlüsselpaar. Er entschlüsselt ausschließlich im Speicher und liefert eine `tls.Certificate`. Er ist für den späteren gemeinsamen Agenten vorbereitet; ein laufender produktiver Agent ist dadurch noch nicht vorhanden. Go garantiert keine vollständige Zeroisierung aller Speicher-/Swapreste.

## Lokale CLI

Nur absolute Pfade in zuvor gewählten isolierten Entwicklungsverzeichnissen verwenden. Die folgenden Platzhalter bezeichnen verschiedene Orte auf Aussteller und Client; dies ist kein automatisch ausführbares Installationsskript. Für jeden Client einen eigenen Entschlüsselungsschlüssel verwenden.

```sh
# Auf dem unabhängigen Aussteller: separates geschütztes Schlüsselmedium.
urbackupos-server secret-key-init --out /ABS/issuer-key
urbackupos-server state-init --dir /ABS/issuer-state
urbackupos-server pki-ca-init --audit-dir /ABS/issuer-state --recipient /ABS/issuer-key/recipient.txt --out /ABS/offline-ca

# Auf dem jeweiligen Client, mit eigener age-Identity.
urbackupos-server secret-key-init --out /ABS/client-key
urbackupos-server pki-request --recipient /ABS/client-key/recipient.txt --out /ABS/client-request

# Nur request.pem kontrolliert zum Aussteller übertragen, dort als 0600-Datei.
urbackupos-server pki-issue --audit-dir /ABS/issuer-state --authority /ABS/offline-ca --identity /ABS/issuer-key/identity.txt --request /ABS/incoming/request.pem --out /ABS/issued-client
```

Bundledateien:

| Typ | Inhalt |
| --- | --- |
| `age-identity-v1` | `identity.txt` geheim, `recipient.txt` öffentlicher Empfänger, Fertigmarker |
| `client-ca-v1` | `ca.pem` öffentlicher Vertrauensanker, `ca-key.age` verschlüsselter Signaturschlüssel, Fertigmarker |
| `client-request-v1` | `request.pem` öffentliche CSR, `client-key.age` verschlüsselter Clientschlüssel, Fertigmarker |
| `client-certificate-v1` | `certificate.pem` öffentliches Clientzertifikat, Fertigmarker |

Nur `certificate.pem` zum Client zurückgeben; `ca.pem` über einen vertrauenswürdigen Kanal verteilen und ausdrücklich als Client-CA des Servers konfigurieren. Private age-Identity und verschlüsselte CA-Datei gehören nicht in Clientpakete, Quellcode, Supportexporte oder Netzwerkanfragen. Einzelne Identity-/Empfängerdateien können unabhängig vom ursprünglichen Bundle an einen geschützten Ort kopiert werden; der Dateileser verlangt native Eigentums-/Rechte-/Linkschutzregeln, nicht einen danebenliegenden Marker.

Rollen und Bereiche werden anschließend ausschließlich durch den bestehenden [Einladungs-/Rotationsvertrag](2026-10-27-managed-identities.md) vergeben. Weder CSR noch ausgestelltes Zertifikat gewähren automatisch Agenten- oder Administratorrechte. Der Netzwerkserver lädt keine private CA und erhält keinen neuen Online-CSR-Endpunkt. Server-TLS-Zertifikate werden von diesem Client-CA-Pfad nicht ausgestellt. Die ursprüngliche PKI-Stufe änderte Schema 3 nicht; der aktuelle Auditpfad benötigt Schema 6.

`state-backup` sichert weiterhin ausschließlich den SQLite-Zustand. Es übernimmt weder CA-/Clientbundles noch age-Identities. Deren unabhängige geschützte Aufbewahrung ist zusätzlich erforderlich; eine SQLite-Kopie ersetzt keine Schlüsselrettung.

CLI-Ausgaben enthalten nur `created` und den festen Kommandonamen. Die Schlüssel liegen nie in Argumentwerten oder Standardausgabe. Fehler geben keine eingelesenen Schlüsselwerte wieder. Bei Ausgabe-/Flushfehlern gibt es keine Erfolgsmeldung; bestehende Ziele bleiben erhalten.

## Nachweise und Grenzen

Neue Komponenten zunächst mit fehlschlagenden Tests nachgewiesen, anschließend Go-Implementierung: Standard-age-Interoperabilität, falsche Schlüssel/Empfänger, Authentifizierung bis EOF, Trunkierung/Manipulation/Größenlimits, private Rechte, Symlinks/Hardlinks, unzuverlässige Eltern, doppelte und zwölf parallele Erzeuger, fehlende Mitglieder/Marker und deterministisch fehlgeschlagener Flush vor Veröffentlichung. Der Wiederanlauftest verweigert das unvollständige Ergebnis und ein überschreibendes Retry. Dies ist ein injizierter Speicherfehler, kein physischer Stromausfalltest.

PKI-Negativfälle: CA-/Clientschlüsselmismatch, CA-Fristen, durch CA-Ablauf gekappte Blattgültigkeit, beschädigte verschlüsselte CA, ungültige/unsignierte/schwache/überlange oder mehrdeutige CSRs, zusätzliche PEM-Inhalte und CSR-Eskalation. Native CLI-Tests prüfen getrennte Dateien, unterdrückte Secrets, bestehende Ausgaben, ungültige Argumente und Abbruch vor Start. Testartefakte enthalten nur synthetische Schlüssel in neuen temporären Verzeichnissen.

Die Schlussprüfung ergänzt einen funktionalen RED→GREEN-Regressionstest: `encoding/pem.Decode` kann einen beschädigten ersten Block überspringen und einen nachfolgenden gültigen Block lesen. Der gemeinsame CA-/CSR-Decoder verlangt deshalb vorab genau einen BEGIN-/END-Umschlag und verweigert diese Mehrdeutigkeit.

Die bestehende echte mTLS-/SQLite-Lifecycleprüfung läuft zusätzlich mit selbst ausgestellten Zertifikaten, getrennten Aussteller-/Client-age-Identities und unabhängigem Server-TLS-Vertrauen. Sie prüft Einladung, Replay, Objekt-/Rollengrenzen, Rotation, Widerruf und die weitere Verwendung derselben TCP/TLS-Verbindungen. Bereinigter Auditexport enthält weder Aufnahme- noch Rotationstoken.

Lokal Go 1.27.3/Linux amd64: `go test -count=1 ./...`, `go vet ./...`, `gofmt`, `go mod tidy` und `git diff --check` bestanden. [Implementierung 038263f](https://github.com/Skrockle/Ur-BackupOS/commit/038263ff213991dbae283da8f60c9725b1942e4c), [abschließende Parserhärtung e363d10](https://github.com/Skrockle/Ur-BackupOS/commit/e363d104b51b144009cbf13983de20d0d903ebd7), [finale Code-CI 40541831518](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40541831518): alle acht Jobs erfolgreich. Native Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehender Checker-/Updater-Publisher bestanden. Der lokale native Serverbuild meldet exakt `e363d104b51b144009cbf13983de20d0d903ebd7` mit `modified=false`. Lokal fehlen C-Compiler/CGO für Race; Windows-Schlüssel-/State-Dateipfade bleiben ausdrücklich gesperrt, plattformunabhängige age-Tests laufen auch dort. Die spätere Nachweispflege ändert nur Dokumentation und einen präzisierenden Go-Kommentar, kein Laufzeitverhalten.

Offen in #13: vollständiger rollengetrennter Secret-Vault und geschützte Übergabe an Backends, Aussteller-/Schlüssel-Audit, externe Audit-/Widerrufs-/Recoveryqualifikation und öffentliche Browseradministration. Unabhängiger Sicherheitsreview, LUKS-/Swapbetrieb und reale Ersatzhost-/Medienrettung bleiben eigene Freigabegates. Keine erfolgreiche Backup-/Restore-/Totalausfallabnahme; `/readyz` bleibt 503 und `backup_ready=false`.

## Fremdkomponenten und Lizenzen

`filippo.io/age v1.3.2` ist direkt gepinnt; `filippo.io/hpke v0.4.0` ist eine transitive Modulabhängigkeit. [age-Lizenz](../licenses/age.txt), [hpke-Lizenz](../licenses/hpke.txt); vollständiges Releaseinventar bleibt AP19. Der Server ist weiterhin außerhalb des automatisch veröffentlichten Checker-/Updater-Programmsatzes. Bei späterer Serverdistribution müssen die Lizenztexte mitgeliefert werden. Bestehende Abhängigkeiten werden nicht heruntergestuft.
