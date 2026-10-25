# M0a Safety Models Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Sichere, plattformunabhängige Modelle und ein ausschließlich lesendes Prüfwerkzeug für den ersten Machbarkeitsabschnitt implementieren.

**Architecture:** Ein Go-Modul ohne externe Abhängigkeiten enthält drei getrennte Domänenpakete. Eine kleine CLI liest explizite JSON-Dateien und erzeugt Vorschauen; sie besitzt keine Systemexecutor-, Netzwerk-, Formatierungs- oder Löschfunktion.

**Tech Stack:** Go ab 1.26, Standardbibliothek, native Go-Tests, Cross-Compilation ohne CGo. Aktuelle lokale Werkzeugkette wird aus offiziellen Metadaten bestimmt und vor Ausführung per SHA-256 geprüft.

**Spec:** [Technisches Gesamtkonzept](../specs/2026-10-25-ur-backupos-technical-concept.md), Abschnitte 4, 6, 7.1, 9 und 16. Der spätere Mac-Client ist eine verbindliche Nutzerergänzung, keine Erweiterung nach Belieben.

## Global Constraints

- Rocky-Host und Clientplattformen sind unterschiedliche Verträge; `darwin/arm64` und `darwin/amd64` sind bekannte spätere Clientziele.
- Eine bekannte Plattform oder erfolgreiche Übersetzung gibt noch keinen Backupclient frei.
- Verschlüsselter Transport, verschlüsselter Inhalt, Deduplizierung und Kompression bleiben Voraussetzungen eines freigegebenen Backupjobs.
- Jede RAID6-Gruppe benötigt mindestens vier verschiedene physische Laufwerke und verträgt zwei ihrer Mitgliedsausfälle.
- Ein Archivpunkt benötigt die gesamte bestätigte Abhängigkeitshülle, nicht nur sein jüngstes Inkrement.
- Nur Modelle und lesende CLI; keine echten Gerätezugriffe und keine Backup-/Restoreerfolge vortäuschen.
- Keine externen Go-Abhängigkeiten und keine Installation einer Linux-VM auf dem Mac.
- Nach unabhängigem Review: Kapazitätsvorschau auf 128 physische Laufwerke und 256 Byte je Identität begrenzen; das ist eine explizite M0a-Grenze, keine stillschweigende unbeschränkte Skalierungszusage.
- Der Ordner besitzt noch kein Git-Repository. Keine Worktrees oder Commits behaupten; Ausführung im vorhandenen Ordner mit persistentem Fortschrittsprotokoll.

## Review Focus

1. Zwei unterschiedliche Gerätebezeichnungen mit derselben physischen Identität müssen abgelehnt werden; sonst wird Redundanz vorgetäuscht. Task 2 testet Aliase.
2. Unvollständige oder zyklische Abhängigkeiten dürfen kein scheinbar eigenständiges Archiv ergeben. Task 3 testet fehlende Basen, unbestätigte Punkte und Zyklen.
3. Ein Mac mit selbst gemeldeten Fähigkeiten darf ohne serverseitige Freigabe keinen Backupjob erhalten. Task 1 trennt Report und Qualification.
4. Große Bytewerte dürfen bei Kapazitätsaddition nicht überlaufen und eine kleine scheinbar sichere Planung ergeben. Task 2 testet Überlauf.
5. Unbekannte JSON-Felder, Restdaten oder übergroße Eingaben müssen Fehler statt einer still veränderten Vorschau ergeben. Task 4 prüft diese Grenzen.

## Dateistruktur und Grenzen

- `go.mod`: Modul `ur-backupos`, Go-Version ohne Toolchain-Autodownload.
- `internal/clients/capabilities.go`: Clientbericht und serverseitige Backupfreigabe.
- `internal/storage/planner.go`: deterministische Kapazitätsstufen über nutzbare Laufwerksbereiche.
- `internal/archives/closure.go`: topologisch geordnete vollständige Abhängigkeitshülle.
- `internal/cli/run.go`: JSON-Eingaben und Exitcodes, ohne Systemmutationen.
- `internal/cli/json_fields.go`: doppelte oder nicht kanonische JSON-Felder vor der Modellprüfung abweisen.
- `cmd/urbackupos-check/main.go`: schmaler CLI-Einstieg.
- Entsprechende `*_test.go`, `testdata/`, `README.md`, `.gitignore`: Verhaltenstests, nachvollziehbare Beispiele und lokale Nutzung.

## Task 1: Plattformunabhängige Backupfreigabe

**Files:** Create `go.mod`, `internal/clients/capabilities.go`, `internal/clients/capabilities_test.go`.

