# AP05: Soll-Dateiumfang aus dem Source-Launcher für den Agentenabschluss

## Kontext und Status

- 4. Dezember 2026, Projektentwicklung (Claude, Auftrag Justus); **vorläufig entschieden**: Justus hat am 4. Dezember 2026 Option 4 gewählt. Umsetzung in Schritten; die Quarantäne bleibt bis zum vollständigen Nachweis. [AP05/#52](https://github.com/Skrockle/Ur-BackupOS/issues/52); REQ-CLIENT-001/002, REQ-JOB-001, REQ-DATA-001; SEC-006/008/011/012/017/018.
- Problem: Die [Completion-Quarantäne](2026-11-24-agent-completion-containment.md) sperrt den automatischen Agentenabschluss, bis ein unabhängiger Beleg für den erwarteten Dateiumfang vorliegt. Der [Soll/Ist-Abgleich](2026-12-01-agent-independent-selection-proof.md) existiert als lesender Baustein (`VerifySelection`), aber ohne Produktionslieferanten für das Soll. Seit der [Grant-Entscheidung](2026-12-04-agent-dispatch-grant.md) kann ein Agentenlauf unter dem Dispatch-Owner starten; ohne diesen Lieferanten kann er nicht committen.
- Bekanntes Loch: Ein nativer Teilsnapshot mit korrekten Execution-Tags und Agentenmeldung `ended` ist heute nicht von einem vollständigen Lauf unterscheidbar ([Nachweis fehlende Rechte](../development/2026-12-02-agent-missing-rights.md): die Engine erzeugte trotz unlesbarer Datei einen Punkt).

## Optionen

1. **Quarantäne behalten, Vollständigkeit nur über regelmäßige Prüf-Restores** — sicher, aber Agentenläufe bleiben dauerhaft ohne Commit; AP05 wäre nicht abnehmbar.
2. **Commit nur aus `ended` plus nativer Snapshotprüfung** — verworfen im Containment vom 24. November: unvollständige Bäume würden Erfolg.
3. **Soll aus dem Agentenprozess** — verworfen am 1. Dezember: gemeinsame Herkunft mit dem geprüften Lauf.
4. **Soll vom gepinnten Source-Launcher (empfohlen).** Der Launcher ist bereits ein eigener, per SHA-256 gepinnter Prozess mit fester Descriptorrolle auf der gehaltenen Quellwurzel. Er erzeugt vor dem Start der Engine aus genau dieser Wurzel ein Manifest und legt es als eigenen, an die Execution gebundenen Manifestsnapshot im selben nativen Repository ab. Der Server-Completion-Owner liest Manifest und Datensnapshot nativ und vergleicht exakt.

## Vorgeschlagene Ausgestaltung von Option 4

- **Erzeugung:** Der Launcher durchläuft die gehaltene Wurzel (dieselbe FD-gebundene Sicht, die er an die Engine übergibt; keine zweite Pfadauflösung) und schreibt kanonische Einträge: relativer Pfad, Typ, Größe regulärer Dateien, Linktext. Kein Inhaltshash im Standardprofil, damit die Quelle nicht doppelt gelesen wird; der vorhandene Format-1-Abgleich mit SHA-256 bleibt für Laborprofile.
- **Ablage:** Das Manifest geht als eigener nativer Snapshot über `--stdin` in dasselbe Repository, mit den bestehenden vier Execution-Tags und einem festen Zusatztag für die Rolle „manifest“. Damit gibt es keine neue Netzwerkfläche und keine Größengrenze aus einem JSON-Endpunkt; große Quellen werden gestreamt.
- **Reihenfolge:** Manifest zuerst, dann Datenbackup. Fehlt der Manifestsnapshot oder ist er unlesbar, wird gefencet.
- **Abgleich:** Der Completion-Owner liest beide Snapshots über den vorhandenen Baumparser und vergleicht Pfadmenge, Typ, Größe und Linktext exakt (keine Teilmenge). Zusätzlich gelten weiter `ended`, Claim/Epoche, native Locks und Identitätsprüfung in derselben Resolve-Transaktion.
- **Live-Dateien:** Ändert sich die Quelle zwischen Manifest und Backup, scheitert der Abgleich und der Lauf bleibt gefencet (fail-closed). Ohne qualifiziertes Konsistenzprofil (Dateisystemsnapshot) können aktiv beschriebene Quellen dadurch dauerhaft scheitern. Das ist offen zu entscheiden (siehe Restrisiken).
- **Quarantäne:** Wird erst aufgehoben, wenn Erzeugung, Ablage, Abgleich und der native Lauf auf der Labor-VM belegt sind.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Vollständigkeit der Sicherung, Job-/Punktzustand, Repository, Quellmetadaten (Pfadnamen landen im verschlüsselten Repository, nicht im Controllerstate oder in Logs).
2. **Vertrauensgrenzen:** Agentenmeldungen bleiben unvertrauenswürdig. Das Manifest stammt aus einem getrennten, gepinnten Prozess, ist aber auf demselben Host. Es schützt gegen stille Fehler (Lesefehler, Abbrüche, fehlende Rechte, Enginefehler), nicht gegen einen kompromittierten Client, der Launcher-Pin und Manifest gemeinsam fälschen kann. Diese Grenze gilt bereits für den Agentenvertrag.
3. **Angreifer/Fehler:** Teilsnapshot (fehlende Datei, unlesbares Verzeichnis), abgebrochene Engine, fehlender Manifestsnapshot, doppelter Manifestsnapshot, Fremdtags und veränderte Quelle führen zu Fencing, nie zu Erfolg.
4. **Rechte und Secrets:** Keine neuen Rechte. Der Launcher nutzt die bestehende Secretpipe für den zusätzlichen nativen Aufruf; der Server liest mit dem gemeinsamen Vault wie beim bestehenden Abgleich.
5. **Datenerhalt:** Ein zusätzlicher kleiner Snapshot pro Lauf. Retention muss Manifest- und Datensnapshot gemeinsam behandeln (offen, AP07-Vertrag prüfen).
6. **Wiederherstellung:** Unberührt; der Manifestsnapshot ist kein Restoreziel. Produkt-Restore filtert ihn aus.
7. **Gegenmaßnahmen und Alternativen:** Positives, unabhängig erzeugtes Soll statt Schluss aus Schweigen; Ablage im Repository statt neuer Endpunkt. Verworfen: Soll aus dem Agenten, Teilmengenvergleich, Inhaltshash als Pflicht (doppelte Quell-IO).
8. **Restrisiken und offene Fragen:** (a) kompromittierter Client (bestehende Grenze); (b) Live-Quellen ohne Konsistenzprofil scheitern fail-closed, bis ein Dateisystemsnapshot-Profil qualifiziert ist; (c) Speicher- und Zeitbedarf des Baumvergleichs für große Quellen muss gemessen werden; (d) Retention-Kopplung beider Snapshots.

## Umsetzungsstand

- **Schritt 1 (4. Dezember 2026):** Format 2 und Abgleich als Baustein. `internal/sourcemanifest`: `Build` über ein `fs.FS` ohne Linkverfolgung (z. B. `os.Root.FS()` der gehaltenen Wurzel), Sonderdateien abgelehnt; kanonisches Zeilenformat mit `Write`/`Read` (strikte Felder, sortierte eindeutige Pfade, deklarierte Anzahl, explizite Elternverzeichnisse); `Compare` exakt. `internal/restic`: `AgentCompletion.VerifyManifest` projiziert den authentifizierten nativen Katalog des verifizierten Datenpunkts und vergleicht; Bindungsfehler werden vor Vault-/Enginezugriff abgelehnt. Kein Aufrufer im Produkt, keine Änderung an der Quarantäne.
- **Schritt 2a (4. Dezember 2026):** `sourcemanifest.BuildSelection` bildet die Profilauswahl exakt nach: gewählte Pfade samt Teilbaum und Elternverzeichnissen, abzüglich literal ausgeschlossener Teilbäume. Fehlender oder ausgeschlossener gewählter Pfad und Sonderdateien liefern kein Manifest.
- **Befund für Schritt 2b:** Der Launcher verlangt `/dev/null` auf FD 0, `restic --stdin` scheidet damit aus. Geplant ist stattdessen ein eigener Launcher-Modus, dessen Worker das Manifest aus der gehaltenen Wurzel (FD 6) in eine private Datei im Laufzeitverzeichnis (FD 8) schreibt und danach den gepinnten restic-Aufruf `backup` nur für diese Datei mit Rollentag ausführt. Der Agent startet den Launcher dafür vor dem Datenlauf ein zweites Mal und schreibt dasselbe einmal zugestellte Passwort in eine zweite Secretpipe. Der Completion-Owner erkennt den Manifestsnapshot ausschließlich an den Execution-Tags plus Rollentag.
- **Schritt 2b (4. Dezember 2026):** Launcher-Modus `manifest` mit eigenem Worker `--manifest-worker` über dieselben FD-Rollen, Pins, Startfrist und denselben Watchdog. Der Plan trägt dafür zusätzlich `native_repository_id`; ohne Instanz und native Repository-ID lehnen Supervisor und Worker ab. Der Worker öffnet die gehaltene Wurzel (FD 6, Identität gegen FD 6 geprüft), baut das Manifest mit `BuildSelection` aus Profilpfaden und literalen Ausschlüssen, schreibt es exklusiv (`O_EXCL`, 0600, fsync) als `source-manifest-<execution>` in die Laufzeitwurzel (FD 8) und führt danach den gepinnten restic-Aufruf nur für diese Datei aus, mit den vier Execution-Tags plus `ubos-role:manifest`. Restic legt eine einzeln gesicherte Datei als einzigen Wurzelknoten ab (`/source-manifest-<execution>`). Der Supervisor verweigert, wenn unter dem Namen schon etwas liegt, und entfernt die Datei nach Ende der eigenen Prozessgruppe. Der Agent (`agentrun.Config.Manifest`) startet den Launcher zuerst im Manifestmodus mit einer Kopie des einmal zugestellten Passworts in einer eigenen Pipe und erst nach Exit 0 den Datenlauf; scheitert der Manifestlauf, startet kein Datenlauf und der Agent meldet `failed`. Der Schalter ist ein ausdrückliches Opt-in ohne Produktkonfiguration: Der heutige Serverparser (`parseSnapshots`) verlangt genau vier Tags und würde jede Inventur mit einem Manifestsnapshot ablehnen. [Nativer Nachweis](../development/2026-12-04-agent-launcher-manifest-native.md).
- **Schritt 3 (offen):** Snapshotinventur um genau einen Manifestsnapshot je Execution erweitern (Rollentag, ein Pfad, ein Wurzelknoten; doppelt, fremd oder fehlend fencet), Manifest im Completion-Owner lesen und mit `VerifyManifest` abgleichen, Admission in der Resolve-Transaktion, Produkt-Restore filtert Manifestsnapshots aus, Retention koppelt beide Snapshots, Opt-in in der Agentenkonfiguration, nativer VM-Lauf, separate Entscheidung zur Quarantäne.

## Nachweis und Freigabe (geplant)

- RED zuerst: Teilsnapshot mit `ended` und korrekten Tags darf heute nicht committen und muss mit Manifest fencen; vollständiger Lauf committet.
- Negativfälle: fehlender, doppelter oder fremder Manifestsnapshot, geänderte Quelle zwischen Manifest und Backup, unlesbare Datei, Abbruch nach dem Manifest.
- Nativer Lauf auf der Labor-VM mit Agent unter dem Dispatch-Owner: Grant, Manifest, Backup, Commit, Produkt-Restore.
- Erst danach separate Entscheidung zur Aufhebung der Quarantäne.
