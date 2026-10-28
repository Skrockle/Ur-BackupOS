# Betriebsoberfläche: Deutsch, Englisch und Dark Mode

Aktueller Funktions-/Gestaltungsstand: [Backup-Arbeitsbereich mit echter Konfigurationsanlage](2026-10-28-backup-workspace.md). Die früheren Screenshots und Prüfungen sind historische Nachweise, keine Nutzerabnahme des Designs.

AP09/#19, REQ-UI-001–005, SEC-001/004/005/008/011/019/023. [Sicherheitsentscheidung und Teilplan](../architecture/2026-10-28-localized-console.md). Dieser Stand ersetzt das bisherige technische Übersichtsbild als aktuelle UI-Richtung, nicht die Sicherheits- und Backendfreigabegates.

## Bedienung und Informationen

Die Übersicht zeigt echte, nach Rolle/Quelle/Repository gefilterte Auftragszustände: aktiv, wartend und fehlgeschlagen/im Abgleich, dazu über autorisierte Pläne verbundene Quellen/Ziele. Derselbe Go-Owner filtert die Auftragsliste. Ein beschränktes Auftragsfenster zeigt bis zu fünf tatsächliche Zustände; keine behauptete chronologische Reihenfolge oder künstliche Fortschrittsdaten. Kapazität, Leistungsaufnahme, Repositoryprüfung und letzter geprüfter Restore bleiben ausdrücklich unbekannt, solange ihre produktiven Datenquellen fehlen. Globale Energieplanung ist nur Administratoren zugänglich und rein lesend: anstehende Wiederholungen/fällige Aufträge und Tagespläne aus dem gemeinsamen Scheduler; keine Hostaktion oder aktivierte Energiepolicy.

