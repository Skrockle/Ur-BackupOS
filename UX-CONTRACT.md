# UX Contract

## Product context

Administratoren verwalten Rollen und prüfen Nachweise; Operator/Prüfer lesen freigegebene Aufträge und Schlüssel-Metadaten; Prüfer zusätzlich die zugehörigen Secret-Auditereignisse. Deutsch/de-DE und Englisch/en mit gleichem Funktionsumfang, technischer Produktregister, UTC bei jedem Zeitpunkt. Markt geografisch nicht festgelegt. WCAG 2.2 AA ist das Abnahmeziel; dieser Integrationsstand ersetzt keinen unabhängigen Accessibilityreview.

## Business-context sources

| Domain / scope | Authoritative source | Source type | Reviewed date |
|---|---|---|---|
| Rechte und Widerruf | internal/access/policy.go; docs/security/security-requirements.md SEC-004/005 | Policy / Sicherheitsanforderungen | 2026-10-28 |
| Recovery-/Sitzungsschutz | docs/architecture/2026-10-28-browser-and-issuer-audit.md | ADR | 2026-10-28 |
| Datenlebenszyklus | docs/requirements/software-requirements.md REQ-UI-001–003 | Anforderungen | 2026-10-28 |
| Sprache und Stack | docs/architecture/2026-10-25-language-policy.md | Nutzerentscheidung | 2026-10-28 |

## Visual contract

DESIGN.md erklärt die kanonischen CSS-Tokens aus internal/server/web/app.css (Modell B), gemeinsame Owner und Dark/Light/System. Keine separaten Seitenstyles. Globales Tokenreview und berechnete Browserwerte sichern Änderungen; Projektentwicklung pflegt beide Quellen zusammen.

## Canonical UI Map

| Capability | Canonical owner | Source of truth | Allowed variants | Verification |
|---|---|---|---|---|
| Form | browserForm + browserConfigurationForm + page.html | internal/server/browser.go; browser_workspace.go | login / logout / ID confirmation / public search / metadata create | native TLS negatives + browser flow |
| Scrollbar | global CSS | internal/server/web/app.css | document / horizontal data table | computed style + narrow viewport |
| Toast | persistent feedback banner | internal/server/web/page.html | error alert / recovery status / actual list state | focus + live-region browser check |
| CRUD | shared state authorization and template | internal/state/configuration.go; identities.go | public metadata create / inventory / detail / identity revoke; identity enrollment/rotation remain local provisioner | full create flow / conflict / quota / live revoke |
| Select/Listbox | native select in shared browserField | browser_workspace.go; page.html | native OS popup for finite types and registered object IDs | keyboard / open popup / invalid / selected value preserved |

Select/Listbox ist bewusst native; OS-Popupgeometrie und -bedienung sind akzeptiert, Labels/Optionen stammen aus dem Go-Katalog. Kein Datepicker und keine Table Selection. Uhrzeit als Text HH:MM mit Servervalidierung. Native details-Disclosure für Darstellung, gemeinsames HTML-dialog für ungespeicherte Konfiguration.

## Component behavior

Buttons teilen primary/secondary/danger, Fokusrahmen und 44px Mindesthöhe. Hover aufgehellt bzw. kräftiger Rand, Active abgedunkelt, Busy aria-busy/deaktivierter Submit mit Text; Server bestätigt pessimistisch. Felder haben Label, Fehlerbanner und aria-invalid bei falscher ID. Geheimnisfelder, Autosave und Bulk sind nicht Teil des Blocks. Die gemeinsame Textarea-/Reviewvariante für Restore ist unten beschrieben. Fehler erhalten Fokus; sichere Abbruchaktion zuerst auf der Widerrufsvorschau.

## Dataset navigation

