# Gemeinsamer Inhalts- und Metadatenabgleich für lokale Restores

31. Oktober 2026, #17/#14. [Entscheidung und Sicherheitsgrenzen](../architecture/2026-10-31-restore-content-verification.md). REQ-ARCH-002, REQ-RESTORE-001/002; SEC-003/006/008/011/012/016/019/020/021. Tatsächliche gemeinsame native Adapterintegration im ausdrücklich privaten Linux/amd64-Entwicklungsprofil, keine allgemeine Produkt-/Restorejobfreigabe.

## Geändertes Verhalten

`Adapter.VerifyRestoreContents` vergleicht den tatsächlich gebundenen gesicherten Punkt mit der vom vorhandenen Prozessowner neu angelegten isolierten Zielbox. Die Methode verwendet dieselbe private Live-Execution, aktuelle Claim-/Vault-/Intent-/Zielbindung, tatsächliche Boxidentität und geschützte Start-/Prozess-/Rootbelege. Eine öffentliche Beobachtung oder frei übergebener Pfad gewährt keine Befugnis. Root- und Inhaltsphasen teilen jetzt ihren bisherigen Zulassungs-/Belegowner über `openRestoreInspection`, statt diese Regeln zweimal zu implementieren.

```mermaid
flowchart LR
    C["Eigener Go-Controller<br/>Claim, Vault, Zielprofil"] --> L["Eigener Go-Launcher<br/>isolierter Restoreprozess"]
    L --> R["Externe gepinnte Engine<br/>restic restore"]
    R --> T["Neue isolierte Zielbox"]
    C --> V["Eigener Go-Verifier<br/>Teil desselben Controllers"]
    V --> N["Externe gepinnte Engine<br/>cat tree/blob und dump"]
    N --> A["Inhalts- und Metadatenvergleich<br/>im Go-Controller"]
    T --> A
    A --> J["Privater Verifizierbeleg<br/>noch kein Jobcommit"]
```

Erwartete Metadaten stammen aus dem authentifizierten nativen Punkt: Rootnode durch `cat tree <snapshot>:<parent>`, referenzierte Bauminhalte durch `cat blob <tree-id>`. Die fixierte CLI behandelt rohe Tree-IDs nicht als `cat tree`-Argument; das wurde im echten Vorlauf erkannt und mit dem tatsächlich passenden nativen Blobzugriff korrigiert. Ein eindeutiger Baum wird nur einmal gelesen. Keine Originalquelle, Testmanifestdatei oder zweite Backupformat-/Kryptoimplementierung als Produktbeweis.

Der vollständige erwartete Katalog wird gegen das tatsächliche Zielinventar geprüft. Namen/Typen, numerischer Owner/Gruppe, Rechte, mtime und vollständige Xattrmenge müssen passen. Reguläre Hardlinks müssen ihre innerhalb der Auswahl erwartete Identität behalten; verschiedene Dateien dürfen nicht verschmelzen, unerwartete Links außerhalb der Zielbox nicht verborgen bleiben. FDbezogene Instanz-/ctime-/Metadatenprüfungen vor und nach dem Lesen erkennen Zielwechsel. ctime, ursprüngliche Inode-/Gerätenummer, Anzeigenamen und filesystemabhängige Verzeichnisgrößen sind Quell-/Stabilitätsinformationen und keine auf dem neuen Ziel gleich zu rekonstruierenden Werte.

Für Inhalte liefert derselbe gepinnte native Engineowner einen `dump --archive tar <snapshot>:<sourceRoot> /`-Datenstrom. Der Controller extrahiert nichts. Er vergleicht bestätigte Zieldeskriptoren und erwartete Daten blockweise bytegenau und bindet die bestätigten Dateidaten zusätzlich mit SHA256 in den Ergebnisbeleg. Eine einzige wiederverwendete Pufferpaarung von insgesamt 64 KiB je Stream, kein Klartextarchiv/Spool und kein Prozess pro Datei oder Datenblock. Die Puffer werden abschließend gelöscht. Native Pin-/Config-/Passwortpipe-/Wait-/Gruppenruhe- und Diagnoseprüfung bleiben bei derselben Enginepipeline. Die historische 4-MiB-Grenze begrenzter Metadatenantworten beschneidet den Inhaltsstrom nicht.

