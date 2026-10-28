# AP03: Browseradministration und Ausstelleraudit

Aktueller Funktions-/Gestaltungsstand: [Backup-Arbeitsbereich mit echter Konfigurationsanlage](2026-10-28-backup-workspace.md). Die früheren Screenshots und Prüfungen sind historische Nachweise, keine Nutzerabnahme des Designs.

Stand: 28. Oktober 2026, [AP03/#13](https://github.com/Skrockle/Ur-BackupOS/issues/13). [Sicherheitsentscheidung und Teilplan](../architecture/2026-10-28-browser-and-issuer-audit.md), [Designsystem](../../DESIGN.md), [gemeinsamer Bedienvertrag](../../UX-CONTRACT.md). REQ-UI-001–003, REQ-ARCH-002/003, SEC-001–006/011/016/018. Dieser Block ergänzt die Entwicklungsintegration; er erteilt keine Backup-, Restore- oder Betriebsfreigabe.

Aktuelle UI-Richtung und neue Screenshots: [zweisprachige Betriebsoberfläche mit Dark/Light/System](2026-10-28-localized-console.md). Die nachfolgenden Sicherheits-/Session-/Ausstellerauditbelege bleiben gültig; die frühere helle Schutzkette ist historisch.

## Implementierter Umfang

Die gemeinsame Oberfläche verwendet eingebettete Go-Templates/CSS und ein kleines Interaktionsskript. Übersicht, Aufträge, Schlüssel-Metadaten, Identitätsinventar, Sicherheits-/Identitätsnachweise, Anmeldung und Abmeldung greifen auf dieselbe Policy und denselben dauerhaften Zustand wie die nativen APIs zu. Keine zweite Frontendfachlogik, keine externen Fonts/Requests, keine Demoerfolge.

- Administrator: gesamtes Inventar/Audit, Vorschau und dauerhafter Identitätswiderruf bei aktiviertem Verwaltungsmodus. Exakte ID-Bestätigung, aktueller Rechteabgleich in derselben Schreibtransaktion, wiederholter Widerruf idempotent.
- Backupoperator: ausschließlich zugewiesene Aufträge und Schlüssel-Metadaten.
- Prüfer: diese Metadaten und die zugehörigen Secret-Auditereignisse. Globale Identitäts-/PKI-/Browserereignisse bleiben Administratoren vorbehalten; ein zufälliger Gleichstand von Text-IDs überträgt keine Berechtigung.
- Agent, Status und Metrics: kein Browserverwaltungszugang.

Listen filtern Berechtigungen vor Anzahl und Pagination, maximal 25 Zeilen je Seite. Öffentliche ID-Präfixsuche und Seitennummer sind URL-Zustand; keine Tokens oder Secretwerte. Quellen-/Repositorynamen sind öffentliche Verwaltungsmetadaten innerhalb der zugewiesenen Rolle, kein Secrettransport. Tabellen behalten auf schmalen Bildschirmen alle Spalten und Aktionen.

Anmeldung verlangt weiterhin ein gültiges autorisiertes Clientzertifikat. Session und synchronisierter CSRF-Token kommen in getrennte Secure/HttpOnly/SameSite=Strict/__Host-Cookies. Der Token wird durch den Server ins versteckte Formularfeld übernommen; kein LocalStorage oder JavaScriptzugriff erforderlich. Fristen, Zertifikatsbindung, Quoten und Originprüfung stammen aus `internal/access.Sessions`. Domainrechte werden bei jedem Aufruf aktuell geprüft. `strict-origin` erhält die Origin-Prüfbarkeit bei nativen Formularnavigationen, ohne Pfade/Queries im Referer zu übertragen; `no-referrer` hatte im echten Browser `Origin: null` erzeugt. CSP verbietet fremde Ressourcen, Inlinecode, Frames und fremde Formularziele.

Fehlgeschlagene sicherheitsbezogene Browserzugriffe verwenden den bestehenden begrenzten Ablehnungszähler, ohne Eingabewerte aufzubewahren. Dieser Zähler gehört zum lokalen Zustand und ist kein separat extern quittierter Ereignisstrom. Erfolgreicher Login/-logout wird im gemeinsamen Ledger dokumentiert. Ein nicht bestätigtes Loginaudit verwirft die vorläufige Sitzung. Abmeldung beendet sie auch dann, wenn das nachfolgende Audit nicht bestätigt werden kann. Neustart verwirft alle Sitzungen. Nach Widerruf erhält auch die noch bestehende TLS-Verbindung mit vorher gültiger Sitzung keinen Zugriff mehr.

Im Recoverybetrieb sind ausschließlich der neu unabhängig bestätigte Administrator und lesende Seiten zugelassen. Login/logout verändern nur flüchtige Sitzungen, nicht den wiederhergestellten Fachzustand. Aktuelle externe Bestätigung wird vor jedem Browseraufruf geprüft. Keine Job-, Secret-, Konfigurations- oder Identitätsfreigabe durch die Oberfläche.

## Oberfläche ausdrücklich aktivieren

Bestehende private Serverkonfiguration um beispielsweise dieses Feld ergänzen:

```json
"browser_origin": "https://127.0.0.1:8443"
```

Das ist ein einzelnes zusätzliches Feld, keine vollständige Konfigurationsdatei. Es muss exakt dem ausdrücklich gesetzten `listen` entsprechen; Port 0 ist für die Oberfläche nicht zulässig. Ein initialisierter/migrierter `state_dir`, passende TLS-Dateien und autorisierte `clients` bzw. verwaltete Bindungen bleiben erforderlich. Ohne dieses Feld sind die Browserrouten deaktiviert. Der Entwicklungsserver bleibt auf Loopback beschränkt. Bei SSH-Weiterleitung denselben lokalen Zielport und Origin verwenden; keine TLS-Prüfung abschalten.

Danach mit dem vorhandenen nativen Server starten und `/admin/login` im Browser öffnen. Server-CA vertrauen und das eigene Clientzertifikat mit seinem privaten Schlüssel über den geschützten Betriebssystem-/Browserweg bereitstellen. Der Server lädt dabei weder eine private Client-CA noch einen CA-Entschlüsselungsschlüssel. Neue Identitäten, Zertifikatsausstellung und Rotation bleiben der vorhandene lokale Provisionierungspfad; keine irreführenden Browserbuttons für noch nicht implementierte Abläufe. Secretwerte werden niemals an diese Oberfläche ausgegeben.

Die folgenden Bilder stammen aus der echten Oberfläche mit ausschließlich synthetischen temporären Daten; es sind keine Mockups:

![Desktop: tatsächliche Entwicklungsverwaltung](images/browser-overview-desktop.png)

[Schmale Browseransicht](images/browser-overview-narrow.png).

## Verpflichtendes Offline-Ausstelleraudit

`pki-ca-init` und `pki-issue` verlangen jetzt zusätzlich `--audit-dir` mit einem bereits initialisierten privaten Schema-6-Stateverzeichnis. Empfehlung: eigener Ausstellerzustand auf dem Offline-Aussteller, getrennt vom laufenden Controller. Der exklusive Storelock verhindert parallelen Besitz durch einen Dienst. Keine automatische Initialisierung oder Migration im Signaturaufruf.

```sh
urbackupos-server state-init --dir /ABS/issuer-state
urbackupos-server pki-ca-init --audit-dir /ABS/issuer-state --recipient /ABS/issuer-key/recipient.txt --out /ABS/offline-ca
urbackupos-server pki-issue --audit-dir /ABS/issuer-state --authority /ABS/offline-ca --identity /ABS/issuer-key/identity.txt --request /ABS/incoming/request.pem --out /ABS/issued-client
urbackupos-server audit-status --dir /ABS/issuer-state
urbackupos-server audit-publish --dir /ABS/issuer-state --config /ABS/issuer-witness-client.json
```

Vor privatem Schlüsselzugriff wird `pki.ca-prepared` bzw. `pki.issue-prepared` dauerhaft bestätigt und Kapazität für den Abschluss geprüft. Nach der Operation dokumentiert `*-completed` ein akzeptiertes oder abgelehntes Ergebnis. Nur bei vollständigem Operations- und Auditabschluss wird Erfolg ausgegeben. Ein abgebrochener Prozess hinterlässt die Vorbereitung ohne erfundenen Abschluss. Ein fertiges Bundle bei fehlender Abschlussquittung bleibt ein unbekanntes Ergebnis: geschützt prüfen, nicht überschreiben oder automatisch erneut ausstellen.

`subject` enthält vorab die zufällige Vorgangs-ID, bei bestätigtem Abschluss das SHA-256-Fingerprint des tatsächlich geschriebenen öffentlichen Zertifikats. `job_id` trägt bei diesen festen PKI-Aktionsarten die Vorgangskorrelation; es autorisiert keinen Backendjob. Private Schlüssel, CSR-Subjects, Pfade, Tokens, Werte und Rohfehler kommen nicht in den Ledger. Die UI zeigt Sequenz und Vorgangs-/Auftragsreferenz getrennt. Das Ausstellerverzeichnis muss als eigene Stateinstanz mit eigener Witnesskonfiguration betrieben werden; der aktuelle Witnessdienst ist je Instanz gebunden. Controller- und Ausstellernachweise werden nicht still als derselbe Stream behandelt. Vor bestätigtem `audit-publish` ist ein lokales Ereignis noch kein unabhängiger Nachweis.

## Schema, Migration und Recovery

Schema 6 erweitert nur die feste Aktionsmenge der vorhandenen Ereignistabelle. Alte Definitionen bleiben unverändert für die strenge Prüfung. Ausdrückliche Migration 1–5→6 benötigt eine neue geprüfte native Vorherkopie außerhalb des Stateverzeichnisses. Migration 5→6 erhält Instanz, Epoche, Quittungen, Sequenzen und bestehende Bindungen. Prozessverlust vor Commit lässt Schema 5 intakt.

```sh
urbackupos-server state-migrate --dir /ABS/controller-state --backup /ABS/verified-before-schema6
```

Recoveryarchive aus Schema 4/5 werden ausschließlich in der neuen isolierten Zielkopie auf 6 übernommen und bleiben gesperrt; Originalbytes und ursprüngliche Archive bleiben erhalten. Ein älterer Witness verweigert die neuen Aktionen. Deshalb zuerst das neue Witnessprogramm bereitstellen; ohne passende dauerhafte Quittung erfolgt keine lokale Präfixlöschung. Downgrade eines inzwischen fortgeschrittenen Zustands ist kein automatischer Rückfall.

## Tatsächliche Prüfungen

Lokal Linux amd64/Go 1.27.3: `go test -count=1 ./...`, `go vet ./...`, `gofmt` und `git diff --check` bestanden. Native Raceprüfungen erfolgen zusätzlich in der Linux-/macOS-CI; lokal fehlt der C-Compiler/CGO. Windows-State-/Privatdateipfade bleiben gesperrt/übersprungen.

- RED→GREEN für Browserintegration und die Objekt-ID-Kollision im scoped Audit; zusätzliche Positiv-/Negativtests für das verpflichtende Ausstelleraudit. Der reproduzierte Berechtigungsfehler gab zuvor ein globales Loginereignis bei identischer Secret-ID frei; jetzt erben ausschließlich echte Secretaktionen die Secretberechtigung.
- Echte mTLS-Tests für Sessions, Origin/CSRF/duplizierte Formulare, Zertifikatsbindung, direkte Rollen-/Objektgrenzen, Bestätigung, idempotenten Widerruf und fortbestehende TLS-Verbindung nach Widerruf. Native JSON-Identitätsendpunkte bleiben vom Browserkontext ausgeschlossen.
- Erfolgreiche Ausstellung wird gegen tatsächliche öffentliche Zertifikatsbytes und korrelierte Ereignisse geprüft. Fehlender Auditpfad, unzureichende Abschlusskapazität und fehlerhafte Ausstellung liefern keinen Erfolg. Prozessverlust vor Ausstellerabschluss erhält die dauerhafte Vorbereitung.
- Schema-5-Migrationsprozessverlust und geprüfte unveränderte Vorherkopie; Schema-4/5-Recovery in neue Ziele ohne Änderung der Originalbytes. Neue PKI-Aktionen werden über den realen gemeinsamen Witnessstore bestätigt.
- Recoverybrowser mit echter unabhängiger Bestätigung: nur lesend, kein Domainauditwrite durch Anmeldung, laufende Sperre nach neuer externer Epoche. Bestehende vollständige State-/Vault-/Witnessregressionen erneut bestanden.
- Playwright 1.62.1/Chromium 151.0.7922.34 mit synthetischem mTLS, verifizierter Server-CA ausschließlich für den Testprozess und ohne TLS-Ausweichoption. Desktop 1440px und 390px, Tastatur/Skiplink, committed Suche/Pagination/Zurück, Empty/No-results, direkte 403, Validierungsfehler, Widerruf und Abmeldung. Keine fremden Requests. Fünf axe-core-4.10.3-Prüfungen ohne gefundene A/AA-Verletzungen; das ersetzt keinen vollständigen manuellen Accessibilityreview. Der gefundene Linkkontrast auf Fehlerflächen wurde vorher korrigiert.
- `designmd lint DESIGN.md` mit @google/design.md 0.4.0: keine Fehler/Warnungen. Strikter Premiumaudit: keine Verstöße oder ungeklärten Owner. Laufzeitfarben, globale Scrollleisten und responsive Tabellen im Browser geprüft.

Die Linux-CI führt dieselbe Browserprobe dauerhaft aus und legt bereinigte Screenshots/Resultate als `browser-administration-proof` ab. Kein Trace, Video oder Credentialexport. [Code 7be20d3](https://github.com/Skrockle/Ur-BackupOS/commit/7be20d357c4c6693ace1439560177fdf064720ec), [CI 40602445176](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40602445176): alle acht Jobs erfolgreich, einschließlich der tatsächlichen Browserprobe, Linux-/macOS-Race, Windows-Tests mit ausdrücklich übersprungenen unqualifizierten Dateipfaden, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehendem Checker-/Updater-Publisher. Die nativen lokalen Builds von `urbackupos-server` und `urbackupos-witness` melden exakt diesen Commit mit `modified=false`. Der Server/Witness gehört weiterhin nicht zum automatisch veröffentlichten Checker-/Updater-Programmsatz. Die nachfolgende Nachweispflege ändert nur Dokumentation und Agentenhinweise.

## Browserprobe wiederholen

Nur eine synthetische isolierte Fixture auswählen. `TestBrowserLiveFixture` ist im normalen Testlauf übersprungen. Der explizite Aufruf schreibt temporäre private Zertifikate/Schlüssel; das Manifest enthält ausschließlich Pfade und die Loopback-URL. Beim Ende werden die temporären Testdaten entfernt. Niemals eigene Betriebszertifikate dafür verwenden.

1. Playwright 1.62.1, Chromium und axe-core 4.10.3 als externe Entwicklungshilfen bereitstellen; keine produktive Node-Anwendung.
2. `URBACKUPOS_BROWSER_FIXTURE=/ABS/new-private-fixture.json go test ./internal/server -run '^TestBrowserLiveFixture$' -count=1 -timeout=3m` starten.
3. `NODE_EXTRA_CA_CERTS` auf den öffentlichen CA-Pfad des Manifests setzen. `NODE_PATH` muss die Playwright-/axe-core-Pakete enthalten; alternativ `URBACKUPOS_AXE` als absoluten Modulpfad setzen.
4. `node tools/browser-check.cjs /ABS/new-private-fixture.json /ABS/output-directory` ausführen. Der Runner beendet die Fixture über ihren eigenen Stopmarker; keine Tokens/Schlüssel werden ausgegeben. Details des identischen CI-Aufrufs stehen in `.github/workflows/ci.yml`.

## Offene Freigabegates

#13 bleibt offen für Infrastrukturzertifikatsbetrieb/-rotation, tatsächliche Host-/Unixrechte-/LUKS-/Datenträgertrennung, Aufbewahrung/Quotenalarme und unabhängigen Sicherheits-/Betriebsreview. Umfassende GUI-Provisionierung und weitere Produktabläufe gehören zusätzlich zu #19. Die vorhandene PKI erzeugt weiterhin nur ClientAuth-Zertifikate, keine Server-/Witness-Infrastrukturzertifikate.

Native Backends, Fencing-/Recoveryfreigabe, echte Backups und geprüfte Restores bleiben #14/#17/AP20. Die Entwicklungsoberfläche zeigt diese Grenzen ausdrücklich. `/readyz` bleibt 503, `backup_ready=false`. Keine Produktfreigabe, kein physischer Stromausfall-/Ersatzhostnachweis und keine behauptete unabhängige Hosttrennung aus Loopbacktests.