Server filtert Berechtigungen vor Zählung/Pagination. 25 Zeilen, q als öffentliche ID/Präfix, page und erlaubter Auftrags-state in URL; keine sensiblen oder transienten Werte. Gleichbleibende Reihenfolge, Seite wird bei geschrumpftem Ergebnis geklemmt. Empty/No-results/Fehler sind unterscheidbar mit Rücksetzen/Neuöffnen. Browser Back stellt URL wieder her; aus bfcache erfolgt neue Autorisierung durch Reload. Keine Auswahl. Audit ist ein aktueller begrenzter lokaler Puffer, kein vollständiges unabhängiges Archiv.

## Flow ledger

| Operation | Trigger | Pending | Success destination | Success feedback | Failure recovery | Focus outcome | Source ref |
|---|---|---|---|---|---|---|---|
| Anmeldung | expliziter Button nach mTLS | Submit busy | Übersicht | aktuelle Identität und tatsächliche Zustände | Fehlerbanner, erneut anmelden | Hauptüberschrift | sessions.go / browser.go |
| Abmeldung | geschütztes Formular | Submit busy | Anmeldung | Anmeldeformular, Cookies abgelaufen | Sitzung auch bei Auditfehler beendet; Hinweis | Fehler oder Dokumentbeginn | browser.go |
| Suche | GET-Formular | Browsernavigation | dieselbe Liste | Anzahl, Seite, Zeilen | Präfix korrigieren / zurücksetzen | Dokumentbeginn | browser.go |
| Widerruf | Vorschau aus Identitätsliste, exakte ID | Submit busy | Identitätsliste | dauerhaft gespeicherter Zustand revoked | Fehler behält ID/Vorschau; sichere erneute Prüfung | Dokumentbeginn | RevokeIdentityAuthorized |
| Abbrechen | Link vor Gefahraktion | Browsernavigation | Identitätsliste | keine Mutation | zurück zur Vorschau möglich | Dokumentbeginn | page.html |

Aufnahme/Rotation erfolgen weiterhin lokal, ohne irreführende Browserbuttons. Kein Undo für permanenten Widerruf. Keine Löschung von Sicherungen. Wiederholter Widerruf idempotent ohne zweites Ereignis.

## Navigation and responsive behavior

Titel pro Route, sichtbare Hauptnavigation und aria-current. Verbotene globale Rolle erhält 403-Seite; nicht vorhandenes Objekt 404. Fünf Bereiche als Hauptnavigation, Seiten des Bereichs in einer zweiten Zeile, aria-current auf beiden Ebenen; nicht erlaubte Punkte fehlen. Unter 760px liegen die Bereiche als feste Leiste unten und verdecken den Fokus nicht. Horizontale Tabellen behalten alle Spalten/Aktionen, Region fokussierbar. Lange IDs umbrechen; keine abgeschnittenen Werte. Skiplink und sichtbarer Fokus. Native vollständige Navigation ohne SPA-Skeleton oder blockierenden Overlay.

## Overlays and feedback

Geschäftsvariante Sicherheitswiderruf: eigene Bestätigungsseite, exakte ID und Folgen, Abbrechen vor Gefahrbutton. Keine native Confirmbox, Modals oder Toastwarteschlange. Erklärungen öffnet das gemeinsame Info-i per Zeiger, Tastaturfokus oder Tippen; sein Text ist zugleich der zugängliche Name. Störungs-/Recoverybanner bleiben dauerhaft. Folgen unumkehrbarer Aktionen, Fehler und Sperren stehen im Text. Kein Draft/Autosave und keine ungespeicherten produktiven Textänderungen.

## Async and resilience

Pessimistische serverseitige Mutation; keine optimistischen Statusänderungen. Doppelter Submit im Browser gesperrt und Storewiderruf idempotent. Browsercookies an Zertifikat/Origin gebunden, max. 30min/5min idle, Serverneustart verwirft Sitzung. Keine privaten Formdaten in Storage/URL. Mehrere Tabs teilen stabilen CSRF-Token; Abmeldung beendet die gemeinsame Sitzung. Keine Offlinewrites oder stillen Retry. Requestzeiten/Größen/Seiten/Ledger begrenzt. Fehlerseite erlaubt Neuöffnen; POST wird bei unbekanntem Abschluss nicht automatisch wiederholt.

