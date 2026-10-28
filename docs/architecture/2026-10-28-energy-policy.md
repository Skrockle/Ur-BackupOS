# Zeitplanabhängiger Stromsparbetrieb

28. Oktober 2026. Status: angenommen für Anforderungen, gemeinsamen Planer und lesende Vorschau; Hostausführung gesperrt bis zur nativen Qualifikation. Verantwortlich: Projektentwicklung, unabhängige Sicherheits-/Betriebsabnahme offen. Nutzerpriorität, AP18/#28. REQ-POWER-001–005, REQ-PERF-002, REQ-SELF-001, REQ-MON-004; SEC-002/005/009/012/019/020/023.

## Kontext, Optionen und Entscheidung

Bisher adressiert das Konzept niedrige CPU-/RAM-Leerlauflast, aber keinen autonomen Schlafbetrieb. Der Nutzer verlangt auch niedrigen elektrischen Verbrauch. Neue Wahl: standardmäßig deaktivierte Stromsparrichtlinie, später explizit aktivierbare Profile für Suspend oder geordnetes Ausschalten, jeweils mit eigenem nachgewiesenem Aufweckweg. Ausschließlich fehlende laufende Jobs, ein CPU-Schwellwert oder ein Shell-Timeout sind als Entscheidung unzureichend. Dauerbetrieb bleibt der sichere Rückfall. Passive Scrapes/Heartbeats zählen nicht als aktive Arbeit; Verwaltung/Wartung erhält explizite Inhibitoren. Ein unabhängiger Wakeweg kann qualifizierte Firmware-RTC sein, nicht zwingend ein zusätzlicher Rechner. Hibernate wird zunächst nicht freigegeben: das Speicherabbild kann Vaultschlüssel enthalten und benötigt einen separat qualifizierten verschlüsselten Resumeweg.

Die erste Implementierung bietet einen gemeinsamen Go-Planer und eine lesende CLI-Vorschau gegen tatsächliche Warteschlange, Ressourcensperren, Zeitpläne und Auditstatus. Sie erzeugt keine Ausführungsberechtigung, hält keine Admission-Sperre und enthält keinen Hostschaltaufruf. Laufende Controller werden nicht durch die Diagnose verdrängt. Der Inspektionsmodus übernimmt den exklusiven Dateischutz, öffnet SQLite query-only und fencet keine Jobs. Fehlende Daten führen zu Fehler oder Blockierung.

Spätere Sequenz: Aktivität erfassen → Mindestleerlauf → neue Arbeit atomar sperren → laufende Backend-/Helperoperationen vollständig abgleichen → Pool-/Update-/Restore-/Administrationsinhibitoren prüfen → aktuelle unabhängige Zustands-/Auditkopie bestätigen → frühesten Arbeits-/Wartungs-/RPOtermin bestimmen → Hardwarewecker setzen und zurücklesen → Revision/Fristen/Admission erneut prüfen → typisierter privilegierter Helper → nach Resume/Boot Uhr, Schlüssel, Pool, Netz, Witness und Backends abgleichen → fällige Jobs über bestehenden Scheduler nachholen. Jede neue Arbeit/Änderung vor dem Übergang verwirft die Schlafentscheidung. Abbruch löst keine Joblocks.

## Sicherheitsbewertung