**Interfaces:** Produces `clients.Report{ProtocolVersion int, OS string, Arch string, Capabilities []string}`, `clients.Qualification{Approved bool, Required []string}` und `clients.CheckBackup(Report, Qualification) error`.

`Qualification` kommt aus der serverseitig getesteten Release-/Plattformmatrix, nicht aus dem Agentenbericht. Protokollversion 1. Bekannte Kombinationen: linux/amd64, windows/amd64, darwin/amd64 und darwin/arm64. Pflichtfähigkeiten: `encrypted_transport`, `encrypted_content`, `deduplication`, `compression`; weitere angeforderte Fähigkeiten werden zusätzlich geprüft. Eine unbekannte angeforderte Fähigkeit ist ein Fehler, unbekannte gemeldete Fähigkeiten gewähren keine Rechte.

- [x] Tests zuerst schreiben: beide Mac-Architekturen mit vollständigem Bericht, aber fehlender serverseitiger Freigabe werden abgewiesen; nach simulierter Freigabe und erfüllter Policy zulässig. Fehlende Pflichtverschlüsselung, fehlende ausgewählte Quellenberechtigung, falsches Protokoll, unbekanntes OS/Arch und unbekannte Pflichtfähigkeit werden abgelehnt.
- [x] Den benannten Pakettest ausführen und RED wegen noch fehlender Implementierung beobachten.
- [x] Nur Typen, Validierung und `CheckBackup` implementieren; keine echten Plattformfähigkeiten erfinden.
- [x] `go test ./internal/clients` ausführen. Expected: alle Verhaltensfälle PASS. Ergebnis im Fortschrittsprotokoll festhalten.

## Task 2: Kapazitätsstufen mit echten Fehlerdomänen

**Files:** Create `internal/storage/planner.go`, `internal/storage/planner_test.go`.

**Interfaces:** Produces `storage.Disk{ID string, PhysicalID string, UsableBytes uint64}`, `storage.Group{MemberIDs []string, OffsetBytes uint64, MemberBytes uint64, UsableBytes uint64}`, `storage.ReservedExtent{DiskID string, OffsetBytes uint64, Bytes uint64}`, `storage.Plan{Groups []Group, Reserved []ReservedExtent, RawBytes uint64, UsableBytes uint64, ParityBytes uint64, ReservedBytes uint64}` und `storage.BuildPlan([]Disk) (Plan, error)`.

`UsableBytes` bezeichnet bereits von einem späteren Inventar um Header/Alignment bereinigte nutzbare Bereiche. M0a liest keine Gerätedaten. Nach ID sortieren, eindeutige Größenstufen bilden, je Stufe alle noch ausreichend großen physischen Laufwerke einmal verwenden. Ab vier Mitgliedern RAID6 berechnen, kleinere Restgruppen reservieren. Gesamtüberlauf, leere/mehrfach vergebene IDs, Aliase auf dasselbe physische Laufwerk und Größe 0 ablehnen. Mindestens vier Laufwerke für einen initialen Pool verlangen.

- [x] Tests zuerst schreiben: 8 × 4 TiB → 24 TiB nutzbar, 8 TiB Parität; 4/4/8/8/8/8 TiB → zwei Gruppen und 24 TiB nutzbar; 4/4/4/8 TiB → 8 TiB nutzbar und 4 TiB reserviert. Mitglieder und Stufengrenzen anhand handgerechneter Fixtures prüfen.
- [x] Aliase, doppelte IDs, zu wenige Laufwerke, Nullgrößen und uint64-Überlauf testen; Eingabereihenfolge darf den Plan nicht verändern. Für jede Gruppe physische Eindeutigkeit und jeden Zwei-Platten-Ausfall prüfen.
- [x] `go test ./internal/storage` ausführen. Expected: RED wegen fehlender Implementierung.
- [x] `BuildPlan` ohne Shell-/Gerätezugriff implementieren.
- [x] `go test ./internal/storage` ausführen. Expected: PASS; handgerechnete Bytewerte und Fehlerfälle stimmen.

## Task 3: Unabhängige Archivpunkte

**Files:** Create `internal/archives/closure.go`, `internal/archives/closure_test.go`.

**Interfaces:** Produces `archives.Point{ID string, Committed bool, DependsOn []string}` und `archives.Closure([]Point, []string) ([]string, error)`.

Die Ausgabe enthält einmalig alle benötigten IDs, Eltern vor Kindern, deterministisch bei gleicher Eingabe unabhängig von Katalog-/Abhängigkeitsreihenfolge. Doppelte Katalogidentitäten sind ungültig. Nur ausgewählte Punkte und deren Vorfahren müssen vollständig/committed sein; unbeteiligte fehlgeschlagene Jobs blockieren ein anderes gültiges Archiv nicht.