## Validation

Go validiert aktuelle Rollen/Bereiche und begrenzte Inputs. Native Formulare novalidate; Fehlerbanner erhält Fokus, falsche Bestätigung zusätzlich aria-invalid. Mitgebrachte CSRF-Header, doppelte Felder/Cookies, fremder Origin und unbekannte Parameter werden abgelehnt. Keine Formularwerte/Rohfehler in Logs. Public-ID bleibt bei Bestätigungsfehler erhalten, Tokens nur als HttpOnly-Cookie und verstecktes Feld. Keine Secretwerteingabe.

## Permission and clipboard

Adminnavigation für Operator/Prüfer verborgen, direkte verbotene Seiten 403. Agent/Status/Metrics erhalten keinen Browserzugang. Widerruf im Recoverymodus und bei deaktivierten Managed Identities ohne Kontrollbutton; Text erklärt fehlende Änderung. Keine Zwischenablage-/Secretanzeige in diesem Block.

## Verification

Go-Negativtests mit echtem TLS, gemeinsame Session-Frist-/Nebenläufigkeitstests, Migration/Abbruch/Auditquota. Browserprüfung: Desktop 1440px und 390px, Tastatur, leere/gefilterte Tabellen, Fehler/Rollen/Widerruf/Abmeldung, reduced motion und keine externen Requests. Statischer strikter Premiumaudit sowie DESIGN.md-Lint. Ausführbare Browserprobe und bereinigte Nachweise in docs/development/2026-10-28-browser-and-issuer-audit.md. Unabhängiger Domain-/Sprach-/Accessibilityreview bleibt Produktfreigabegate.

## Locale, theme and operational overview

Gemeinsame Owner: `browser_locale.go` / `web/messages.en.json` für Text, Datum, Zahl und begrenzte Präferenzauswahl; `web/app.css` für alle Themevarianten, `web/app.js` ausschließlich für feste Darstellungswahl. Explizite Auswahl in hostgebundenen Secure/SameSite-Strict-Präferenzcookies, niemals Authentifizierungsdaten. Deutsch als Fallback, unterstützte Accept-Language-Auswahl, Dark als Standard. Keine freien Cookie-/Theme-/HTMLwerte. Ungültige/duplizierte Präferenzen verfallen zur sicheren Darstellungsvorgabe.

Alle Seiten einschließlich Anmeldung, Fehler, Widerrufsbestätigung, leeren Listen und Audit folgen der Sprache. Maschinenkennungen (Rollen, Jobzustände, IDs und Auditaktionen) bleiben zur Diagnose unverändert. Sprachwechsel lädt die aktuelle URL erneut, Themewechsel erhält Inhalt und Fokus. Auf der Widerrufsvorschau keine Präferenzauswahl, um Bestätigungseingaben zu bewahren. Suchreset ist ein gemeinsamer nativer Button mit lokalisiertem Namen; JS-freier Link als Rückfall. Reset erhält den Listenendpunkt und fokussiert das Suchfeld über den URL-Fragmentanker. Suche bleibt ausdrückliches Submit, IME-Enter löst während Komposition kein Submit aus.

