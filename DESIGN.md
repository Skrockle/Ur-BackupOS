---
version: alpha
name: Ur-BackupOS
description: "Eine zweisprachige Verwaltungsoberfläche für Rechner, Speicher, Wiederherstellung und System."
colors:
  field: "#14297F"
  on-field: "#FFFFFF"
  field-danger: "#FF7A42"
  field-warning: "#FFD447"
  primary: "#8FA6FF"
  on-primary: "#0B0D14"
  background: "#0D0E11"
  surface: "#16181D"
  border: "#2A2D35"
  text: "#ECEEF2"
  muted: "#A0A6B3"
  danger: "#FF8A5C"
  on-danger: "#0B0D14"
  warning: "#F5C84B"
typography:
  sans:
    fontFamily: 'Archivo,"Helvetica Neue",Arial,sans-serif'
  mono:
    fontFamily: '"SFMono-Regular","Consolas",monospace'
rounded:
  none: "0px"
spacing:
  sm: "0.5rem"
  md: "1rem"
  lg: "1.5rem"
  section: "2.25rem"
  page-max: "92.5rem"
components:
  stage:
    backgroundColor: "{colors.field}"
    textColor: "{colors.on-field}"
  stage-danger:
    backgroundColor: "{colors.field}"
    textColor: "{colors.field-danger}"
  stage-warning:
    backgroundColor: "{colors.field}"
    textColor: "{colors.field-warning}"
  button:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    rounded: "{rounded.none}"
  danger-button:
    backgroundColor: "{colors.danger}"
    textColor: "{colors.on-danger}"
  input:
    backgroundColor: "{colors.background}"
    textColor: "{colors.text}"
  table:
    backgroundColor: "{colors.background}"
    textColor: "{colors.text}"
  table-head:
    textColor: "{colors.muted}"
  banner:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
  divider:
    backgroundColor: "{colors.border}"
  warning-text:
    textColor: "{colors.warning}"
---

# Ur-BackupOS Design System

## Overview

### Creative North Star

