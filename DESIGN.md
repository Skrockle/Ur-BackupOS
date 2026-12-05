---
version: alpha
name: Ur-BackupOS
description: "Eine zweisprachige Betriebsleitwarte für Aufträge, Speicher, Energie und belegte Zustände."
colors:
  primary: "#78DACE"
  navy: "#10151D"
  background: "#11151C"
  surface: "#1B212B"
  text: "#E8EEF5"
  muted: "#A4B0C0"
  border: "#394555"
  danger: "#F6A4A4"
  warning: "#EFB371"
  warning-bg: "#30291F"
  error-bg: "#36242B"
  focus: "#9FE9DF"
  scroll-thumb: "#7A8CA4"
  scroll-track: "#161C25"
  scroll-hover: "#A4B0C0"
  scroll-active: "#E8EEF5"
  on-primary: "#0D2427"
  on-danger: "#35161B"
  nav-text: "#E8EEF5"
  nav-warning: "#EFB371"
typography:
  sans:
    fontFamily: '"Aptos","Segoe UI",sans-serif'
  mono:
    fontFamily: '"SFMono-Regular","Consolas",monospace'
rounded:
  sm: "0.125rem"
  md: "0"
spacing:
  sm: "0.5rem"
  md: "1rem"
  lg: "1.5rem"
  section: "2rem"
  page-max: "90rem"
components:
  button:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    rounded: "{rounded.sm}"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
  table:
    backgroundColor: "{colors.background}"
    textColor: "{colors.muted}"
  banner-warning:
    backgroundColor: "{colors.warning-bg}"
    textColor: "{colors.text}"
  banner-error:
    backgroundColor: "{colors.error-bg}"
    textColor: "{colors.text}"
  navigation-warning:
    textColor: "{colors.nav-warning}"
  navigation:
    backgroundColor: "{colors.navy}"
    textColor: "{colors.nav-text}"
  input-focus-ring:
    backgroundColor: "{colors.focus}"
  divider:
    backgroundColor: "{colors.border}"
  warning-border:
    backgroundColor: "{colors.warning}"
  danger-button:
    backgroundColor: "{colors.danger}"
    textColor: "{colors.on-danger}"
  scrollbar-thumb:
    backgroundColor: "{colors.scroll-thumb}"
  scrollbar-track:
    backgroundColor: "{colors.scroll-track}"
  scrollbar-thumb-hover:
    backgroundColor: "{colors.scroll-hover}"
  scrollbar-thumb-active:
    backgroundColor: "{colors.scroll-active}"
---

# Ur-BackupOS Design System

## Overview

### Creative North Star

Ein Backup-Arbeitsbereich: Quellen, Ziele und Pläne bilden die Hauptnavigation. Die Übersicht zeigt registrierte Objekte und echte wartende/laufende Aufträge. Signatur sind direkt navigierbare Planzeilen mit Quelle → Ziel und täglichem Termin; eine schmale rechte Betriebsspalte ordnet Einrichtung und Energie ein. Graphit und zurückhaltendes Türkis schaffen Ruhe, warmer Amber kennzeichnet ausstehende Schritte. Keine dekorativen Erfolgsgrafiken.

### Product context and register

Deutsche Administratoren, Backupoperatoren und Prüfer bedienen eine Backup-Appliance, auch unter Störung. Nutzerauftrag und REQ-UI-001–003 begründen den Produktregister; ein geografischer Absatzmarkt ist nicht festgelegt. Gleichwertige UI-Sprachen de-DE/en, Zeitangaben ausdrücklich UTC. Sprachwahl überschreibt die unterstützte Browserpräferenz; Deutsch ist Fallback. Desktop mit schmaler Vergleichsansicht ab 360 CSS-Pixeln. Signatur ist die Betriebsübersicht; Formulare und Tabellen bleiben vertraut und ruhig. Keine Marketinghelden, Neonflächen, erfundenen Datengrafiken oder grünen Backupversprechen. Domain-/Sprachreview durch Projektbetreiber vor Betriebsfreigabe.

Tokenmodell B: `internal/server/web/app.css` ist die kanonische Laufzeitquelle. Frontmatter spiegelt die gleichnamigen Variablen. `colors.X` → `--color-X`, `typography.X.fontFamily` → `--font-X`, `rounded.X` → `--radius-X`, `spacing.X` → `--space-X`; Ausnahme `spacing.page-max` → `--page-max`. Keine Frameworkadapter oder externen Fonts. Browserprüfung verifiziert berechnete Farben und Fokus; Änderungen an globalen Werten müssen dieses Dokument mitändern.

## Colors