TAR liefert keine vollständige Metadatenautorität: Der native Dumper schreibt Hardlinks als reguläre Dateien, behandelt ACLs teilweise verlustbehaftet und lässt generische Attribute aus; der Go-Writer rundet bei ungesetztem Format außerdem mtime auf Sekunden und lässt atime/ctime weg. Deshalb erfolgt der exakte erforderliche Metadatenvergleich ausschließlich mit nativen Nodes und tatsächlichen Ziel-FDs. Der Parser bindet jeden effektiven Header an den Katalog, fordert jeden Eintrag genau einmal und verweigert Traversal, Extras, fehlende/duplizierte Einträge, Größenfehler und Daten nach dem nativen Abschluss. Ein funktionaler RED/GREEN-Test schließt den zunächst noch akzeptierten physischen EOF ohne die abschließenden Nullblöcke.

Eigene Reads setzen O_NOATIME. Die native Restoreprüfung kann zuvor selbst atime geändert haben; nach bestätigten Inhalten wird nur die gesicherte atime wiederhergestellt, ohne veränderte mtime/Rechte/Eigentümer still zu reparieren. Symlinks werden am gehaltenen O_PATH/nofollow-Link-FD behandelt; keine Öffnung ihres Ziels. O_PATH-Typprüfung erfolgt auch vor regulären Reads, damit unerwartete Geräte nicht als Geräte geöffnet werden. Reguläre Dateien/Verzeichnisse werden synchronisiert, Linkeltern und Ergebnisjournale ebenfalls; reale Dateisystem-/Stromausfalldauerhaftigkeit bleibt ein eigener Qualifikationspunkt.

## Laufende Befugnis, Ergebnis und Fehler

Phasenkontext ist monoton auf das private MaximumMillis-Profil und einen früheren Elternkontext begrenzt. Der vorhandene `processwatch.FeedHeartbeats` beobachtet jede Sekunde den tatsächlich aktuellen Storeclaim einschließlich ursprünglicher Startbindung und privatem Zielprofil; Frames werden intern verworfen. Kein zweiter Leasealgorithmus oder Transport, keine Leaseerneuerung durch den Verifier. Verlust bricht die Phase ab. Beide Datenpipe-Enden, nativer Producer und Beobachter werden vor Rückkehr geschlossen/gejoint; kein offener IO-Callback wird als Prozessruhe ausgegeben.

`verify-check` bindet Start-/Prozess-/Root-/Katalogdigest und vollständige Zähler dauerhaft vor Zielprüfung. `verification` enthält danach gebundenen Inhaltsdigest, Endzeit und Verifizierdauer. Zähler/Dauer müssen auch bei Wert 0 ausdrücklich vorhanden und nicht JSON-null sein; eine funktionale RED/GREEN-Regression verhindert deren anfängliche stillschweigende Ergänzung aus fehlenden Feldern. Begrenzte strikte Leser synchronisieren Journale erneut; bestehende Präfixe werden niemals überschrieben oder wiederholt. Keine Schlüssel, Attributwerte oder Dateiinhalte im Journal.

Nach Reservation führt jeder Fehler zu `ErrUncertain`/Adapterfencing. Box, Präfix und gemeinsame Claims/Locks bleiben erhalten, ohne Jobcommit oder Reparaturlöschung. Ein bestätigter Abgleichbeleg ist weiterhin keine `state.Outcome`-Autorität: dauerhafter Ergebnis-/Recoveryowner, aktuelle Inventur und atomarer Abschluss folgen im gemeinsamen Runner. Der tatsächliche Job bleibt in der positiven Probe running ohne Erfolgsreferenz. Native Locks werden im Produkt nicht nach einem fehlgeschlagenen Verifier eigenmächtig entsperrt.

## Tatsächliche Prüfungen auf Rocky10

