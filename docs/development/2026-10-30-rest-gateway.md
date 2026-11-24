# Nativer REST-Zugang und aktualisierte Enginebuilds

30. Oktober 2026, AP04/#14 und AP03/#13. Tatsächliche lokale Nachweise auf Rocky10 (192.168.1.119). Weiterhin keine Labor-VM-Abnahme für 192.168.1.173 und keine v1-Freigabe.

## Eigene und externe Komponenten

Eigener gemeinsamer Go-Code: `internal/restgateway`, gemeinsame Rollen-/Scopeentscheidung `access.NativeRepository`, bestehende Zertifikatsprüfung, Store/Vault/Runner und native Ergebnisbelege. Extern: unveränderte Enginequellen restic 0.19.1 und rest-server 0.14.0; aktualisierte Go-/Modulbuilds im [fixierten Lieferprofil](../../deploy/backends/README.md). Keine eigene REST-Speicherengine, Verschlüsselung oder Deduplizierung.

Der Gateway ist eine interne Komponente **nach** der gemeinsamen aktuellen Principalprüfung, keine zweite Anmeldung. Erste isolierte mTLS-Probe nutzt dieselbe signierte Zertifikatsprofil- und Scopeprüfung. Sie ersetzt noch nicht die dauerhafte Registrierung/Widerrufsverwaltung des produktiven HTTPS-Einstiegs. `ServeAgent` darf ausschließlich vom authentifizierten Owner mit frisch geprüftem Principal aufgerufen werden. Noch keine neue öffentliche Serverkonfiguration und keine `backup_ready`-Freigabe.

## Schutzgrenzen und echte Probe

Nur feste Repositorybindungen, nativer Namespace `/s-<source>/r-<repository>/`, genau eine Agentenquelle/-repository und erlaubte native Objekt-/Methodenformen. Namespacepräfixe verhindern Verwechslung gültiger Anwendungs-IDs wie `data` oder `config` mit nativen Objekttypen. Clientheader werden entfernt; der Gateway bestimmt den nativen Benutzernamen neu. Kein freies Ziel, keine Transportpasswörter, keine Agentenanlage von Repository/config/keys und kein DELETE außer nativen Locks. Privat geprüfter Unix-Socket, Prüfung seiner ursprünglichen Dateidentität auch vor gepoolten Requests, maximal 16 Requests, 64 MiB je Objekt/Antwort und fünf Minuten je Request. Close und Elterncancel beenden aktive Proxyanfragen. Native Fehlermeldungen werden nicht roh geloggt.

Native rest-server zusätzlich mit `--private-repos`, `--append-only`, aktiver Uploadintegritätsprüfung und Quote. Diese Eigenschaften werden im isolierten nativen Test real aktiviert; ein Socket allein beweist keine korrekte Fremdprozesskonfiguration. Der spätere produktive Prozessowner muss sie selbst festlegen und prüfen. Wartung und Löschen bleiben ausschließlich getrennte serverseitige Pfade.

Echter Netztest: 262 Dateien / 264 Manifesteinträge / 40257114 logische Bytes über restic → mTLS → Gateway → Unix-Socket → rest-server. Originalquelle umbenannt, vollständiger Restore allein über denselben geprüften TLS-Pfad; SHA256, Größe, Typ, Rechte, mtime, user-xattr, Hardlinks und Symlinks identisch. Kein Hook oder Inhalt ausgeführt. Secret/privater TLS-Schlüssel nur als generierte Speicher-/Pipedaten, keine URL-/Argument-/Environmentsecrets. TLS-CA ist ein separat übergebener öffentlicher Testanker; keine abgeschaltete Verifikation.

Negativnachweise: fremdes Repository, gefälschter Sourceheader, Snapshot-/Data-/Index-/Keylöschung, fehlendes/ungebundenes Clientzertifikat, erneute Anfrage auf bestehender Verbindung nach Testwiderruf. Native unabhängige Gegenprobe direkt am privaten Socket: Snapshotlöschung 403, fremder Benutzerpfad 401. Erneutes POST eines bestehenden Snapshots 403. Upload über die 20-MiB-Testquote 507. Native Backup-/Restorelocks danach leer. Unerwartet beendeter Empfangsprozess führt zu 502/503, gesunder Originalbestand besteht weiterhin `check --read-data`. HTTP-Upload bestätigt keinen Backupjob; die bestehenden geschützten Abschlussbelege bleiben erforderlich.

Gemeinsame lokale Tests ergänzen Traversal/Kodierung/Query-/Unterrepository-/Methodenangriffe, fremde Rollen, Headerunterdrückung, übergroße Requests/Antworten, Redirects, Cancel, maximal 16 parallele Anfragen, Close und ersetzten Socket trotz vorhandenem Connectionpool.

