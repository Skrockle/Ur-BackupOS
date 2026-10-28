# AP18: zeitplanabhängiger Stromsparbetrieb

28. Oktober 2026, [Arbeitspaket #28](https://github.com/Skrockle/Ur-BackupOS/issues/28). Nutzerpriorität für v1, [Architektur-/Sicherheitsentscheidung und Teilplan](../architecture/2026-10-28-energy-policy.md). REQ-POWER-001–005, REQ-PERF-002, REQ-SELF-001, REQ-MON-004, SEC-002/009/012/019/020/023.

## Ziel und bereits implementierter Abschnitt

Der Server soll zwischen Arbeitsfenstern automatisch schlafen oder geordnet ausschalten können. Geplante Jobs dürfen selbstverständlich weiter existieren: entscheidend ist, ob bis zur nächsten notwendigen Arbeit genug Zeit einschließlich Aufwecken und Wiederanlauf bleibt. „Keine laufenden Jobs“ allein genügt nicht. Elektrischen Verbrauch am gesamten System messen, einschließlich Laufwerken, HBA/NIC, Boot/Wake und externer Wakekomponente; CPU-/RAM-Zahlen ergeben keine Wattmessung.

Implementiert ist der gemeinsame Go-Planer mit lesender Stateprojektion und nativer CLI-Vorschau. Es gibt noch keinen Hostschaltaufruf, keine Aktivierung der Profile und keine Hardwarefreigabe. Die Entwicklungs-VM bleibt aktiv. Kein Suspend-/Shutdown-/RTC-/systemd-Aufruf wird installiert oder ausgeführt.

Die lesende Projektion übernimmt in einer Transaktion tatsächliche Warteschlangen, laufende/unklare/fehlgeschlagene Ausführungen, Ressourcensperren, Recoveryquarantäne, lokale/externe Auditgrenzen und Tagespläne. Fällige Nachholtage verwenden exakt dieselbe Berechnung wie der bestehende Scheduler, einschließlich DST und Tageswasserzeichen. Die Vorschau erzeugt keine Jobs und verbraucht keine Planungstage. Eine unregistrierte/unbestätigte Auditsicherung blockiert.

Schlafkandidaten erfordern zusätzlich frische vertrauenswürdige Hostbelege: passend qualifizierter Wakezustand, synchronisierte Uhr, vollständig ruhige Backends, sicherer Pool, aktuelle bestätigte unabhängige Zustandskopie, externe Wake-/Rettungsbereitschaft, keine Inhibitoren und ausreichend langer Leerlauf. Ausschalten braucht zusätzlich den unbeaufsichtigten sicheren Entsperrweg. Diese Belege sind kein Benutzer-/Agenteninput. Die heutige CLI liefert keine erfundenen positiven Hostbelege und bleibt deshalb blockiert. Fehlgeschlagene Jobs werden mangels qualifiziertem Quittierungsablauf konservativ als ungeprüft blockierend behandelt.

Leerlauf bezieht sich auf relevante Arbeit und Änderungen. Reine Monitoring-Scrapes, Agenten-Heartbeats oder Wiederverbindungsversuche dürfen den Server nicht künstlich dauerhaft wach halten. Aktive Verwaltung, Restore und schutzrelevante Wartung benötigen dagegen explizite Inhibitoren. `ExternalWakeReady` bezeichnet einen vom schlafenden Controllerprozess unabhängigen Weg; das kann auch entsprechend qualifizierte Firmware-RTC sein und verlangt nicht zwingend einen zusätzlichen Rechner.

Selbst ein intern mit synthetischen Belegen ermittelter `candidate=true` ist **keine Ausführungsberechtigung**: `read_only=true`, `can_execute=false` bleiben unverändert. Die Vorschau hält keine Admission-Sperre, programmiert keinen Wecker und darf nicht als Shutdownentscheidung eines Shellskripts benutzt werden.

## Vorschau benutzen

```sh
urbackupos-server power-preview --dir /ABS/isolated-state
urbackupos-server power-preview --dir /ABS/isolated-state --mode suspend
urbackupos-server power-preview --dir /ABS/isolated-state --mode poweroff
```

Ohne Mode ist die Policy deaktiviert. Entwicklungswerte des gemeinsamen Planers: zehn Minuten Mindestleerlauf, 15 Minuten Mindestschlaffenster, zehn Minuten Startreserve, höchstens sechs Stunden offline. Das sind begrenzte Test-/Startwerte und keine qualifizierten Hardware-/Energiegarantien. Zeitpunkt ist die aktuelle Prozessuhr; keine freie `--now`-, Hostbeleg- oder `--execute`-Option. Hibernate wird verweigert.

Für die Diagnose einen gestoppten isolierten Entwicklungszustand oder eine geprüfte eigenständige Statekopie verwenden. Ein laufender Controller behält seinen exklusiven Lock; die CLI verdrängt ihn nicht. `OpenInspection` verwendet denselben Eigentümer-/Link-/Schema-/Größenschutz, aber query-only SQLite und keine Übernahme der Jobepoche. Deshalb fencet die Diagnose keine laufenden Jobs und verändert deren Tokens/Locks nicht. Normales `Open` behält unverändert den verpflichtenden Übernahme-/Fencingvertrag. Kein vorhandenes Verzeichnis wird automatisch initialisiert oder migriert. Fehler liefern keinen JSON-Erfolg.

Wesentliche Blockiergründe sind `queued-work`, `execution-unresolved`, `resource-locks-held`, `recovery-pending`, `audit-not-durable`, `schedule-clock-inconsistent`, `wake-unqualified`, `backend-quiescence-unconfirmed`, `state-backup-unconfirmed`, `inhibitors-unconfirmed`, `unattended-unlock-unconfirmed` und `offline-window-too-short`. Weitere Codes benennen ungültige/veraltete Zeit-/Hostbelege. Die Ausgabe enthält keine Job-IDs, Tokens, Pfade oder Schlüsselwerte.

## Geplanter vollständiger Ablauf

Dieses Diagramm beschreibt den noch zu qualifizierenden Zielablauf, nicht bereits ausgeführte Hostautomation:

```mermaid
flowchart LR
  A[Arbeit und Bereitschaft] --> B[Leerlauf und nächster Termin]
  B --> C[Admission sperren und sicher abgleichen]
  C --> D[Zustand sichern und Wake bestätigen]
  D --> E[Suspend oder geordnet aus]
  E --> F[Rechtzeitig aufwecken]
  F --> G[Uhr, Schlüssel, Pool und Backends prüfen]
  G --> A
  C -->|unklar oder neue Arbeit| A
  D -->|Wecker oder Kopie unbestätigt| A
```

Keine atomare Freigabe aus der aktuellen Vorschau ableiten. Der spätere Koordinator muss neue Enqueues/Schedules sowie alle Wartungs-/Helperoperationen bis zum Übergang sperren bzw. eine Revision erneut prüfen. Ein abgelaufenes Lease oder Prozess-Exit ist kein Beleg ruhiger nativer Arbeit. Nach Wake/Boot müssen alte Ausführungen abgeglichen werden; keine Schutzlocks wegen einer Schlafdauer freigeben.

Geplante Offlinezeit wird unabhängig und befristet überwacht. Ein auf derselben ausgeschalteten Appliance laufender Wakecontroller ist kein Rettungsweg. Verpasste Wake-/Arbeits-/RPOfristen alarmieren weiterhin. Die 15-Minuten-Selbstsicherung gilt im aktiven Betrieb; unmittelbar vor dem qualifizierten Übergang muss der aktuelle letzte Änderungsstand unabhängig bestätigt vorliegen. Für unveränderten Schlafzustand allein wird keine identische Selbstkopie erzwungen; Quell-RPO-/Wartungs-/Zertifikats-/maximale Offlinefristen bleiben bindend.

[systemd WakeSystem](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html) unterstützt hardwareabhängiges Aufwachen aus Suspend und ist kein allgemeiner S5-Einschaltweg. [Linux-Schlafzustände](https://docs.kernel.org/admin-guide/pm/sleep-states.html) unterscheiden unter anderem RAM-erhaltendes Suspend und Hibernate mit persistentem Speicherabbild. Ausschalt-/Hibernateprofile, Firmware-RTC, externer Hypervisor/BMC/Wake-on-LAN, sichere Entsperrung und Treiber-/Poolresume benötigen eigene Nachweise. Ein schlafender VM-Gast belegt keine Einsparung am physischen Hypervisor.

## Tatsächliche Prüfungen und Grenzen

Neue Planer-/State-/CLI-Tests zuerst fehlschlagend beobachtet, anschließend implementiert. Positiv-/Negativmatrix: fehlende Belege, alle blockierenden Zustände, modusfremde Wakequalifikation, fehlende Entsperrung, stale/future Zeitbelege, Mindestleerlauf, knappes/exaktes Schlaffenster, fällige Jobs, Startreserve und Offlineobergrenze. Selbst ein Kandidat kann keine Hostausführung anfordern.

Echte SQLite-Prüfungen zeigen: Inspektion erhält laufenden Token/Jobzustand und unveränderte Originaldatenbankbytes, verweigert Schreiboperationen und den konkurrierenden Controllerbesitz. Schedule-/Lock-/Jobprojektion verändert keine Tageswasserzeichen; Sommerzeitbeginn/-ende, bereits verbrauchter Doppeltermin, überfälliger Termin und zukünftiges Wasserzeichen geprüft. Sämtliche vorhandenen Schedulerregressionen bleiben Teil der Gesamtsuite.

Als Korrektur im fortgesetzten Serverbetrieb meldet `state-migrate` jetzt die tatsächliche aktuelle Schema-Version aus derselben Konstanten wie der Store. Der funktionale Regressionstest hat vorher die veraltete feste Ausgabe `schema:5` trotz erfolgreicher Migration auf 6 nachgewiesen. Keine neue Schemaänderung.

Lokal Go 1.27.3/Linux: Format, `go test -count=1 ./...`, `go vet ./...` und `git diff --check` bestanden; [Code 67f76d6](https://github.com/Skrockle/Ur-BackupOS/commit/67f76d639b0c475c296a8403ba262c45244e25b9), [CI 40681649288](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40681649288): alle acht Jobs erfolgreich, einschließlich Linux-/macOS-Race, realer Browserprobe, Format/Fuzz, Advisoryscan, Builds, Gate und bestehendem Entwicklungspublisher. Die nativen lokalen Builds von Server und Witness melden exakt diesen Codecommit mit `modified=false`. Eine echte native CLI-Probe mit neuem synthetischem State bestätigt `read_only=true`, `can_execute=false` und die Blockierung unbekannter Wakefähigkeiten; ihre temporären Daten wurden bereinigt. Die nachfolgende Nachweispflege ändert nur Dokumentation. Windows-Datei-/Stateintegration bleibt unqualifiziert; dort laufen die plattformunabhängigen Planertests. Keine tatsächliche Watt-/Wh-Messung, kein RTC-/WOL-/Pool-/LUKS-/Hardware-Resume und kein Stromausfalltest wurden ausgeführt. Diese bleiben in #28 und den Abhängigkeiten #14/#24/#27 offen. Kein Produktabschluss oder Backupfreigabenachweis aus dieser Planerabnahme.

## Vorschau der bereits vorhandenen Oberfläche ohne GitHub-Anmeldung

Das Repository ist privat. Der zuvor gemeldete GitHub-404 tritt ohne Anmeldung mit einem berechtigten Konto auf; Datei und Commit sind vorhanden. Die Sichtbarkeit wurde nicht geändert. Die [Desktopaufnahme](images/browser-overview-desktop.png) und [schmale Aufnahme](images/browser-overview-narrow.png) liegen auch direkt im lokalen Checkout. Sie zeigen die bestehende Entwicklungsverwaltung mit synthetischen Daten, noch keine Energieoberfläche.