Eine Farbfläche über die volle Breite trägt Navigation und Seitentitel, darunter steht eine flache, dichte Arbeitsfläche. Fünf Bereiche ordnen alles: Übersicht, Rechner, Speicher, Wiederherstellen, System. Grundlage ist der von Justus am 27. Dezember 2026 als v1-Oberfläche gewählte Entwurf (#54). Keine dekorativen Erfolgsgrafiken und keine erfundenen Werte.

### Product context and register

Deutsche Administratoren, Backupoperatoren und Prüfer bedienen eine Backup-Appliance, auch unter Störung. Nutzerauftrag und REQ-UI-001–003 begründen den Produktregister; ein geografischer Absatzmarkt ist nicht festgelegt. Gleichwertige UI-Sprachen de-DE/en, Zeitangaben ausdrücklich UTC. Sprachwahl überschreibt die unterstützte Browserpräferenz; Deutsch ist Fallback. Desktop mit schmaler Vergleichsansicht ab 360 CSS-Pixeln. Signatur ist das Raster der Nächte in der Übersicht; Formulare und Tabellen bleiben vertraut und ruhig. Keine Marketinghelden, Neonflächen, erfundenen Datengrafiken oder grünen Backupversprechen. Domain-/Sprachreview durch Projektbetreiber vor Betriebsfreigabe.

Tokenmodell B: `internal/server/web/app.css` ist die kanonische Laufzeitquelle. Frontmatter spiegelt die gleichnamigen Variablen. `colors.X` → `--color-X`, `typography.X.fontFamily` → `--font-X`, `rounded.none` → `--radius`, `spacing.X` → `--space-X`; Ausnahme `spacing.page-max` → `--page-max`. Laufzeitwerte stehen als `light-dark()`; das Frontmatter nennt die dunkle Variante der Standardfarbe Kobalt. Alle Ecken haben Radius 0 (`--radius`), einzige Ausnahme ist das runde Info-i. Keine Frameworkadapter, keine externen Abrufe. Browserprüfung verifiziert berechnete Farben und Fokus; Änderungen an globalen Werten müssen dieses Dokument mitändern.

## Colors

Grund, Fläche, Linie und Text sind neutral. Die gewählte Farbe erscheint nur an zwei Stellen: als Kopffläche (`field`) und als Akzent (`primary`).

| Farbe | Kopffläche hell / dunkel | Akzent hell / dunkel |
| --- | --- | --- |
| Kobalt (Standard) | #1b3fd6 / #14297f | #1b3fd6 / #8fa6ff |
| Tanne | #0b5a46 / #0a3b2f | #0b5a46 / #6fcfae |
| Pflaume | #5d2166 / #401749 | #6b2676 / #dc9fe6 |
| Graphit | #24272e / #1c1f26 | #24272e / #d5d9e2 |

| Token | Hell | Dunkel |
| --- | --- | --- |
| background | #ffffff | #0d0e11 |
| surface | #f2f3f5 | #16181d |
| border | #d9dce2 | #2a2d35 |
| text | #101217 | #eceef2 |
| muted | #565c69 | #a0a6b3 |
| danger | #c2330a | #ff8a5c |
| warning | #855a00 | #f5c84b |
| on-primary, on-danger | #ffffff | #0b0d14 |

Der Normalzustand trägt die Akzentfarbe, nur Abweichungen bekommen `danger` oder `warning`, immer zusammen mit Form und Text. Auf der Kopffläche gelten dafür `field-danger` und `field-warning`. Dunkel ist die Voreinstellung; Hell, Dunkel und System verwenden dieselben Tokens. Fokus ist ein drei Pixel starker Rahmen in Akzentfarbe, auf der Kopffläche in Weiß. Die Farbwahl liegt in einem Darstellungscookie mit festen erlaubten Werten; unbekannte und frühere Werte ergeben Kobalt.

## Typography

Archivo variabel (SIL OFL 1.1, [Lizenztext](docs/licenses/archivo-ofl.txt)) liegt im Programm und wird vom Server selbst ausgeliefert; bis zum Laden gilt der Systemfont. Fließtext 15px/1,45, Tabellen 14,5px, Ziffern überall gleich breit (`tabular-nums`). H1 32–52px/600 mit Breite 112 %, H2 20px/600 mit Breite 108 %. Keine Schrift unter 13px. Mono nur für Code, Prüfsummen und Pfade. Werte werden nicht abgeschnitten; Tabellen scrollen horizontal.

## Layout

Kopffläche: 64px-Leiste mit Wortmarke, fünf Hauptpunkten, Darstellung und Abmelden, darunter die H1 und, wenn der Bereich mehrere Seiten hat, die zweite Navigationszeile. Inhalt bis 92,5rem Breite, 36px Abschnittsabstand, Formulare bis 46rem. Unter 1080px wird die Übersicht einspaltig. Unter 760px liegen die Hauptpunkte als feste Leiste mit Icon und Text am unteren Rand, einschließlich `safe-area-inset-bottom`; `scroll-padding-bottom` hält den Fokus darüber frei. Tabellen scrollen horizontal ohne verlorene Spalten.

## Elevation & Depth

Hierarchie entsteht durch Farbfläche, Schriftgrad, Abstand und einpixelige Linien. Keine Karten, Schatten oder Unschärfe. Einzige Ebenen über der Seite sind das Darstellungsmenü, das Info-i und der Dialog für ungespeicherte Eingaben.

## Shapes

Alles eckig, Radius 0. Abschnitte haben keinen Rahmen. Tabellen haben eine kräftige Linie unter der Kopfzeile und eine Linie je Zeile. Zustände: gefülltes Quadrat (abgeschlossen), Quadratumriss (wartend), gestreift (läuft), Umriss in Warnfarbe (Abgleich erforderlich), Dreieck in Fehlerfarbe (fehlgeschlagen), dünner grauer Umriss (keine Aufträge). Bedienelemente mindestens 44px hoch. Keine Großbuchstaben-Beschriftungen und keine Zeile über Überschriften.

## Components

### Foundational visual states

Default/hover/focus-visible/active liegen in gemeinsamen CSS-Regeln. Ausgewählte Navigation nutzt aria-current auf beiden Ebenen (`true` am Bereich, `page` an der Seite) und eine Linie. Busy setzt aria-busy und deaktiviert ausschließlich Submit. Fehlerbanner bleiben dauerhaft mit role=alert und Fokus. Erfolgszustände stammen aus bestätigtem Backendzustand; leere Listen und Suchen ohne Treffer haben verschiedene Überschriften. Erklärungen stehen im gemeinsamen Info-i statt als Text auf der Seite; Folgen unumkehrbarer Aktionen bleiben sichtbar. Read-only benennt Ursache. Keine künstlichen Ladezustände: komplette Seitennavigation nutzt den Browser, Formulare behalten ihre Breite und Originalbeschriftung; aria-busy und ein lokalisiertes zugängliches „Wird verarbeitet …“ kennzeichnen die laufende Anfrage.

### Buttons and actions

Primary in Akzentfarbe; Secondary Grundfläche mit Rand; irreversibler Widerruf rot auf eigener Vorschauseite mit sicherem Abbrechen zuerst. Mindestens 44px Höhe. Keine Icon-only-Aktionen außer in der Kopfleiste unter 1280 px; dort mit Namen für Vorleseprogramme und Tooltip. Identitätswiderruf verlangt exakte ID-Bestätigung. Registrierung von Quelle/Ziel/Plan bestätigt ausschließlich öffentliche Metadaten und Audit atomar; keine Backend- oder Hostaktion. Formulare zeigen Feldfehler mit Hinweisen und erhalten alle Werte.

### Navigation and data display

Gemeinsames Template für alle Seiten, eindeutiger Dokumenttitel. `browser_nav.go` ist der einzige Owner der Zuordnung:

| Bereich | Seiten |
| --- | --- |
| Übersicht | Übersicht, Vorgänge, Aufträge |
| Rechner | Rechner, Backuppläne, Jobpools, Agent anbinden |
| Speicher | Speicher, Pool, Sicherungsziele |
| Wiederherstellen | Rechner und Stand, Dateien, Ziel, Vorschau |
| System | Systemleistung, Firewall, Energie, Identitäten, Schlüssel-Metadaten, Sicherheitsnachweise |

Ein Punkt ohne Berechtigung wird nicht angezeigt; ein Bereich ohne erlaubte Seite entfällt, sein Link öffnet sonst die erste erlaubte Seite. Die Anzeige ersetzt keine Rechteprüfung der Seite. Bei nur einer Seite entfällt die zweite Zeile. Vor der Anmeldung gibt es keine Navigation.
Übersicht → Inventar → Detail → Anlage sind dieselben gemeinsamen Owner. Quellen, Sicherungsziele und Backuppläne besitzen echte persistente Formulare. Keine wirkungslosen Anlegen-/Restoreknöpfe. Listen maximal 25 Einträge pro Seite, URL enthält ausschließlich öffentliche ID-Präfixsuche und Seitennummer. Serverseitiger Scopefilter vor Zählung und Pagination. Keine Zeilenauswahl oder Bulkaktionen. Auditströme zeigen UTC und feste Aktionsnamen; keine Secretwerte.

**Raster der Nächte** (`browser_nights.go`, `overview.html`): Die Kopffläche der Übersicht zeigt je Rechner eine Zeile und je Nacht ein Feld, 30 Nächte, bis 1080px 21, unter 760px 10. Eine Nacht geht von Mittag bis Mittag in der eingestellten Zeitzone und trägt das Datum des Abends. Bei mehreren Plänen zählt das schlechteste Ergebnis. Jeder Zustand hat eine eigene Form: volle Fläche gesichert, Kreuz fehlgeschlagen, Rahmen Abgleich, Schraffur läuft, Strich keine Daten, Balken darunter „daraus wiederhergestellt“. Nächte ohne Auftrag sind „keine Daten“, nie Erfolg oder Fehler. Jedes Feld ist ein Link mit vollständigem Text; das Raster ist ein Tabstopp, Pfeiltasten bewegen den Fokus. Felder sind 44px hoch, in der Breite teilen sie sich den Platz. Bei gelungenen Backups nennt der Text Größe, neu gespeicherte Menge und Dauer, ohne Werte „Größe und Dauer unbekannt“. Fortschritt und Erreichbarkeit fehlen, solange der Server sie nicht speichert.

Darunter stehen Handlungsbedarf, dann aktive und geplante Aufträge. Die Einrichtungsliste erscheint nur, solange ein Schritt offen ist: ohne Rechner zuerst, sonst zuletzt.

**Rechner** (`browser_machines.go`, `machines.html`): Die Kopffläche der Liste trägt Zählfelder als Filter und die Aktionen „Quelle registrieren“ und „Rechner anbinden“. Spalten sind Zustand, 14 Nächte als Streifen, letztes Backup mit Dauer, Größe mit neu gespeicherter Menge, nächster Lauf, System und Verbindung, sortierbar über die Spaltenköpfe. „Im Pool“ erscheint nur, wenn die Buckets eines Rechners gemessen sind und kein anderer Rechner hineinschreibt. Unter 760px wird jede Zeile zu einem Block mit beschrifteten Werten. Die Detailseite zeigt dieselben Nächte groß; ein Feld wählt den Auftrag darunter. „Jetzt sichern“ steht nur an Plänen, die laufen können. Wiederherstellungspunkte und Verlauf teilen sich eine Tabelle mit 25 Zeilen je Seite.

**Wiederherstellen** (`browser_restores.go`, `restore.html`, `catalog.html`): Der Punkt steht immer in der Navigation, bis 900px kurz „Restore“. Die Kopffläche nennt Rechner und Stand und zeigt dessen Nächte; nur eine Nacht mit wiederherstellbarem Stand ist ein Link. Darunter links die Dateien, rechts das Ziel, auf schmalen Geräten untereinander. Neuester Stand und ein einziges Ziel sind vorbelegt. Fehlt eine Voraussetzung, zeigt die Seite statt des Formulars die Liste dessen, was vorhanden ist und was fehlt.

**Speicher** (`browser_storage.go`, `storage.html`, `pool.html`): Die Kopffläche nennt freie und nutzbare Kapazität, darunter steht jede Platte als Säule mit Zustand und Belegung; fehlende Platten sind schraffiert, umrandet und beschriftet. Eine Säule führt zur Zeile in der Tabelle darunter. „Schutz“ und die Summen für Lesen und Schreiben erscheinen nur, wenn alle nötigen Werte bestätigt oder gemessen sind. Ohne gemeldete Kapazität gilt die nutzbare Größe mal dem freien Anteil der vorhandenen Platten. „Belegung nach Rechner“ nennt nur Rechner mit eigenen Buckets, der Rest steht unter „Übrige“. Über der Tabelle steht der Plattenzustand des Pools als Satz mit Form und Farbe: gefülltes Quadrat für vollständig, leeres Quadrat für eine fehlende Platte, Dreieck für keine Reserve oder gestoppt. Ein unbekannter Zustand ist neutral. Darunter stehen die fehlenden Plätze. Seriennummer, Wachstum und Dauer der Prüfung fehlen, solange die Beobachtung sie nicht liefert. „Zustand der Platten“ (`browser_disks.go`) ist eine eigene Tabelle mit dem, was jede Platte selbst meldet, samt Systemplatte. „Ausfall erwartet“ trägt das rote Dreieck, „Auffällig“ das umrandete Quadrat in Warnfarbe, eine Platte ohne Werte das leere. Nicht gemeldete Werte sind ein Strich. Die Pool-Seite wählt Platten über Felder mit Kontrollkästchen; nicht verwendbare Platten haben keines.

**Vorgänge** (`browser_activity.go`, `activity.html`): Läuft, Wartet, Zuletzt beendet. Die Kopfleiste zeigt die Zahl der laufenden Vorgänge, hell hinterlegt, solange etwas läuft. Prozent und Schritte nur, wenn der Vorgang sie meldet, sonst Beginn und Dauer. Unter 1280 px stehen die Knöpfe der Kopfleiste als Symbole.

**Suche** (`browser_search.go`, `search.html`): Strg+K oder das Feld in der Kopfleiste öffnet einen Dialog mit Rechnern und Seiten, die der Benutzer öffnen darf. Der Server legt die Liste in die Seite, gefiltert wird im Browser; Eingaben werden weder gesendet noch gespeichert. Höchstens zwölf Treffer, Pfeiltasten wählen, Enter öffnet, Escape schließt. Bis 1080px bleibt vom Feld nur das Symbol. Ohne JavaScript fehlt der Knopf, die Navigation bleibt vollständig.

### Forms and overlays

Native Go-Formulare mit novalidate, sichtbaren Labels und serverseitiger Validierung. Fehlertext bleibt app-eigen; keine alert/confirm/prompt-Aufrufe. Native Selects für Plattform/Zieltyp und vorhandene Quellen/Ziele akzeptieren ausdrücklich OS-eigene Popupgeometrie. Uhrzeit ist ein validiertes Textfeld mit explizitem HH:MM-Format und IANA-Zone, kein Datepicker. Keine Datei-/Secretfelder. Locale- und Themeauswahl sind native Schaltflächen mit aria-pressed und festen erlaubten Werten; auf der Widerrufsbestätigung ausgeblendet, damit Eingaben nicht durch Sprachwechsel verloren gehen. Identitätswiderruf bleibt eine eigene Bestätigungsseite. Ungespeicherte Konfigurationsformulare verwenden ein gemeinsames natives HTML-dialog mit app-eigenem Text, initialem Fokus auf Weiterbearbeiten, nativer Fokusfalle/inertem Hintergrund, Escape und Fokusrestauration. Browser-beforeunload ist ausschließlich der erlaubte Rückfall beim tatsächlichen Seitenverlassen. Keine Toasts: persistentes Banner oder tatsächlicher neuer Listenstatus.

### Iconography

Textlabels, eingebettete gemeinsame SVG-Linienicons mit eckigen Kanten (nur in der unteren Leiste) und die Wortmarke ur·BackupOS. Keine Iconbibliothek oder externen Bildrequests erforderlich. Navigationsicons sind aria-hidden und tragen keine alleinige Bedeutung.

### Motion

Keine animierten Übergänge. Reduced-motion behält sofortige Navigation. Keine zählenden Kennzahlen oder Statusanimationen. Busy ist ein klarer Textzustand und kein dekorativer Spinner.

### Content and data visualization

Sachliche deutsche und englische Verben, Datum dd.MM.yyyy HH:mm:ss bzw. dd Mon yyyy HH:mm:ss, immer UTC. Zahlen gruppieren nach aktiver Sprache. Der gemeinsame Go-Katalog `internal/server/web/messages.en.json` übersetzt feste deutsche Quelltexte, einschließlich Handlerfehler und Bedienhilfen. Interne Rollen-/Aktions-/Zustandskennungen bleiben unverändert nachvollziehbar. „Bestätigt“ bezieht sich auf Auditquittung, niemals automatisch auf Backup oder Restore. Unbekannte Kapazität, Leistungsaufnahme und Restorebelege werden als unbekannt ausgewiesen. Übersicht zählt tatsächlich registrierte, einzeln freigegebene Quellen/Ziele und vollständig autorisierte Pläne; keine angeblich geschützten Workloads. Die bisherigen über Policies verbundenen Ressourcen bleiben ein internes Modell, nicht mehr die einzige sichtbare Inventarzahl.

## Do's and Don'ts

- **Do:** Nur Zustände zeigen, die der Server kennt. Fehlt etwas, Punkt und Link nennen; fehlt nichts, keinen Hinweis zeigen.
- **Do:** Rechte, Tabellen, Fehler und Formulare über dieselben Go-Pakete und Templates führen.
- **Don't:** Secretwerte, Schlüssel oder Tokens in Screenshots, URLs oder Diagnoseausgaben zeigen.
- **Don't:** Fehlende Backends durch klickbare Scheinaktionen oder erfolgreiche Demodaten ersetzen.

## v1-Oberfläche — 27. Dezember 2026

Justus hat den Entwurf mit Kopffläche als v1-Oberfläche gewählt (#54). Er ersetzt die seitliche Navigation, die zehn Farbpaletten und die gerahmten Datenflächen. Schriftauslieferung und Sicherheitsbewertung stehen in der [Entscheidung](docs/architecture/2026-12-27-ui-v1-shell.md). Die folgenden älteren Abschnitte gelten weiter für Verhalten und Verträge; wo sie Aussehen beschreiben, gehen die Abschnitte oben vor.

## Approved evolution — 28 October 2026

Der Nutzer verwirft den bisherigen hellen technischen Zwischenstand als Produktziel und verlangt moderne Backup-/Applianceinformation, Englisch und Dark Mode. Die [Entscheidung](docs/architecture/2026-10-28-localized-console.md) begründet diese systemweite Anpassung; ältere Screenshots sind historisch. Dark/Light/System verwenden denselben Tokenowner und dieselben Komponenten. Der Browser prüft Hintergrundfarben, beide Sprachen/Themes und Kontraste. Keine japanische Locale oder Japan-Marktanpassung im aktuellen Auftrag.

## Product correction — 28 October 2026

Der Nutzer hat auch die erste dunkle Überarbeitung hinsichtlich Gestaltung und Funktion als unzureichend zurückgewiesen. Aktueller Arbeitsvertrag: [Backup-Arbeitsbereich](docs/architecture/2026-10-28-backup-workspace.md). Schwerpunkt sind echte persistente Arbeitsobjekte und navigierbare Details statt großer Karten mit technischen Negativaussagen. Darstellungswahl liegt in einer nativen details-Disclosure, die Escape oder ein Klick daneben schließt; kein blockierender Dialog. Die Quelle/Ziel/Plan-Formulare sind reale Metadatenkonfiguration, keine vorgetäuschte Agent-/Backendanbindung. Diese Richtung ist umgesetzt und geprüft, noch keine Nutzerabnahme des Designs.

## Jobpools — 29 October 2026

Jobpools verwenden denselben Formular-/Listen-/Detailowner. Die zusätzliche Formularvariante ist eine native Checkboxgruppe im fieldset mit legend, mindestens 44px hohen Labels, sichtbaren Fehlern und erhaltenen ausgewählten Werten. Dies ist Planzusammenstellung, keine Bulkaktion auf einer Tabelle. Checkboxänderungen verwenden denselben Schutz ungespeicherter Eingaben. „Jobpools“ steht für Administratoren zwischen Plänen und Aufträgen; Poolzeitplan ersetzt die aktive Einzelterminanzeige auch im Arbeitsbereich. CPU/RAM/PSI/Netz sind konfigurierbare Zulassungsgrenzen, keine erfundenen Liveanzeigen. Getrennte Angaben für wartende/aktive Jobs, Startfenster und Rückstand. Keine Behauptung gemessener Wattstunden oder aktivierter Hostübergänge.

## Restoreformulare — 1 November 2026

Die vorhandene Formkomponente erhält eine literale Mehrzeilenauswahl und eine Read-only-Vorschau. Textareas verwenden dieselben Hintergrund-/Text-/Rand-/Fokus-/Radius-/Abstandstokens, sechs Zeilen, resize:none und automatisches Wachstum bis zur gemeinsamen 30rem-Grenze mit eigenem zugänglichem Scrollbereich. Die Vorschau zeigt opake Kennungen und kanonische Pfade; keine neuen Farben, Fonts, Overlays oder Erfolgssignale. Bestätigte Anlage navigiert auf das gespeicherte Auftragsdetail. Die Abfolge Auswahl → Vorschau → Auftrag folgt dem [Restorevertrag](docs/architecture/2026-11-01-browser-restore-flow.md).

## Dateikatalog — 2 November 2026

Der Katalog ist eine Variante der gemeinsamen Restoreform: breite, natürlich im Dokument scrollende Formularfläche, dieselben Fakten-/Status-/Button-/Unsavedowner. Die Dateitabelle zeigt höchstens 25 direkte Einträge mit Name, Typ, Größe und UTC-mtime; nur sie hat bei schmaler Breite horizontales Scrollen (44rem Mindestbreite), keine Höhenbeschränkung des Formulars oder der Seite. Kein neues Farbsystem. Öffnen/Hinzufügen sind beschriftete native POSTbuttons; Auswahl ist eine darunter sichtbare minimale Liste mit Entfernen und anschließender Übernahme in die bestehende Vorbereitung. Keine Tabellen-Bulk-/All-results-Auswahl. Lange Literalnamen umbrechen, Zeit/Größe bleiben lesbar. Pending/abgelaufen/leer sind textlich verschieden. Die [Entscheidung](docs/architecture/2026-11-02-browser-catalog-flow.md) bindet Navigation und Berechtigungen; neue Auswahl ist keine Startfreigabe.

Katalogdetails sind als optionale FactsLabel-Disclosure der gemeinsamen Form standardmäßig geschlossen, damit Dateiliste und Auswahl zuerst erreichbar sind. Native summary übernimmt Tastatur und Zustand; Kennungen/Zeiten bleiben bei Bedarf sichtbar, ohne neue Overlaykomponente.

## Updates — 27 December 2026

Die Seite „Updates“ zeigt immer nur den nächsten möglichen Schritt als Hauptknopf. Das Hochladen tritt daneben als `secondary` zurück. Während der Arbeit ersetzt eine nummerierte Schrittliste (`update-steps`, Kästchen wie in der Ersteinrichtung) die Knöpfe: erledigt mit Haken, laufend mit kräftigem Rahmen, Schriftgewicht und `aria-current="step"`, also nicht nur durch Farbe. Das Dateifeld ist das native Element mit den gemeinsamen Rand- und Flächentokens.

## Dienste — 27 December 2026

Eine Tabelle mit fester Reihenfolge: Dienst, Zustand als Wort, seit wann, Aktionen. Farbe trägt nur der Fehler. Automatische Neustarts stehen unter dem Zustand, sobald es welche gab. „Neu starten“ ist eine Nebenaktion je Zeile und führt immer über eine Rückfrage. Dienste ohne Neustart zeigen keinen gesperrten Knopf.

## Zertifikate — 27 December 2026

Eine Tabelle: Name, Zustand, gültig bis, Erneuerung, Aktionen. „Erneuern“ steht nur in der Zeile, die sich hier erneuern lässt; die Zertifizierungsstelle hat stattdessen „Herunterladen“. Wartet ein neues Zertifikat auf den Neustart, steht das als Hinweis darüber und in der Zeile. Das Formular mit dem Schlüssel vom Papier ist ein eigener Abschnitt am Ende.

## Diagnose — 27 December 2026

Ein Knopf „Erstellen und ansehen“, danach die Anzahl je Teil und der vollständige Inhalt in einem scrollbaren Feld mit fester Höhe. „Herunterladen“ mit Größe ist erst dann die Hauptaktion.

## Konfiguration — 27 December 2026

Die Seite „Konfiguration“ hat drei Bereiche: die Sicherungsdatei, die Prüfung des Papierschlüssels und das Zurückspielen. Liegt eine fertige Datei bereit, ist „Herunterladen“ mit Größe der Hauptknopf und „Neu erstellen“ tritt als `secondary` zurück. Während der Helfer arbeitet, steht dort nur der Zustand und „Aktualisieren“. Die Übersicht führt einen offenen Punkt mit Link, solange keine aktuelle Datei heruntergeladen wurde.

Der Bereich „Automatische Kopien“ steht zuletzt: letzte Kopie, Anzahl auf dem Gerät und im Pool, darunter ein Select mit Zeitpunkt, Ort und Größe, der Papierschlüssel und „Kopie prüfen“ als `secondary`. Während ein anderer Schritt des Zurückspielens offen ist, fehlt das Formular.

Der Bereich „Konfiguration zurückspielen“ zeigt immer nur einen Schritt: Hochladen, Prüfung läuft, Ansicht der geprüften Datei oder laufender Tausch. In der Ansicht stehen Gerät, Zeitpunkt, letztes Backup, Rechner und Konten als Faktenliste, eine andere Adresse und das Ersetzen des bisherigen Stands als `notice`. „Zurückspielen“ ist der Hauptknopf, „Verwerfen“ tritt als `secondary` zurück. Warten Rechner nach dem Zurückspielen auf ihre Freigabe, steht „Rechner freigeben“ als erster Bereich der Seite: Tabelle mit letztem Backup und einem Kästchen „Gesperrt lassen“ je Rechner, ein Knopf.

## Benachrichtigungen — 27 December 2026

Die Seite „Benachrichtigungen“ beginnt mit der Regeltabelle: eine Zeile je Ereignis, eine Spalte je Weg. Die Kästchen haben eine Fläche von 44 px (`tick`). Darunter stehen Mail und Webhook nebeneinander, schmal untereinander. Über jedem Formular steht der Zustand des Weges. Testen und Entfernen erscheinen erst, wenn der Weg gespeichert ist.

## Speicherseite der Appliance — 27 December 2026

Auf der Appliance heißen die Platten nach ihrem Platz im Pool (s0 bis s7), und statt des Modells steht die Seriennummer. Solange der Pool angelegt wird, steht dort „Pool wird angelegt“ und kein Alarm. Fehlt eine Angabe, fehlt sie auch auf der Seite; es gibt keinen geschätzten Wert.

## Aufteilung des Pools — 30 December 2026

`pool_layout.html` mit eigenem CSS und JavaScript, ausgeliefert zusammen mit `app.css` und `app.js`. Links die freien Platten, nach Größe gruppiert und zuklappbar, rechts die EC-Level als Radiogruppe: je Zeile EC-Level, Daten+Parität, nutzbarer Speicher mit Anteil und Balken, erlaubte Ausfälle. Warnungen stehen sichtbar unter ihrer Zeile in Warnfarbe. „Platten je Gruppe“ erscheint nur, wenn es mehrere Möglichkeiten gibt, die Suche ab 13 Platten. Die Leiste mit Anzahl, EC-Level und nutzbarem Speicher bleibt am unteren Rand stehen, schmal über den Hauptpunkten; `scroll-padding-bottom` hält den Fokus darüber frei. Der Plan steht darunter, je Gruppe eine zuklappbare Tabelle. Ändert sich die Auswahl, verschwindet der alte Plan.