Übersicht verwendet denselben `visibleBrowserJobs`-Owner wie die Auftragsliste. Aggregate erst nach Quellen-/Repositoryprüfung; keine fremden Aufträge oder Plantermine. „Gesichert“ heißt: Der letzte Auftrag jedes sichtbaren Plans ist gelungen und höchstens 36 Stunden alt; das ist keine Aussage über Inhaltsprüfung oder Restore. „Daraus wiederhergestellt“ stammt nur aus gelungenen Restoreaufträgen. Freier Speicher und Zeitdienst erscheinen nur mit dem Recht für die jeweilige Seite. Größe, neu gespeicherte Menge und Dauer stammen nur aus dem Sicherungspunkt des Backups; fehlen sie, steht „Unbekannt“, nie 0, und sie ändern keinen Zustand. Übersicht und Speicherseite nennen denselben freien Platz aus derselben Berechnung; eine veraltete Beobachtung zeigt keine Werte. Der Plattenzustand des Pools steht auf der Speicherseite auch ohne Speicherbeobachtung. Auf der Übersicht ist er nur bei fehlenden Platten ein offener Punkt mit Link zur Speicherseite und nur mit Speicherrecht. „Plattenzustand nicht bekannt“ ist weder Entwarnung noch Alarm und erscheint nur auf der Speicherseite. Eine fehlende Platte wird nur mit aufgezeichneter Seriennummer benannt, sonst steht nur der Platz. Rechnerliste und Detailseite verwenden dieselbe Berechnung und dieselben sichtbaren Aufträge; ein Auftrag eines anderen Rechners ergibt 404. Wiederherstellungspunkte sind gelungene Backupaufträge, kein Beleg, dass der Stand nach der Aufbewahrung noch vorhanden ist. Die Wiederherstellung öffnet per GET nur mit Rechner- oder Auftragskennung; beide werden gegen Rechte und Restoreziele geprüft, fremde ergeben 404. Dateipfade stehen nie in der URL. Prüfer sehen die Voraussetzungen, aber kein Formular. Das Raster wechselt ohne Seitenoverflow in die schmale Ansicht, Tabellen besitzen eigene horizontale Scrollflächen. Ab 80 % Belegung steht der Speicher als offener Punkt dort, ab 95 % als Fehler, passend zur Benachrichtigung. Dieselben Marken gelten für die Protokolle und Verzeichnisse mit fester Obergrenze; sie sehen nur Administratoren.

## Configuration workflow contract

`CreateConfiguration` ist der einzige neue gemeinsame Schreibowner für öffentliche Quell-/Ziel-/Planmetadaten. Adminrechte im selben Commit erneut prüfen; Recovery blockiert vor einem zusätzlichen Auditwrite. Atomare Konfiguration plus fester Auditaktion; volle Puffer rollen Objekt/Plan/Schedule zurück. Erstellung überschreibt keine vorhandene Kennung. Bei Antwortverlust ID lesend prüfen, kein automatisches neues Objekt. Schema 7 ist explizit migriert, keine stillschweigende Änderung vorhandener Zustände.

Anlegen öffnet dieselbe Formkomponente mit serverseitigen Feldfehlern, erhaltenen Werten und Fokus auf das erste ungültige Feld. Bestätigtes Speichern führt per 303 auf die tatsächlich persistierte Detailseite. Abbrechen führt zum zugehörigen Inventar. Bearbeitete oder nach Validierung fehlgeschlagene Formulare schützen vor Eingabeverlust durch gemeinsamen nativen dialog: Weiterbearbeiten als Initialfokus, Tabfalle/inert durch showModal, Escape und Triggerfokus wiederherstellen; ausdrückliches Verwerfen erlaubt Navigation. Nur beim tatsächlichen Browserseitenverlassen kommt beforeunload zum Einsatz. Keine Browser-alert/confirm/prompt-Aufrufe.

Quellen-/Zielinventare verwenden die separaten gemeinsamen Aktionen source.read/repository.read. Nur Admins sehen alle registrierten Objekte; Operator/Prüfer ausschließlich explizit zugewiesene Kennungen. Plan-/Jobansichten verlangen weiterhin jede beteiligte Ressource, einschließlich Archivziel. Direkte Details fremder Objekte liefern neutrale 404; direkte Anlegeaufrufe unberechtigter Rollen 403. Filter, Suche und Pagination werden erst nach dieser Prüfung angewendet. Aktionslinks öffnen reale Details oder Formulare. Keine Scheinaktionen für Backup, Restore oder Hostzustand.

## Jobpool workflow contract

