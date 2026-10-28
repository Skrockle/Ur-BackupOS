# Backup-Arbeitsbereich: Registrierung, Planung und Details

28. Oktober 2026, AP09/#19. REQ-UI-001–005, REQ-ARCH-002/003; SEC-001/004–006/008/011/012/019/021/023. [Sicherheitsentscheidung und Teilplan](../architecture/2026-10-28-backup-workspace.md). Der Nutzer hat die vorherige Oberfläche hinsichtlich Gestaltung und Funktionsumfang als unzureichend zurückgewiesen; diese Überarbeitung ist eine neue Entwicklungsintegration und noch keine Nutzer- oder Produktabnahme.

## Was tatsächlich bedienbar ist

Administrator kann eine Quelle registrieren (QNAP, Linux, Windows oder Unraid), ein Sicherungsziel registrieren (lokal, USB oder S3) und einen Backupplan zwischen vorhandenen Objekten anlegen. Optional wird ein täglicher Termin mit HH:MM und IANA-Zeitzone gespeichert. Der bestehende Scheduler definiert die Sommerzeit-/Kalenderregeln; Browser und Store benutzen dieselben Validatoren und Insert-/Schedulehelper. Es werden ausschließlich öffentliche Metadaten registriert. Kein Agent wird installiert, kein Datenträger verändert, keine S3-Verbindung aufgebaut, kein Repository initialisiert und kein Backup ausgeführt.

Nach bestätigtem Commit öffnet die Oberfläche die tatsächliche Detailseite. Ein Reload erhält Zuordnung und Zeitplan. Quelle/Ziel zeigen ihre verbundenen autorisierten Pläne, Pläne verlinken Quelle/Ziel. Auftragsdetails stammen aus dem dauerhaften Jobzustand. Quellen, Ziele und Pläne besitzen eigene begrenzte Inventare mit Suche und Pagination; Aufträge zusätzlich feste Zustandsfilter einschließlich gemeinsamem Handlungsbedarf aus failed/reconciling. Filter bleiben beim Seitenwechsel erhalten. Bereits gültige Pläne mit mehreren täglichen Terminen zeigen die Anzahl in der Liste und sämtliche Zeiten/Zonen im Detail. Ein neuer täglicher Plan berücksichtigt nach dem vorhandenen Catch-up-Vertrag den letzten fälligen Termin; das Formular weist darauf hin. Leere Erstkonfiguration führt zu den tatsächlichen Registrierungsformularen.

Formularfehler bleiben beim passenden Feld mit erhaltenen Eingaben und Fokus auf dem ersten Fehler. Doppelte Kennungen werden nicht überschrieben. Quelle plus Ziel müssen vorhanden sein; Plan und optionaler Termin werden gemeinsam gespeichert. Bearbeitete oder nach Validierung fehlgeschlagene Formulare schützen vor Eingabeverlust: app-eigener nativer HTML-dialog, Weiterbearbeiten als sicherer Initialfokus, Escape, native Fokusfalle/inert und Fokusrestauration; explizites Verwerfen erlaubt Navigation. beforeunload ist ausschließlich der Rückfall beim tatsächlichen Seitenverlassen. Darstellungswahl bleibt während der Eingabe ausgeblendet.

Die Übersicht ordnet jetzt Arbeitsobjekte: registrierte Quellen, Pläne, Warteschlange und Handlungsbedarf; navigierbare Planzeilen mit Quelle → Ziel; Aufträge in der Hauptspalte, Einrichtung und Energie in der Betriebsspalte. Technische Ledgerdetails liegen im Auditbereich. Kompakte Darstellungs-Disclosure, gemeinsamer SVG-Icon-Satz und Graphit/Türkis/Amber ersetzen die vorherige große technische Kartenübersicht. Deutsch/Englisch, Dark/Light/System, Tastatur und schmale Ansichten verwenden dieselben Templates und Tokens. Keine erfundenen historischen Diagramme, Kapazitäten oder Restorepunkte.

## English operator guide

Open **Sources → Register source**, choose a platform and enter a stable public identifier. Open **Backup targets → Register backup target** and choose a type. Then open **Backup plans → Create backup plan**, select the registered source and target, and optionally select **Daily**, an HH:MM time and an IANA time zone. Saving opens the persisted detail page; related objects link to each other. Registration saves metadata only. Agent connectivity, data selection, credentials, backend verification and actual execution remain pending.

Invalid fields retain their values. Existing identifiers are never overwritten. If you navigate away from an edited form, **Keep editing** preserves your input and **Discard changes** leaves the page. **Jobs** supports state filters, public-ID search and bounded pagination. Operators/auditors see assigned inventory and fully authorized plans/jobs only; they cannot register configuration. **Energy** is an administrator-only read view with no sleep/shutdown action.

## Sicherheit und Schema 7

Gemeinsame Aktion configuration.manage ist global nur für Administratoren erlaubt. source.read/repository.read geben einzelne registrierte Metadaten gemäß expliziter Zuordnung frei; Pläne/Aufträge verlangen weiterhin alle beteiligten Ressourcen einschließlich Archivziel. Fremde Details sind neutrale 404, verbotene Anlegeaufrufe 403. Globale Energieinformationen bleiben Administratoren vorbehalten. Bestehende mTLS-, aktuelle Zertifikats-/Widerrufs-, Session-, Origin- und CSRF-Prüfungen gelten unverändert. Formulargrenze 4KiB, feste Typen und IDs, keine SQL-/Shelltexte aus Eingaben.