- [x] Tests zuerst schreiben: Ziel benötigt Basis und zwei Logs; geteilte Basen erscheinen einmal; fehlende Basis, unbestätigter Elternpunkt, Selbst-/Mehrknotenzirkeln und leere Auswahl werden abgewiesen. Ein unbeteiligter kaputter Punkt wird nicht aufgenommen.
- [x] `go test ./internal/archives` ausführen. Expected: RED wegen fehlender Implementierung.
- [x] `Closure` mit besuchsmarkierter Graphdurchquerung und sortierter Verarbeitung implementieren; bei Fehler keine unvollständige Erfolgsausgabe zurückgeben.
- [x] `go test ./internal/archives` ausführen. Expected: PASS.

## Task 4: Schreibfreies Prüfwerkzeug und Gesamtnachweis

**Files:** Create `internal/cli/run.go`, `internal/cli/json_fields.go`, `internal/cli/run_test.go`, `internal/cli/run_unix_test.go`, `cmd/urbackupos-check/main.go`, drei JSON-Beispiele in `testdata/`, `.gitignore`, `README.md`.

**Interfaces:** Consumes die Interfaces der Tasks 1–3. Produces `cli.Run(args []string, stdout, stderr io.Writer) int` für `storage-plan <json>`, `archive-closure <json>` und `client-check <json>`.

Eine JSON-Datei bis maximal 1 MiB wird mit unbekannten/doppelten Feldern, nicht kanonischen Feldnamen und nachfolgenden JSON-Werten als Fehler gelesen. Feldnamen sind exakt `lower_snake_case`. Nicht reguläre Eingaben werden vor Öffnen und nochmals am offenen Handle geprüft; maximale JSON-Verschachtelung 64. Exitcode 0 nur bei gültigem Ergebnis, Exitcode 1 für fachlich ungültige Eingabe/Dateifehler, Exitcode 2 für falsche CLI-Verwendung. Ergebnisse ausschließlich als JSON auf stdout; Diagnosen auf stderr. Clientinput: `{report, qualification}`; Speicherinput: `{disks}`; Archivinput: `{points, requested}`. Das Tool installiert keine Dienste und führt keine Vorschau aus.

- [x] CLI-Tests zuerst schreiben: die drei echten Modelle an temporären Dateien aufrufen, JSON-Ausgabe prüfen; fehlende Datei, falscher Befehl, unbekannte Felder, doppelte JSON-Werte und übergroße Eingabe ablehnen.
- [x] `go test ./internal/cli` ausführen. Expected: RED wegen fehlender Implementierung.
- [x] CLI und Einstieg implementieren, Beispiele und Nutzung dokumentieren; unfreigegebener Mac wird als absichtlich blockiertes Beispiel erklärt.
- [x] `go test ./...` und `go vet ./...` ausführen. Expected: PASS; keine externen Dienste erforderlich.
- [x] CLI mit Speicher-/Archivbeispiel ausführen; handgerechnetes Ergebnis und Abhängigkeitshülle prüfen. Macbeispiel muss mit Exitcode 1 abgelehnt werden, solange die Clientfreigabe fehlt.
- [x] Mit `CGO_ENABLED=0` für linux/amd64, windows/amd64, darwin/arm64 und darwin/amd64 bauen. Expected: Build erfolgreich; fremde Binärdateien werden nicht als Laufzeittests ausgegeben.
- [x] Ganze M0a-Änderung unabhängig prüfen lassen, wesentliche Befunde mit RED→GREEN beheben und Fortschritt/Restgrenzen festhalten.

## Ausführungsmodus und Abgrenzung

Die Nutzerfreigabe „mach weiter“ wird als Auftrag zur lokalen Ausführung verstanden. Implementierung erfolgt inline; keine erneute Methodenabfrage. Weil noch kein Git-Repository existiert, ersetzen ein Dateimanifest und ein dauerhaftes Fortschrittsprotokoll die Git-abhängigen Skill-Hilfsskripte. Es wird nichts veröffentlicht und keine fremde Maschine verändert.

Das Ergebnis schließt ausschließlich M0a ab. Go-Modelle und Cross-Compilation beweisen weder Mac-Datensicherung noch Rocky/PBS-Containerbetrieb, Verschlüsselungsimplementierung, echte USB-/S3-Kopien oder Gerätefehlertoleranz im laufenden Betrieb. Diese Nachweise bleiben ausdrücklich den folgenden Teilplänen zugeordnet.