Autoritative Quelle: Nutzerauftrag und [Poolentscheidung](docs/architecture/2026-10-29-job-pools.md), REQ-JOB-003/POWER-006. Nur Administratoren dürfen globale Jobpools lesen/anlegen. `CreateJobPool` verwendet denselben aktuellen Rechte-/Recovery-/Auditowner wie öffentliche Konfiguration. Ein Plan gehört höchstens einem Pool; gestartete/ungeklärte Arbeit verhindert die Aufnahme. Schema 8 verlangt explizite Migration mit verifizierter Vorherkopie. Vorhandene Einzelzeitpläne bleiben gespeichert, werden für Poolmitglieder ausgesetzt und als aktive Anzeige durch das Poolfenster ersetzt.

Gemeinsamer Formowner `browserConfigurationForm` / `browserField` / `page.html`, zusätzliche Variante `Multiple`: native Checkboxgruppe, fieldset/legend, beschriftete Einzeloptionen, maximal 32 ausgewählte Pläne, Fehlerbezug und Auswahl bleiben erhalten. Keine Tabellenzeilenauswahl oder Bulkmutation. Nur `policy` darf auf dem Poolanlagepfad bis zu 32 Formularwerte enthalten; doppelte skalare Parameter bleiben verboten. Unbekannte, doppelte oder schon zugeordnete Pläne sind ungültig. Checkboxänderungen werden vom gemeinsamen Unsaved-Dialog erfasst. Pending/Erfolg/Fehler/Abbrechen/Fokus folgen der bestehenden Metadatenanlage: atomarer Commit → 303 auf persistiertes Detail, unklarer Abschluss → lesend prüfen, kein automatischer Retry.

Listen folgen ID-Präfixsuche und 25er-Pagination. Detail zeigt reale Konfiguration, verknüpfte Pläne und dauerhafte Jobzustandssummen. Fenster über Mitternacht hat Start- und Enddatum in UTC; IANA-Zone im wiederkehrenden Beginn. Kein Live-Watt-/Lastdiagramm ohne Daten. Deutsch/Englisch, Dark/Light/System und 390px teilen die Owner und Browserprüfung. Die globale Energieprojektion berücksichtigt das nächste Poolfenster und blockiert bei verpassten Fenstern, aktiver/ungeklärter Arbeit und unbekannten Hostnachweisen.

## Restore workflow contract

Autoritative Quellen: [Browserrestore](docs/architecture/2026-11-01-browser-restore-flow.md), [gemeinsame Vorschau-/Anlageowner](docs/architecture/2026-11-01-restore-preview-owner.md), [private Serverprofile](docs/architecture/2026-11-01-server-restore-profiles.md), bestehende RestoreNew-Policy. Nur Administrator/Backupoperator mit ausdrücklich provisioniertem automatischem Profil; vollständig passende Source-/Repositoryscopes vor Optionen. Auditor-/Recovery-/fehlender Profilzugang direkt 403, keine aktive Scheinaktion. Sitzung/CSRF bleiben am gemeinsamen Owner.

Auftragsliste → Wiederherstellung vorbereiten → kanonische Vorschau → Restoreauftrag anlegen → 303 auf tatsächlich persistiertes Auftragsdetail. Auswahl ändern ist ein geschütztes POST zurück zum Formular mit erhaltener Auftrags-ID und Pfaden; Abbrechen führt zur Auftragsliste. Eine neue GET-Anlage erzeugt einen neuen Entwurf, ein POST/Retry behält seine zufällige ID. Keine automatische Wiederholung oder neue ID bei ungewissem Abschluss; gespeicherten Auftrag lesend prüfen.

Gemeinsame browserField-Varianten Hidden/Multiline/ReadOnly und gemeinsame Form-Facts/Alternativaktion. Textarea akzeptiert höchstens 32 literale relative Pfade gemäß bestehendem 16-KiB-Vertrag, eine Auswahl je Zeile; ganze Quelle nur ausdrücklich `.`. Gemeinsamer Browserformparser ausschließlich auf diesen drei Restorepfaden mit 64-KiB-Transportgrenze, keine Duplikate/neuen Header. Fehler bewahren Werte und fokusieren das ungültige Feld. Unsaved-Guard erfasst Textareas wie andere Felder. Read-only-Felder sind beschrifteter Text und hidden Werte; alle hidden Werte bleiben untrusted. Native Selects und vorhandene Theme-/Sprachowner unverändert.