CreateConfiguration authentifiziert den verwalteten Caller innerhalb derselben Schreibtransaktion erneut und bestätigt Objekt plus festen Auditnachweis atomar. Neue Aktionen: configuration.source-created, configuration.target-created, configuration.plan-created. Recovery wird vor zusätzlichem Auditwrite gesperrt. Volle Auditpuffer rollen auch bereits eingefügte Metadaten zurück. Schedulequota rollt den neuen Plan zurück; kein halber Plan. Keine Bestätigung einer externen Quittung aus lokalem Commit. Neue Konfiguration macht den bisherigen Energie-/Selbstsicherungsnachweis erneut prüfpflichtig.

Schema 6 ist unverändert eingefroren. Bestehende Zustände werden nicht still migriert. Schema 1–6→7 verlangt die vorhandene ausdrückliche Migration und eine neue geprüfte native Vorherkopie außerhalb des Zustandsverzeichnisses. Zuerst aktualisierten Witness bereitstellen; alte Witness-Versionen verweigern unbekannte Aktionen, ohne dass unquittierte lokale Daten gelöscht werden. Recoveryarchive 4/5/6 werden ausschließlich in neuen isolierten Zielen auf 7 übernommen; Quarantäne und Originalarchive bleiben erhalten. Online-SQLite-Kopien erhalten den logisch geprüften Zustand, nicht zwingend identische SQLite-Dateiheader zwischen WAL und Backup-Journalprofil. Prozessverlust vor Migrationscommit lässt den ursprünglichen Schema-6-Zustand unverändert.

```sh
urbackupos-server state-migrate --dir /ABS/stopped-controller-state --backup /ABS/new-verified-before-seven
```

Das ist eine ausdrückliche Betreiberoperation für ausgewählte Zustände. Diese Entwicklung hat keine vorhandenen Betriebs-/Entwicklungszustände migriert und keine Entwicklungs-VM suspendiert oder abgeschaltet. Binaries für Schema 6 können einen fortgeschriebenen Schema-7-Zustand nicht als Downgrade öffnen.

## Nachweise und Vorschauen

Die Prüfungen verwenden ausschließlich isolierte synthetische Daten und Zertifikate. Die Bildschirmdaten repräsentieren eine Testkonfiguration, keine produktiven Backups. Aktuelle Bilder liegen im Checkout und im privaten GitHub-Repository:

- [Arbeitsbereich, Deutsch/dunkel](images/workspace-overview-de.png)
- [Gespeicherter Plan, Englisch/dunkel](images/workspace-plan-detail.png)
- [Quellregistrierung](images/workspace-source-form.png)
- [Planformular](images/workspace-plan-form.png)
- [Englisch/hell](images/workspace-overview-en-light.png)
- [Schmale Ansicht](images/workspace-overview-narrow.png)

Native Tests prüfen neue Rollengrenzen und Inventarscopes, echte Formular-/CSRF-/Objektabläufe, Zeit-/Zonenfehler, Dubletten, unveränderte Jobzahl bei Metadatenanlage, atomaren Auditabschluss, Schedule-/Auditquota, Recovery ohne zusätzlichen Denialwrite, alte gecachte Rechte nach verwaltetem Adminwiderruf und unabhängige Witnessquittung der neuen Aktion. Gleichnamige Secret-IDs geben keine globalen Konfigurationsereignisse an Prüfer frei. Schema-6-Migrationsprozessverlust, verifizierte Vorherkopie und Legacy-Recovery 4/5/6 sind abgedeckt; alte Schema-/Vault-/Job-/Witnessregressionen bleiben aktiv.

Die Browserprobe besteht 34 Prüfgruppen und 25 axe-A/AA-Ansichten ohne gefundene Verstöße. Sie führt den gesamten Registrierungs- und täglichen Planablauf aus, einschließlich Reload, Verknüpfungen, Fehlerkorrektur mit Werterhalt, Dublette, ungespeicherten Eingaben mit Fokus/Escape und neuen direkten Rollen-/Objektgrenzen. Deutsch/Englisch, Dark/Light/System, 360/390px, native Select-Interaktion, 44px Mindesthöhe für primäre Toolbaraktion und Abmeldung, Suche, Statusfilter/Pagination/Back, Livewiderruf und Logout bleiben geprüft. Ein gefundener Kontrastfehler im hellen Profil an der dunklen Navigation wurde behoben. TLS bleibt verifiziert mit ausschließlich synthetischer CA; keine externen Requests.

Vollständige Go-Tests/vet, Formatierung und git diff --check lokal auf Linux/Go 1.27.3. Native Race-/Plattformprüfungen erfolgen zusätzlich in CI; lokal fehlt der C-Compiler/CGO. DESIGN.md-Lint (@google/design.md 0.4.0) ohne Fehler/Warnungen. Strikter Premiumaudit prüft nun ausdrücklich den nativen Selectowner; acht bekannte Meldungen zu externen addEventListener-Schaltflächen werden anhand der ausgeführten Browseraktionen als Scanner-Fehlpositive dokumentiert, nicht durch Inlinehandler oder CSP-Abschwächung verdeckt. Rohbericht und Browserresultat bleiben als Entwicklungsevidenz verfügbar. CI-/Commitnachweise werden im Arbeitspaket #19 geführt.

#19 bleibt offen für vollständige Quell-/Datei-/Backendkonfiguration und durchgängige Backup-/Restore-/Archiv-/Updateabläufe. #13/#14/#17 und die physische Energie-/Wake-/Wattqualifikation bleiben offen. /readyz weiterhin 503, backup_ready=false. Eine Metadatenregistrierung ist keine fertige oder nachweislich wiederherstellbare Backup-Lösung.