Die bisherige große technische Schutzkette wird durch eine Betriebsübersicht mit vier Auftragskennzahlen, Arbeitsliste und Speicher-/Energie-/Auditpanels ersetzt. [Veeam](https://helpcenter.veeam.com/docs/vbr/userguide/vbr_web_console.html), [TrueNAS](https://www.truenas.com/docs/scale/26/printview/) und [Proxmox Backup](https://pbs.proxmox.com/docs/gui.html) liefern die Referenz für Informationshierarchie, nicht übernommenen Programmcode. Keine PBS-Serverintegration durch diese Designreferenz.

**Deutsch / English** wechseln alle vorhandenen Seiten, Titel, Fehler, Formularbestätigungen, Leerzustände und Bedienhilfen. Browserpräferenz wird berücksichtigt; explizite Auswahl gewinnt. Deutsch ist Fallback. Gruppierte Zahlen und Datum folgen der Sprache, Zeitzone ist UTC. Rollen, Aktionen, Zustandskennungen, IDs und Versionen bleiben stabile technische Kennungen. Der feste englische Katalog liegt eingebettet im Go-Artefakt; keine externe Übersetzungsanfrage und keine zweite Frontendfachlogik. Ein Test prüft alle Templatebeschriftungen und Handlerfehler/-titel/-spalten gegen den Katalog.

**Dunkel / Hell / System** verwenden dasselbe Layout. Dunkles Schieferblau (#0D1822 Hintergrund, #172733 Fläche), Türkis (#69D7D0) als Bedienakzent und komplementäres Amber (#F2B66D) für Handlungsbedarf. Helles Profil verwendet Petrol und kühle helle Flächen. Auswahl ist auf Login und Listen/Übersicht verfügbar, auf der Widerrufsbestätigung zum Schutz der Eingabe ausgeblendet. Theme wirkt sofort; Sprachwahl lädt die aktuelle Seite erneut. Zwei feste hostgebundene Secure/SameSite-Strict-Präferenzcookies enthalten ausschließlich de/en bzw. dark/light/system; sie ersetzen weder HttpOnly-Sitzung noch CSRF. Keine neue schreibende Fachoperation, keine Änderung der bisherigen mTLS-/Livewiderrufsprüfung.

## English operator guide

Use **Deutsch / English** to choose the interface language and **Dark / Light / System** to choose the color scheme. Settings apply across the existing administration pages and survive navigation. Times always include UTC. Technical IDs, role names, job states and audit action codes remain unchanged for diagnostics.

The overview shows jobs visible to your current role and source/repository assignments. Counts represent running, queued, failed or reconciling jobs; they do not establish recoverable backups. Source and target counts refer to assigned policies. Storage capacity, power consumption and verified restores remain explicitly unknown until their real data sources are connected. Administrators can view the next due work from the shared scheduler. Automatic sleep/shutdown is not enabled or authorized by this view.

Use **Jobs** to search by public ID/prefix, **Clear search** to reset and refocus the search field, and **Previous page / Next page** to navigate bounded lists. **Key metadata** never displays secret values. Identity revocation requires administrator privileges and exact ID confirmation; **Cancel** is the safe initial focus. Appearance controls are hidden on that confirmation page to preserve entered data. Existing backups are not deleted by identity revocation. This development build is not approved for production backup or restore.

## Aktuelle echte Browseraufnahmen

Ausschließlich isolierte synthetische mTLS-Fixture, keine Betriebsschlüssel oder echten Backupdaten. Zahlen sind Testzustand, keine Kundensicherungen. Die Dateien sind direkt im Checkout verfügbar; GitHub-Weblinks benötigen Anmeldung am privaten Repository.

- [Deutsch, dunkel](images/console-overview-de-dark.png)
- [English, dark](images/console-overview-en-dark.png)
- [English, light](images/console-overview-en-light.png)
- [Deutsch, schmale Ansicht](images/console-overview-narrow.png)

## Prüfbelege und Grenzen

RED→GREEN: englische Locale-/Theme-/Scopeintegration schlägt vor der UI-/Katalogumstellung fehl und besteht danach. Native TLS-Integration prüft übersetzte 400/403, Appearance-Cookies ohne Session, keine fremden Jobs/Plantermine oder globalen Energieinformationen für Operatoren. Aggregattest prüft alle relevanten Jobzustände, Vorschaufenstergrenze und zusätzlichen fremden Archivrepositoryzugriff. Schema-/Session-/CSRF-/Livewiderrufsregressionen bleiben unverändert aktiv.

Die echte Playwright-1.62.1-/Chromium-151.0.7922.34-Probe verwendet weiterhin verifizierte synthetische Server-CA und Clientzertifikate. Deutsch/Englisch, Dark/Light/System inklusive Systemwechsel, Auswahl nach Reload und Seitenwechsel, alle bestehenden englischen Verwaltungsseiten, englische Widerrufsvalidierung, Deutsch-Suche/Pagination/Back/Reset, direkte Rollen-403, dauerhafter Widerruf mit laufender Sitzung, Logout, Tastatur/Skiplink, 360px/390px und reduced-motion werden geprüft. Keine externen Requests. Alle 25 Browserprüfungen bestanden. Axe 4.10.3 prüfte 17 Sprach-/Theme-/Fehleransichten ohne gefundene A/AA-Verstöße; kein Ersatz für vollständigen manuellen Accessibilityreview.

`designmd lint DESIGN.md` (@google/design.md 0.4.0): 0 Fehler, 0 Warnungen. Der unveränderte strikte Premium-Scanner wurde ausgeführt: sechs `affordance.actionless-button`-Meldungen für die fünf Präferenzbuttons und den Suchreset. Diese sind anhand ihrer tatsächlichen `addEventListener`-Anbindung und ausgeführten Browseraktionen als Scanner-Fehlpositive geprüft: der Scanner erkennt ausschließlich Inline-`onclick`/Vue-Handler oder Submit, jedoch keine externen Listener. CSP verbietet bewusst Inlinehandler. Keine Scannerunterdrückung, kein vorgetäuschter grüner Rohbericht, keine Abschwächung der CSP. Raw JSON und Browserresultat liegen in `.build/ui` bzw. als CI-Artefakt; reale unbekannte oder funktionslose Bedienelemente würden weiterhin blockieren.

`go test -count=1 ./...`, `go vet ./...`, `gofmt`, `git diff --check` lokal auf Linux/Go 1.27.3. Native Raceprüfungen erfolgen in CI, lokal fehlt der C-Compiler/CGO. [Code 0f2f734](https://github.com/Skrockle/Ur-BackupOS/commit/0f2f734d94ff3494b6644a4105c3e321008c5919), [zugehöriger CI-Lauf](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40750744210); das bestätigte Gesamtergebnis wird zusätzlich in #19/#37 dokumentiert. Die lokalen nativen Builds von Server und Witness melden exakt diesen Commit mit `modified=false`. Der bestehende automatische Entwicklungspublisher veröffentlicht weiterhin Checker/Updater, nicht Server/Witness. #19 bleibt offen für durchgängige Konfiguration, Quellen/Ziele, Backup/Restore und weitere Produktabläufe; #13/#14/#17 und physische Energie-/Wake-/Wattqualifikation bleiben offen. `/readyz` weiterhin 503, `backup_ready=false`.