Vorschau benennt Source-/Repository-/Point-/Ziel- und Auftragskennung sowie kanonische Pfade. Keine privaten Roots/Digests/Referenzen/Secrets, keine Auswahl in URLs oder Storage. Vorschau bestätigt keine native Existenz oder Startfreigabe; Anlage bestätigt nur dauerhafte Absicht. Kein Überschreiben oder Hooks. Nativer Dateibaumbrowser und breitere Plattform-/Ausfall-/Betriebsabnahme bleiben offen; synthetische Browserprobe ist keine native Restorequalifikation.

Restoreauftragsdetails lesen Punkt, opakes Ziel, Anlagezeit/UTC und Pfade erneut über Store.RestoreRequest. Literalpfade sind escaped Text und werden nicht übersetzt; Labels folgen weiter der Sprache. Bei nicht lesbarer/historisch fehlender Absicht bleibt der Jobstatus sichtbar mit ausdrücklichem Hinweis, ohne aus Historie neue Autorität abzuleiten.

## Catalog selection workflow contract

Quelle: [Browserkatalog](docs/architecture/2026-11-02-browser-catalog-flow.md), vorhandener CreateCatalogRequest-/CatalogResult-Owner und Restorevertrag. Gemeinsamer Formowner browserConfigurationForm mit eingebetteter Catalogvariante; gemeinsame Session/Origin/CSRF/64-KiB-Grenze. Nur ausdrücklich katalogfähiges automatisches privates Restoreprofil. Keine zweite Queue oder Secretpipeline.

Vorbereitung → Dateikatalog laden (stabiler eigener Metadatenjob) → begrenzte Verzeichnisansicht → Hinzufügen/Entfernen → Auswahl übernehmen → bisherige Vorbereitung/Vorschau/atomare Anlage. Der Restoreentwurf und die Auswahl bleiben über POSTnavigation erhalten. Alle Navigator-/Buttonwerte sind untrusted; aktuelle Seite/Parent, tatsächliche vorige/nächste Offsets und Literalfähigkeit serverseitig prüfen. Ausgewählte Verzeichnisse schließen Nachkommen ein. Keine Tabellen-Bulkaktion und kein „alle Ergebnisse“. Browserpfade niemals in URL oder Storage. Benannte Submitbuttons übertragen ihren gewählten Wert vor gemeinsamem Busy-Disable genau einmal.

Pending erlaubt manuelles Aktualisieren, ohne neue Kennung. Abgelaufen/fehlgeschlagen/unverfügbar zeigen keine Auswahlsteuerung und erläutern neue Vorbereitung; kein stiller Retry. Leere Verzeichnisse bleiben navigierbar. Symlinks sind Blätter, nicht unterstützte Literalnamen lesbar ohne Hinzufügen. Texte/Zeiten/Zahlen und Dark/Light/System nutzen dieselben Owner. Literalnamen nicht übersetzen. Unsaved-Dialog schützt ausgewählte Pfade vor Linknavigation, Übernehmen kehrt mit gleichem Entwurf in die vorhandene Form zurück. Escape/Fokus und echte Chromium-Namensbuttonübertragung sind Prüfbestandteil.

Die breite Katalogform hat natürlichen Dokumentfluss; die Tabelle allein ist ein fokussierbarer horizontaler Scrollbereich mit 44rem Mindestbreite. Kein Viewport-/Höhenlimit für Formular oder Shell. Synthetische Browserzustände (available/queued/expired) und tatsächlicher nativer Katalog→Formauswahl→257-Einträge-Restore werden getrennt nachgewiesen; keine weitere Plattform-/Produktabnahme daraus.