- Echte gemeinsame Kette: Runnerbackup → aktueller Restoreclaim/Vault/Point/Zielowner → gepinnter Namespaceprozess → Rootowner → neuer vollständiger Produktabgleich. Originalquelle zuvor wegbewegt. **265 Einträge** im zusätzlichen unabhängigen Testmanifest und echte Hardlinkidentität; Rootrechte/mtime/atime/User-xattr sowie numerische UID/GID zusätzlich unabhängig am nativen gespeicherten Node nachgelesen. Eine Datei enthält den exakten synthetischen Passwortmarker als normale Backupdaten: Stream akzeptiert und verglichen, keine Geheimniswerte im Testbericht. Kein vorgezogener Jobcommit.
- Echte gleich große Inhaltsänderung bei wiederhergestelltem ursprünglichem mtime wird erkannt; ebenso fehlende/zusätzliche Dateien bei wiederhergestelltem Eltern-mtime. Kein Erfolgsbeleg, Reservation und Claim bleiben; erneuter Versuch gibt kein neues Secret aus. Vorhandener unvollständiger Inhaltsprüfpräfix wird vor Secretausgabe verweigert. Nil/fremde Live-Execution, andere Execution und wiederholter fertiger Abgleich sind keine erneute Secret-/Schreibfreigabe. Fehlender privater Supervisorbeleg sperrt auch den Inhaltsowner.
- Tatsächlicher Auftragsverlust während des gepinnten nativen Dump-Lesers: eigenen direkten Kindprozess anhand gehaltenem Binary, exaktem Dump-/Point-/Rootaufruf und publiziertem nativem Lock gefunden, mit pidfd gestoppt und Zustand T bestätigt. Gemeinsamer Storeclaim wird Unknown/reconciling; vorhandener Heartbeatowner cancelt die Lesephase ohne expliziten Testcancel. Callback/IO/Prozess gejoint, Gruppe tatsächlich ruhig, alte Claimbefugnis ungültig, kein Verifiziererfolg. Gemeinsame Ressourcen-/Energiebeobachtung behält Reconciling und Schutzlocks. Erst nach bestätigtem Wait/Gruppenende im neuen synthetischen Fixture normales stale-only unlock und vollständiges natives check --read-data; gesund. Kein Force-Unlock, kein Host-Sleep/-Poweroff und kein Fremdprozess signalisiert.
- Gezielte Unit-/FSprüfungen für verschwundene/zusätzliche Einträge, falsche Typen/Symlinks, verschmolzene Dateien, zerfallene Hardlinks und externe Links; echte Symlink-Zeitbehandlung lässt den externen synthetischen Canary vollständig unverändert. Datei-/Verzeichnisreads erhalten atime; normalisierte Hardlink-Aliase behalten denselben Stabilitätsbeleg. Native Tree-ID-Reuse/Schema-/Fehler-/Zyklusprüfung, Parser-/Journalbindung, Cancel-/Producerjoin und fehlende Prozessruhe geprüft.
- Go-Gesamttests/Vet, betroffene Racepakete und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Drei begrenzte Fuzzläufe: TAR 884, Katalog 75581, gemeinsamer Rootparser 47651 Ausführungen, jeweils rund 11 Sekunden; positive und negative Seeds, kein Vollständigkeitsbeweis. Aktueller govulncheck: 0 erreichbare bzw. importierte betroffene Pakete; ein Hinweis in einem benötigten Modul ohne aufgerufenen betroffenen Code bleibt von dieser Aussage getrennt. Keine pauschale Sicherheitsfreigabe daraus.

Die abschließende vollständige native Race-Matrix mit explizitem 15-Minuten-Budget bestand terminal in **599,065 Sekunden**, einschließlich aller bisherigen Source-/Runner-/Server-/Vault-/Gateway-/Restore-/Neustart-/Agentwatchdogproben. Die neun Managed-Restore-Fälle bestanden darin gemeinsam in **185,57 Sekunden**. Keine Produktcodeänderung nach diesem letzten Matrixlauf. Helper-/Enginepins bleiben unverändert; kein Stateschema-/Backupformatwechsel und keine neue produktive Sprache/Abhängigkeit. Crossbuilds sind keine native Windows-/macOS-Qualifikation.

Der erste Gesamtlauf erreichte nach den neun bestandenen Managed-Restore-Fällen und den vorherigen Matrixgruppen das alte globale Go-Testlimit von 10 Minuten. Der letzte bestehende Agent-Watchdogfall lief dabei erst 7 Sekunden; der Gesamttest endete terminal mit Timeout nach 600,050 s. Keine einzelnen Test-/Racefehler davor als Ursache nachgewiesen, aber auch kein bestandener Gesamtlauf behauptet. Nach tatsächlichem Prozessende wurden lebende Prozesse in den eigenen Laborverzeichnissen geprüft (keine vorhanden); keine neuen Tests allein wegen abgelaufener Beobachtung gestartet. Die vergrößerte Gesamtmatrix wird deshalb mit explizit begrenztem 15-Minuten-Testbudget geprüft.