Dunkles Graphit mit leichtem Blaustich bildet Kopfleiste, Hintergrund und abgestufte Arbeitsflächen. Türkis bezeichnet Navigation und Bedienaktionen; komplementäres Amber hebt Handlungsbedarf hervor. Dunkel ist die Voreinstellung. Helles Theme und Systemprofil verwenden dieselben semantischen Tokens. Warnungen verwenden warning/warning-bg, irreversible Widerrufe danger/error-bg. Farbe trägt nie allein die Bedeutung; Text nennt Zustand und Folgen. Fokus verwendet focus mit drei Pixeln und Abstand. Erzwungene Systemfarben behalten ihren Kontrast. `on-primary`, `on-danger` und `nav-text` sind explizite Kontrastvordergründe. Die kanonischen hellen Überschreibungen stehen im selben CSS bei `[data-theme=light]`, dieselben Werte im systemabhängigen Mediaquery; keine seitenweisen Themeadapter. Ein Wechsel wirkt sofort ohne Fachzustandsänderung.

## Typography

Lokaler Sans-Stack für deutsche Texte, Mono für technische IDs, Sequenzen und kleine Register. Grundtext 1rem/1.55, Tabellen .8rem, technische Erstspalte .8rem. Überschriften 1.7–2.25rem mit engerem Lauf. Systemfonts vermeiden Nachladen und Layoutsprünge. Werte werden nicht abgeschnitten; lange IDs umbrechen, Tabellen bleiben horizontal zugänglich. Keine japanische Lokalisierung im aktuellen Umfang.

## Layout

90rem Maximalbreite, 232px Navigation links, flexible Inhaltsbreite. 76px Kopf, 2rem Abschnittsrhythmus. Unter 800px Navigation als umbrechende Zeile, Inhalte einspaltig. Tabellen scrollen horizontal mit sichtbaren Scrollleisten, ohne verlorene Spalten. Bestätigungsformulare maximal 46rem. Nicht klebende Kopf-/Navigationselemente verdecken keinen Tastaturfokus.

## Elevation & Depth

Hierarchie durch Flächen, Abstände und einpixelige Trennlinien. Keine verschachtelten Kartenstapel, Overlays, Schatten oder Unschärfe. Hover zeigt einen Innenrand am Button. Vier kompakte Objekt-/Auftragskennzahlen stehen über dem Arbeitsraster aus Hauptspalte und Betriebsspalte. Unter 1000px wechseln die Spalten in den Dokumentfluss, unter 800px sind Kennzahlen zweispaltig. Formulare behalten natürliche Höhe; kein Tabellen-Viewport beschneidet Eingaben.

## Shapes