Die optionale Form-FactsLabel-Disclosure zeigt Punkt-/Katalogdetails auf ausdrückliches Öffnen; sie ist nativ tastaturbedienbar und verändert weder Auswahl noch Auftrag.

## Update workflow contract

Quelle: [Seite „Updates“](docs/architecture/2026-12-27-update-page.md). Nur Administratoren. Datei hochladen → Prüfung → Vorbereiten → Jetzt starten mit neuem Code der App. Jeder Schritt ist nur möglich, wenn der letzte Stand des Helfers ihn erlaubt; sonst 409. Ohne Datei oder bei zu großer Datei bleibt das Formular stehen, die Meldung steht am Feld und das Feld bekommt den Fokus. Nach dem Hochladen folgt ein 303, damit Neuladen nichts erneut schickt. Die Seite hält sich selbst aktuell; ohne JavaScript bleibt „Aktualisieren“. Während der Probe einer neuen Version steht auf jeder Seite ein Hinweis, Änderungen werden mit 409 abgelehnt. Ein Rückfall oder eine Ablehnung nennt den Grund in einem Satz.

## Configuration backup contract

Quelle: [Konfiguration sichern](docs/architecture/2026-12-27-config-backup.md). Nur Administratoren. Erstellen verlangt einen neuen Code der App, die fertige Datei bleibt 30 Minuten abrufbar. Als heruntergeladen zählt sie erst, wenn sie den Server vollständig verlassen hat. „Geändert“ bedeutet: Rechner, Ziel, Plan, Identität, Konto, Schlüssel oder Pool kamen seitdem dazu oder haben gewechselt. Der eingegebene Papierschlüssel wird nur verglichen, nie gespeichert, protokolliert oder im Feld zurückgegeben. Erstellen, Ergebnis und Herunterladen stehen im Nachweis für Systemänderungen. Automatische Kopien entstehen ohne Zutun und ohne Code; nur ihre verschlüsselte Form verlässt den Helfer. Eine Kopie zu prüfen verlangt den Papierschlüssel, sie anzuwenden denselben neuen Code wie eine Datei.

Zurückspielen nach [eigener Entscheidung](docs/architecture/2026-12-27-config-restore.md): Schlüssel und Datei gehen gemeinsam hoch, der Schlüssel wird nach dem Prüfen gelöscht. Bis zum Bestätigen mit neuem App-Code ändert sich nichts; bestätigt wird genau die angezeigte Datei, höchstens 30 Minuten lang. Nicht möglich bei laufendem Auftrag, offenem Neustart, anderem Pool, neuerer Version oder gebundenem Zeugen; jeder Grund steht auf der Seite. Danach nimmt der Server von keinem Rechner etwas an, bis ein Administrator die Liste freigibt; die Übersicht nennt das als offenen Punkt. Wartende Wiederherstellungen des alten Geräts heißen „Wird nicht mehr gestartet“, fertige sagen, dass ihre Dateien nicht auf diesem Gerät liegen.

## Notification contract

Quelle: [Benachrichtigungen](docs/architecture/2026-12-27-notifications.md). Nur Administratoren. Passwort und Webhook-Adresse erscheinen nach dem Speichern nie wieder. Ein leeres Passwortfeld behält das gespeicherte, solange Server, Port und Benutzer gleich bleiben. Nach einem Fehler bleiben die übrigen Eingaben stehen. „Testnachricht gesendet“ bedeutet: Die Gegenseite hat die Nachricht angenommen. Kommt etwas nicht an, nennt die Seite die Ursache, und die Übersicht führt einen offenen Punkt.

## Anmelden und Abmelden

Quelle: [Anmeldung und Abmelden](docs/architecture/2026-12-31-login-steps-and-idle.md). Erst Benutzername und Passwort, der Code nur bei Konten mit zweitem Faktor auf eigener Seite. Vor dem Code keine Navigation und keine Rechte. Automatisches Abmelden stellt der Administrator unter Benutzer ein. Danach nennt die Anmeldung das Ende der Sitzung und führt zur vorherigen Seite zurück.