Bei bereits korrekt eingerichteten, ausdrücklich gewählten synthetischen Laborressourcen mit allen [bisherigen Pins/Opt-in-Variablen](2026-10-29-native-restic-lab.md) und dem qualifizierten Restorelauncher läuft die vollständige Matrix mit:

```sh
go test -race ./internal/nativelab -count=1 -timeout=15m -v
```

Kein Defaultopt-in, keine Standardpfade oder neue Secretbereitstellung durch diesen Befehl. Auf Rocky10 verwenden die Raceläufe weiterhin den ausdrücklich gesetzten Zig-CC und den Racehelperdigest `8925a85de659a5cfe2d7fb236034a4101b31d89a71b0dec6fa4ccf2734f3f449`; nur ein tatsächlicher terminaler Erfolg zählt. Die alten gefilterten Einzelproben bleiben von diesem größeren Matrixbudget getrennt.

## Offene v1-Arbeit

Folgeblock: [Source-unabhängige Runtimewiederöffnung](2026-10-31-source-independent-runtime.md) beseitigt inzwischen die bisherige Bootstrapabhängigkeit von der Originalquelle. Alle neuen Managed-Restore-Proben schließen vor Quellenentzug tatsächlich Adapter und Store. Das ersetzt weiterhin weder Ergebnis-/Target-/Prozessrecovery noch einen atomaren Jobabschluss.

Shared-Runner-Restorekind, dauerhafter Backendabschluss/atomarer Jobcommit und vollständige Target-/Prozess-/Ergebnisrecovery bleiben offen; vorhandene Restorepräfixe fencen weiterhin die globale Recoverybarriere. Source-unabhängige Runtimewiederöffnung, vollständige Auswahl und öffentlicher UI-/APIablauf folgen darauf. End-to-End-Restore-RTO und Darstellung des tatsächlich qualifizierten Quellzeitpunkts sind mit diesem Abschlussowner zu verbinden; die erfasste Verifizierdauer allein ist keine vollständige Restorezeit.

Erstes Profil bleibt auf gleiche numerische Owner/Gruppe, gewöhnliche Linux-Modusbits, reguläre Dateien/Verzeichnisse/einfache Symlinks und reguläre Hardlinks, UTF-8 und begrenzte Graph-/Datenbudgets beschränkt. Sondertypen, hartverlinkte Symlinks, generische Attribute oder unqualifizierte Profile werden ausdrücklich verweigert. Vollständige Plattform-/ACL-/Fremdowner-/Byte-Namen-/Massendatenqualifikation bleibt Pflicht; keine Reduktion des v1-Ziels. Ein CLI-Prozess pro eindeutigem Baum und die bisherige Pinrevalidierung müssen für große Mengen und W/Wh bewertet werden; kein gemessener Stromsparnachweis aus dieser Probe.

Nur neue synthetische private Ressourcen auf **Rocky10**, kein Zugriff auf Produktionsdaten/Hostgeräte/Cloud. Die separate Labor-VM **192.168.1.173 bleibt ungeprüft**. Serverprofil bleibt aus. #17/#14 und alle übrigen v1-Gates einschließlich unabhängiger Sicherheits-/Betriebsabnahme offen; CI nach Push separat prüfen, keine Abrechnungsänderung.

## Bereinigte Evidenz

[Go-Gesamttests](evidence/2026-10-31-restore-verification-go.txt), [betroffene Racepakete](evidence/2026-10-31-restore-verification-race.txt), [gesamte abschließende native Race-Matrix](evidence/2026-10-31-restore-verification-full-native-race.txt), [Ausschnitt des ersten terminalen Testbudgetabbruchs](evidence/2026-10-31-restore-verification-native-timeout.txt), [TARabschluss-Regression RED](evidence/2026-10-31-restore-tar-footer-red.txt), [explizite Nullfakten-Regression RED](evidence/2026-10-31-restore-verification-zero-red.txt), [TARfuzzing](evidence/2026-10-31-restore-verification-tar-fuzz.txt), [Katalogfuzzing](evidence/2026-10-31-restore-verification-catalog-fuzz.txt), [gemeinsamer Rootparserfuzz](evidence/2026-10-31-restore-verification-root-fuzz.txt), [govulncheck](evidence/2026-10-31-restore-verification-govulncheck.txt).