## Lieferkettenkorrektur

Der nachstehende Abschnitt beschreibt den Stand vom 30. Oktober 2026. Der damalige Empfängerdigest wurde im Lieferprofil ersetzt. Zum Abgleich des Laufzeitpins und den VM-Nachweisen siehe [REST-Zielstörungen vom 24. November](2026-11-24-ap04-rest-target-failures.md).

Herstellerarchive und Quellen wurden vor Ausführung anhand der signierten SHA256SUMS und des bereits geprüften Release-Schlüssels verifiziert. Die aktuelle Binärprüfung mit govulncheck 1.9.0 meldete beim ursprünglichen rest-server 82 und bei restic 37 Symbolbefunde in älteren Compiler-/Modulständen. Diese Zahl ist keine Behauptung, dass alle Befunde im verwendeten Profil von außen erreichbar wären. Die Builds wurden trotzdem vor weiterer Qualifikation erneuert.

Neue Profile: restic `0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e`, rest-server `a6f15013b142666ca3d046b8d862b00a9651c3683900a54654633a56ecca6aff`, jeweils Linux/amd64 mit Go 1.27.3 und fixierten alternativen Modul-/Sumdateien. Keine Änderungen an Enginequellen oder Repositoryformaten. Zweite Builds mit diesen getrennten Profilen ergeben dieselben Binärdigests. Aktueller Produktadapter und Opt-in-Labor akzeptieren jetzt ausschließlich den neuen restic-Digest; der Netztest den neuen rest-server-Digest. Ein bestehendes Journal mit altem Enginepin wird nicht still migriert.

Beide neuen Binärscans und Scan der eigenen Go-Codebasis: keine bekannten betroffenen Symbole gefunden. Ein auf Modulebene erfasster, nicht aufgerufener Befund bleibt ausdrücklich im Scanbericht sichtbar. Keine allgemeine Sicherheits-/Betriebsfreigabe daraus. [Scanausgaben](evidence/2026-10-30-backend-vulnerability-scans.txt), [vollständiges Manifest](../../deploy/backends/profiles.json).

Upstreamtests mit geändertem Modulprofil: alle rest-server-Pakete bestanden. Bei restic REST-Backend und Repository bestanden; cmd/restic bestand mit genau den beiden nicht ausführbaren FUSE-Tests `TestMount` und `TestMountSameTimestamps` ausgenommen. Der erste ungekürzte cmd-Lauf scheiterte ausschließlich an diesen beiden Tests wegen fehlendem `fusermount`. Keine Hostinstallation oder Mountfreigabe daraus abgeleitet. Die übrigen cmd-Backup-/Restoretests liefen anschließend erfolgreich (7,235 s).

## Reproduktion und Grenzen

```bash
URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/privater/pfad/restic-ubos.1 \
URBACKUPOS_NATIVE_REST_SERVER_BIN=/absoluter/privater/pfad/rest-server-ubos.1 \
URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborparent \
go test ./internal/nativelab -run '^TestNativeRESTGateway' -v -count=1 -timeout=3m
```

Alle drei Opt-ins und exakt fixierte Binärdigests erforderlich. Normale Tests starten keinen nativen Dienst. Kein dauerhafter Hostdienst und keine Produktionsdaten. Der Dienst und alle generierten Testartefakte gehören ausschließlich zum neuen isolierten Testverzeichnis und werden beendet/entfernt.

Vollständige eigene Race-Gesamtmatrix mit beiden aktualisierten Engines bestanden: native Gruppe 113,414 s; State 51,873 s. Nach Präzisierung des nativen Namensraums zusätzlich Gateway-/Scope-Race und tatsächlicher Netztest erneut geprüft. Vet/Format und Windows/amd64-/macOS/arm64-Cross-Builds geprüft; keine native Plattformfreigabe aus Cross-Builds. [Paketresultate und Folgeprobe](evidence/2026-10-30-rebuilt-engines-race.txt).

Offen: Anschluss an dauerhafte HTTPS-Identität und reale Jobsteuerung, begrenzte Zertifikats-/Secretübergabe an Agenten, nutzbare Restorebedienung, produktive Unix-/Hosttrennung und native Empfangsprozessverwaltung, Mount-/Volumeidentität, volle physische Medien, echte Verbindungs-/Stromausfälle, Plattform-/VM-/Sicherheits-/Dauerbetriebsmatrix. GitHub Actions bleibt bis zu einem tatsächlich gestarteten erfolgreichen Lauf wegen des dokumentierten Konto-/Ausgabenlimitfehlers ungeprüft. Pakete #13/#14/#17 bleiben offen.