1. Schutzgüter: Backupketten, Konsistenzpunkte, Leases/Locks, Recoveryzustand, LUKS-/Vaultschlüssel, rechtzeitiger Jobbeginn und unabhängige Nachweise. Kein Stromsparziel überstimmt Schutz/RPO.
2. Vertrauensgrenzen: Controller entscheidet aus vertrauenswürdigen Zustands-/Hostbeobachtungen; nur ein enger Hosthelper darf einen freigegebenen Zustand auslösen. Browser-/Agentenclaims, geringe CPU und eine alte Vorschau sind keine Erlaubnis. Wake-on-LAN allein ist kein authentifizierter Jobauftrag.
3. Laufender/unklarer/überfälliger Auftrag, nicht inventarisierte native Operation, RAID-Rebuild/Scrub/Resilver, Update, Restore, Schlüsselrotation, offene interaktive Verwaltung oder Wartung blockieren. Verspätete Wakeevents, Zeitkorrektur, DST, auslaufende Zertifikate, fehlende Netz-/Schlüsselquelle und Stromausfall erhalten eigene Tests. Unbekannter Ausgang bleibt unbekannt.
4. Rollen: nur Administratoren konfigurieren Energieprofile. Automatisches Ausschalten setzt einen nachgewiesenen unbeaufsichtigten Entsperrweg voraus; Geheimnisse werden dafür nicht auf Bootmedium kopiert. Suspend behält RAM und ist kein Schutz wie ein stromloser verschlüsselter Rechner. Unabhängiger Witness/Wakecontroller darf nicht ausschließlich auf derselben ausgeschalteten Appliance liegen.
5. Commitgrenze: erst bestätigte Backend-/Helperquieszenz, dauerhafter Zustand und unabhängige Sicherung, dann bestätigter Wecker und frische atomare Admission. Ein abgelaufenes Lease ist kein Abschlussbeleg. Fehlende Bestätigung lässt den Server an. Alle Schlafzeiten werden durch Mindestdauer, Startreserve und maximale Offlinezeit begrenzt.
6. Ersatzhost/Recovery bleibt ohne Originalappliance möglich; im Recoverymodus kein autonomes Schlafen. Strom-/Resumeverlust fencet alte Ausführungen über den vorhandenen Wiederanlauf. Native Kopien bleiben unverändert; kein Abschalten von Schutzkomponenten oder automatisches Löschen für Energieziele.
7. Gewählter Go-Planer teilt Zeit-/Queueverträge statt einer zweiten Cron-/Shellsteuerung. Der erste Stand ist bewusst nur Diagnose, bis reale Backends, Admission und Wakehelper nachgewiesen sind. VM-Suspend/Halt belegt keine Einsparung am physischen Hypervisor; dessen Einschalt-/Entsperrweg ist separat.
8. Restrisiken: Firmware/NIC/RTC/HBA/Platten können Wake/Resume verweigern, Headlessentsperrung oder externe Dienste fehlen. Deshalb zunächst keine echte Hostausführung; Grenzen sind Freigabegates, keine geratenen Hardwarefähigkeiten. Ganze Watt/Wh am Gesamtsystem messen, keine Einsparzahlen aus CPU/RAM ableiten.

## Plattformquellen und Grenzen

[Linux-Schlafzustände](https://docs.kernel.org/admin-guide/pm/sleep-states.html) unterscheiden unter anderem s2idle, Suspend-to-RAM und Hibernate; verfügbare Zustände/Wakequellen hängen von Plattform und Treibern ab. [systemd.timer WakeSystem](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html) kann unterstützte Suspendzustände verlassen, ist aber kein allgemeiner Einschalter für ein heruntergefahrenes System. Für ausgeschaltete Hardware sind separat getestete Firmware-RTC- oder externe Wege (z. B. Hypervisor/BMC/Wake-on-LAN auf der qualifizierten Plattform) erforderlich. Entwicklungs-VM wird nicht suspendiert/heruntergefahren; kein Schreiben auf /sys/power oder RTC, keine Änderung von Diensten/Timern.

## Teilplan, Nachweise und Rückfall

1. Anforderungen/Konzept/AP18 um Stromverbrauch und Schlaf-/Wakeverträge ergänzen.
2. Negative Tests für fehlende/falsche/stale Belege und Zeitgrenzen; gemeinsamer Go-Planer ohne Hostaktionen.
3. Gemeinsame fällige Tagesplanung wiederverwenden; atomare lesende Stateprojektion mit echten Jobs/Locks/Audit/Recovery und DST-/Nachholfällen.
4. Native `power-preview`-CLI, standardmäßig deaktiviert, generische fehlende Hostbelege und ausdrücklich keine Ausführung. Inspektion ohne Jobfencing nachweisen.
5. Format/Vet/Tests/native CI, GitHub-Nachweise. Keine Schemaänderung; neue Inspektion verändert keine logischen Daten, verweigert bestehende Controllerlocks und ungültige Zustände.
6. Später tatsächliche atomare Admission, privilegierter Helper, Wake-Readback, Pause/Resume-/Boot-/Key-/Storage-/Monitoring-/Ausfalltests und gemessene Wh einsparen, bevor ein Profil aktiviert werden darf. Dauerbetrieb bei jeder unbekannten Bedingung.

Ausgeführte Nachweise im Entwicklungsbericht; Code-/Planerabnahme ist keine Hardware-, Energie- oder Betriebsfreigabe.