Redesign Schritt 2 (#54): eckig und flach. `rounded.sm` 2px nur für Buttons/Felder, `rounded.md` 0. Datenflächen sind Rechtecke mit einpixeliger Linie; Panels im Arbeitsbereich haben einen Titelbalken (`surface-2`, abgeleitet per `color-mix` aus `text` und `surface`). Kennzahlen bilden einen zusammenhängenden Streifen. Auftragszustände erscheinen als quadratischer Marker plus Text. Beschriftungen in normaler Schreibweise, keine Großbuchstaben mit Sperrung, Schriftstärken bis 600. Mindesthöhe 44px für Bedienelemente bleibt (UX-Vertrag).

sm für Buttons/Felder, md für Daten- und Formularflächen. Rechteckige Datenstruktur; keine Pillen für jede Zahl. Trennlinien ordnen Zeilen. Die typografische Marke ur· BackupOS und gemeinsame eingebettete SVG-Linienicons verwenden dieselbe reduzierte Kantensprache.

## Components

### Foundational visual states

Default/hover/focus-visible/active liegen in gemeinsamen CSS-Regeln. Ausgewählte Navigation nutzt aria-current und linke Linie. Busy setzt aria-busy und deaktiviert ausschließlich Submit. Fehlerbanner bleiben dauerhaft mit role=alert und Fokus. Erfolgszustände stammen aus bestätigtem Backendzustand; leere Listen haben erklärenden Text. Read-only benennt Ursache. Keine künstlichen Ladezustände: komplette Seitennavigation nutzt den Browser, Formulare behalten ihre Breite und Originalbeschriftung; aria-busy und ein lokalisiertes zugängliches „Wird verarbeitet …“ kennzeichnen die laufende Anfrage.

### Buttons and actions

Primary türkis bzw. petrol im hellen Theme; Secondary Themefläche mit Rand; irreversibler Widerruf rot auf eigener Vorschauseite mit sicherem Abbrechen zuerst. Mindestens 44px Höhe. Keine Icon-only-Aktionen. Identitätswiderruf verlangt exakte ID-Bestätigung. Registrierung von Quelle/Ziel/Plan bestätigt ausschließlich öffentliche Metadaten und Audit atomar; keine Backend- oder Hostaktion. Formulare zeigen Feldfehler mit Hinweisen und erhalten alle Werte.

### Navigation and data display

Gemeinsames Template für alle Seiten. Nach Aufgaben gruppierte Hauptnavigation, Hauptüberschrift und eindeutiger Dokumenttitel. Übersicht → Inventar → Detail → Anlage sind dieselben gemeinsamen Owner. Quellen, Sicherungsziele und Backuppläne besitzen echte persistente Formulare. Keine wirkungslosen Anlegen-/Restoreknöpfe. Listen maximal 25 Einträge pro Seite, URL enthält ausschließlich öffentliche ID-Präfixsuche und Seitennummer. Serverseitiger Scopefilter vor Zählung und Pagination. Keine Zeilenauswahl oder Bulkaktionen. Auditströme zeigen UTC und feste Aktionsnamen; keine Secretwerte.

### Forms and overlays

Native Go-Formulare mit novalidate, sichtbaren Labels und serverseitiger Validierung. Fehlertext bleibt app-eigen; keine alert/confirm/prompt-Aufrufe. Native Selects für Plattform/Zieltyp und vorhandene Quellen/Ziele akzeptieren ausdrücklich OS-eigene Popupgeometrie. Uhrzeit ist ein validiertes Textfeld mit explizitem HH:MM-Format und IANA-Zone, kein Datepicker. Keine Datei-/Secretfelder. Locale- und Themeauswahl sind native Schaltflächen mit aria-pressed und festen erlaubten Werten; auf der Widerrufsbestätigung ausgeblendet, damit Eingaben nicht durch Sprachwechsel verloren gehen. Identitätswiderruf bleibt eine eigene Bestätigungsseite. Ungespeicherte Konfigurationsformulare verwenden ein gemeinsames natives HTML-dialog mit app-eigenem Text, initialem Fokus auf Weiterbearbeiten, nativer Fokusfalle/inertem Hintergrund, Escape und Fokusrestauration. Browser-beforeunload ist ausschließlich der erlaubte Rückfall beim tatsächlichen Seitenverlassen. Keine Toasts: persistentes Banner oder tatsächlicher neuer Listenstatus.

### Iconography

Textlabels, eingebettete gemeinsame SVG-Linienicons und die typografische ur·-Marke. Keine Iconbibliothek oder externen Bildrequests erforderlich. Navigationsicons sind aria-hidden und tragen keine alleinige Bedeutung.

### Motion

Keine animierten Übergänge. Reduced-motion behält sofortige Navigation. Keine zählenden Kennzahlen oder Statusanimationen. Busy ist ein klarer Textzustand und kein dekorativer Spinner.

### Content and data visualization

Sachliche deutsche und englische Verben, Datum dd.MM.yyyy HH:mm:ss bzw. dd Mon yyyy HH:mm:ss, immer UTC. Zahlen gruppieren nach aktiver Sprache. Der gemeinsame Go-Katalog `internal/server/web/messages.en.json` übersetzt feste deutsche Quelltexte, einschließlich Handlerfehler und Bedienhilfen. Interne Rollen-/Aktions-/Zustandskennungen bleiben unverändert nachvollziehbar. „Bestätigt“ bezieht sich auf Auditquittung, niemals automatisch auf Backup oder Restore. Unbekannte Kapazität, Leistungsaufnahme und Restorebelege werden als unbekannt ausgewiesen. Übersicht zählt tatsächlich registrierte, einzeln freigegebene Quellen/Ziele und vollständig autorisierte Pläne; keine angeblich geschützten Workloads. Die bisherigen über Policies verbundenen Ressourcen bleiben ein internes Modell, nicht mehr die einzige sichtbare Inventarzahl.

## Do's and Don'ts

- **Do:** Verwaltungsverfügbarkeit und nachgewiesene Backupfreigabe getrennt zeigen.
- **Do:** Rechte, Tabellen, Fehler und Formulare über dieselben Go-Pakete und Templates führen.
- **Don't:** Secretwerte, Schlüssel oder Tokens in Screenshots, URLs oder Diagnoseausgaben zeigen.
- **Don't:** Fehlende Backends durch klickbare Scheinaktionen oder erfolgreiche Demodaten ersetzen.

## Approved evolution — 28 October 2026

Der Nutzer verwirft den bisherigen hellen technischen Zwischenstand als Produktziel und verlangt moderne Backup-/Applianceinformation, Englisch und Dark Mode. Die [Entscheidung](docs/architecture/2026-10-28-localized-console.md) begründet diese systemweite Anpassung; ältere Screenshots sind historisch. Dark/Light/System verwenden denselben Tokenowner und dieselben Komponenten. Der Browser prüft Hintergrundfarben, beide Sprachen/Themes und Kontraste. Keine japanische Locale oder Japan-Marktanpassung im aktuellen Auftrag.

## Product correction — 28 October 2026

Der Nutzer hat auch die erste dunkle Überarbeitung hinsichtlich Gestaltung und Funktion als unzureichend zurückgewiesen. Aktueller Arbeitsvertrag: [Backup-Arbeitsbereich](docs/architecture/2026-10-28-backup-workspace.md). Schwerpunkt sind echte persistente Arbeitsobjekte und navigierbare Details statt großer Karten mit technischen Negativaussagen. Darstellungswahl liegt kompakt in einer nativen details-Disclosure; kein blockierender Dialog. Die Quelle/Ziel/Plan-Formulare sind reale Metadatenkonfiguration, keine vorgetäuschte Agent-/Backendanbindung. Diese Richtung ist umgesetzt und geprüft, noch keine Nutzerabnahme des Designs.

## Jobpools — 29 October 2026

Jobpools verwenden denselben Formular-/Listen-/Detailowner. Die zusätzliche Formularvariante ist eine native Checkboxgruppe im fieldset mit legend, mindestens 44px hohen Labels, sichtbaren Fehlern und erhaltenen ausgewählten Werten. Dies ist Planzusammenstellung, keine Bulkaktion auf einer Tabelle. Checkboxänderungen verwenden denselben Schutz ungespeicherter Eingaben. Administratornavigation „Jobpools“ zwischen Plänen und Aufträgen; Poolzeitplan ersetzt die aktive Einzelterminanzeige auch im Arbeitsbereich. CPU/RAM/PSI/Netz sind konfigurierbare Zulassungsgrenzen, keine erfundenen Liveanzeigen. Getrennte Angaben für wartende/aktive Jobs, Startfenster und Rückstand. Keine Behauptung gemessener Wattstunden oder aktivierter Hostübergänge.

## Restoreformulare — 1 November 2026

Die vorhandene Formkomponente erhält eine literale Mehrzeilenauswahl und eine Read-only-Vorschau. Textareas verwenden dieselben Hintergrund-/Text-/Rand-/Fokus-/Radius-/Abstandstokens, sechs Zeilen, resize:none und automatisches Wachstum bis zur gemeinsamen 30rem-Grenze mit eigenem zugänglichem Scrollbereich. Die Vorschau zeigt opake Kennungen und kanonische Pfade; keine neuen Farben, Fonts, Overlays oder Erfolgssignale. Bestätigte Anlage navigiert auf das gespeicherte Auftragsdetail. Die Abfolge Auswahl → Vorschau → Auftrag folgt dem [Restorevertrag](docs/architecture/2026-11-01-browser-restore-flow.md).

## Dateikatalog — 2 November 2026

Der Katalog ist eine Variante der gemeinsamen Restoreform: breite, natürlich im Dokument scrollende Formularfläche, dieselben Fakten-/Status-/Button-/Unsavedowner. Die Dateitabelle zeigt höchstens 25 direkte Einträge mit Name, Typ, Größe und UTC-mtime; nur sie hat bei schmaler Breite horizontales Scrollen (44rem Mindestbreite), keine Höhenbeschränkung des Formulars oder der Seite. Kein neues Farbsystem. Öffnen/Hinzufügen sind beschriftete native POSTbuttons; Auswahl ist eine darunter sichtbare minimale Liste mit Entfernen und anschließender Übernahme in die bestehende Vorbereitung. Keine Tabellen-Bulk-/All-results-Auswahl. Lange Literalnamen umbrechen, Zeit/Größe bleiben lesbar. Pending/abgelaufen/leer sind textlich verschieden. Die [Entscheidung](docs/architecture/2026-11-02-browser-catalog-flow.md) bindet Navigation und Berechtigungen; neue Auswahl ist keine Startfreigabe.

Katalogdetails sind als optionale FactsLabel-Disclosure der gemeinsamen Form standardmäßig geschlossen, damit Dateiliste und Auswahl zuerst erreichbar sind. Native summary übernimmt Tastatur und Zustand; Kennungen/Zeiten bleiben bei Bedarf sichtbar, ohne neue Overlaykomponente.