## Vorgänge

Quelle: [Vorgänge](docs/architecture/2026-12-31-activity-page.md). Jede Rolle sieht nur, was sie auch auf der Seite des Vorgangs sieht; das gilt auch für die Zahl in der Kopfleiste. Jeder Eintrag führt zu dieser Seite. Kein geschätzter Fortschritt. Ist der Zustand nicht lesbar, fehlt die Zahl.

## Services contract

Quelle: [Dienste](docs/architecture/2026-12-27-services-page.md). Nur Administratoren. Neustart nur für Verwaltung, Speicher und Uhrzeit. Bei Verwaltung und Speicher enden laufende Aufträge vorher; bis dahin lässt sich abbrechen. Es gibt immer nur einen offenen Neustart, egal ob Dienst, Update oder ganzes Gerät; die anderen Seiten verweisen darauf. Erfolg gilt erst, wenn der Dienst danach läuft.

## Certificates contract

Quelle: [Zertifikate](docs/architecture/2026-12-27-certificates-page.md). Nur Administratoren. Erneuern startet die Verwaltung nach laufenden Aufträgen neu; bis dahin gilt das alte Zertifikat, und die Seite sagt das. Die Ausstellung für Rechner braucht den Schlüssel vom Papier und einen App-Code; ein falscher Schlüssel ändert nichts. 30 Tage vor einem Ablauf führt die Übersicht einen offenen Punkt.

## Diagnostics contract

Quelle: [Diagnosepaket](docs/architecture/2026-12-27-diagnostics-package.md). Nur Administratoren. Kein Herunterladen ohne Vorschau; beide zeigen dieselben Bytes. Nichts wird verschickt oder auf der Platte abgelegt. Nach 30 Minuten oder einem Neustart ist das Paket weg.

## Local measurement contract

Quelle: [Kapazität und Systemleistung](docs/architecture/2026-12-27-local-measurements.md). „Frei“ ist, was Backups noch belegen können, nach Abzug der Parität. Die Zahl kommt aus den Dateisystemen der Datenplatten und sagt nichts darüber, ob der Speicherdienst läuft. Die Übersicht führt „Speicher“ als Einrichtungsschritt, bis es einen Pool gibt. „Zustand der Platten“ kommt aus einem [eigenen Leser](docs/architecture/2026-12-27-disk-health.md): Werte älter als zwei Stunden verschwinden, ruhende Platten behalten ihre letzten Werte mit Zeitpunkt. Fehlende Werte sind weder Alarm noch Entwarnung.

## Aufteilung des Pools — 30 December 2026

Owner: `browser_pool_layout.go` auf der Poolseite, solange es keinen Pool gibt, nur mit Speicherrecht. Jede Änderung schickt dasselbe Formular an `/admin/storage/pool/layout`; die Antwort ist nur der Teil mit EC-Leveln und Zusammenfassung. Alle Zahlen stammen aus `storageprov.Levels`, das Skript rechnet nichts. Sitzung, Origin und CSRF gelten wie bei jedem Formular. Die Zusammenfassung ist `role=status`, der Fokus bleibt auf dem Bedienelement. Neuere Eingaben brechen ältere Anfragen ab; schlägt eine fehl, verschwinden die Zahlen und ein Hinweis steht da. Plan und Anlegen gehören zu genau einer Auswahl und verschwinden bei jeder Änderung. Eine begonnene Auswahl wird von der mitlaufenden Seite nie ersetzt. Ohne JavaScript liefert „Plan erstellen“ dieselben Werte. Eine unveränderte Vorauswahl folgt der Plattenzahl, ein selbst gewähltes Level bleibt, solange es möglich ist. „Alle wählen“ wirkt während einer Suche nur auf die Treffer. Bis zu 1024 Seriennummern und 96 KiB je Formular.
