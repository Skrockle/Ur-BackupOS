---
version: alpha
name: Ur-BackupOS
description: "Eine zweisprachige Betriebsleitwarte für Aufträge, Speicher, Energie und belegte Zustände."
colors:
  primary: "#69D7D0"
  navy: "#101F2D"
  background: "#0D1822"
  surface: "#172733"
  text: "#E3EDF4"
  muted: "#A5B8C8"
  border: "#3A4E5E"
  danger: "#F29A9A"
  warning: "#F2B66D"
  warning-bg: "#30271D"
  error-bg: "#35232A"
  focus: "#8EE9E2"
  scroll-thumb: "#718B9F"
  scroll-track: "#14232F"
  scroll-hover: "#A5B8C8"
  scroll-active: "#E3EDF4"
  on-primary: "#0D2427"
  on-danger: "#35161B"
  nav-text: "#E3EDF4"
typography:
  sans:
    fontFamily: '"Aptos","Segoe UI",sans-serif'
  mono:
    fontFamily: '"SFMono-Regular","Consolas",monospace'
rounded:
  sm: "0.25rem"
  md: "0.5rem"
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

Eine technische Betriebsleitwarte: Aufträge und Handlungsbedarf stehen zuerst, gefolgt von Speicher, Energie und unabhängigen Nachweisen. Signatur ist das ruhige Energiepanel mit türkisfarbener Kante innerhalb einer schieferblauen Arbeitsfläche; Amber ergänzt Türkis als warmer Gegenpol. Kennzahlen stammen ausschließlich aus dem autorisierten Zustand.

### Product context and register

Deutsche Administratoren, Backupoperatoren und Prüfer bedienen eine Backup-Appliance, auch unter Störung. Nutzerauftrag und REQ-UI-001–003 begründen den Produktregister; ein geografischer Absatzmarkt ist nicht festgelegt. Gleichwertige UI-Sprachen de-DE/en, Zeitangaben ausdrücklich UTC. Sprachwahl überschreibt die unterstützte Browserpräferenz; Deutsch ist Fallback. Desktop mit schmaler Vergleichsansicht ab 360 CSS-Pixeln. Signatur ist die Betriebsübersicht; Formulare und Tabellen bleiben vertraut und ruhig. Keine Marketinghelden, Neonflächen, erfundenen Datengrafiken oder grünen Backupversprechen. Domain-/Sprachreview durch Projektbetreiber vor Betriebsfreigabe.

Tokenmodell B: `internal/server/web/app.css` ist die kanonische Laufzeitquelle. Frontmatter spiegelt die gleichnamigen Variablen. `colors.X` → `--color-X`, `typography.X.fontFamily` → `--font-X`, `rounded.X` → `--radius-X`, `spacing.X` → `--space-X`; Ausnahme `spacing.page-max` → `--page-max`. Keine Frameworkadapter oder externen Fonts. Browserprüfung verifiziert berechnete Farben und Fokus; Änderungen an globalen Werten müssen dieses Dokument mitändern.

## Colors

Dunkles Schieferblau bildet Kopfleiste, Hintergrund und abgestufte Arbeitsflächen. Türkis bezeichnet Navigation und Bedienaktionen; komplementäres Amber hebt Handlungsbedarf hervor. Dunkel ist die Voreinstellung. Helles Theme und Systemprofil verwenden dieselben semantischen Tokens. Warnungen verwenden warning/warning-bg, irreversible Widerrufe danger/error-bg. Farbe trägt nie allein die Bedeutung; Text nennt Zustand und Folgen. Fokus verwendet focus mit drei Pixeln und Abstand. Erzwungene Systemfarben behalten ihren Kontrast. `on-primary`, `on-danger` und `nav-text` sind explizite Kontrastvordergründe. Die kanonischen hellen Überschreibungen stehen im selben CSS bei `[data-theme=light]`, dieselben Werte im systemabhängigen Mediaquery; keine seitenweisen Themeadapter. Ein Wechsel wirkt sofort ohne Fachzustandsänderung.

## Typography

Lokaler Sans-Stack für deutsche Texte, Mono für technische IDs, Sequenzen und kleine Register. Grundtext 1rem/1.55, Tabellen .8rem, technische Erstspalte .8rem. Überschriften 1.7–2.25rem mit engerem Lauf. Systemfonts vermeiden Nachladen und Layoutsprünge. Werte werden nicht abgeschnitten; lange IDs umbrechen, Tabellen bleiben horizontal zugänglich. Keine japanische Lokalisierung im aktuellen Umfang.

## Layout

90rem Maximalbreite, 232px Navigation links, flexible Inhaltsbreite. 76px Kopf, 2rem Abschnittsrhythmus. Unter 800px Navigation als umbrechende Zeile, Inhalte einspaltig. Tabellen scrollen horizontal mit sichtbaren Scrollleisten, ohne verlorene Spalten. Bestätigungsformulare maximal 46rem. Nicht klebende Kopf-/Navigationselemente verdecken keinen Tastaturfokus.

## Elevation & Depth

Hierarchie durch Flächen, Abstände und einpixelige Trennlinien. Keine verschachtelten Kartenstapel, Overlays, Schatten oder Unschärfe. Hover zeigt einen Innenrand am Button. Vier kompakte Auftragskennzahlen stehen über dem zweispaltigen Betriebsraster; unter 1100px werden Panels einspaltig, unter 800px Kennzahlen zweispaltig.

## Shapes

sm für Buttons/Felder, md für Daten- und Formularflächen. Rechteckige Datenstruktur; keine Pillen für jede Zahl. Trennlinien ordnen Zeilen. Die kleine Markenfläche verwendet dieselbe reduzierte Kantensprache.

## Components

### Foundational visual states

Default/hover/focus-visible/active liegen in gemeinsamen CSS-Regeln. Ausgewählte Navigation nutzt aria-current und linke Linie. Busy setzt aria-busy und deaktiviert ausschließlich Submit. Fehlerbanner bleiben dauerhaft mit role=alert und Fokus. Erfolgszustände stammen aus bestätigtem Backendzustand; leere Listen haben erklärenden Text. Read-only benennt Ursache. Keine künstlichen Ladezustände: komplette Seitennavigation nutzt den Browser, Formulare behalten ihre Breite und Originalbeschriftung; aria-busy und ein lokalisiertes zugängliches „Wird verarbeitet …“ kennzeichnen die laufende Anfrage.

### Buttons and actions

Primary türkis bzw. petrol im hellen Theme; Secondary Themefläche mit Rand; irreversibler Widerruf rot auf eigener Vorschauseite mit sicherem Abbrechen zuerst. Mindestens 44px Höhe. Keine Icon-only-Aktionen. Identitätswiderruf ist der einzige Domainwrite und verlangt exakte ID-Bestätigung.

### Navigation and data display

Gemeinsames Template für alle Seiten. Statische Hauptnavigation, Hauptüberschrift und eindeutiger Dokumenttitel. Listen maximal 25 Einträge pro Seite, URL enthält ausschließlich öffentliche ID-Präfixsuche und Seitennummer. Serverseitiger Scopefilter vor Zählung und Pagination. Keine Zeilenauswahl oder Bulkaktionen. Auditströme zeigen UTC und feste Aktionsnamen; keine Secretwerte.

### Forms and overlays

Native Go-Formulare mit novalidate, sichtbaren Labels und serverseitiger Validierung. Fehlertext bleibt app-eigen; keine alert/confirm/prompt-Aufrufe. Keine Select-, Date-, Datei- oder Secretfelder in diesem Block. Locale- und Themeauswahl sind native Schaltflächen mit aria-pressed und festen erlaubten Werten; auf der Widerrufsbestätigung ausgeblendet, damit Eingaben nicht durch Sprachwechsel verloren gehen. Bestätigung erfolgt als eigene Seite statt Modal; dies ist die gemeinsame Variante für den aktuellen Sicherheitsworkflow. Keine Toasts: persistentes Banner oder tatsächlicher neuer Listenstatus.

### Iconography

Textlabels, einfache ergänzende Navigationsglyphen und kleines typografisches U/-Markenzeichen. Keine Iconbibliothek oder externen Bildrequests erforderlich. Navigationsglyphen sind aria-hidden und tragen keine alleinige Bedeutung.

### Motion

Keine animierten Übergänge. Reduced-motion behält sofortige Navigation. Keine zählenden Kennzahlen oder Statusanimationen. Busy ist ein klarer Textzustand und kein dekorativer Spinner.

### Content and data visualization

Sachliche deutsche und englische Verben, Datum dd.MM.yyyy HH:mm:ss bzw. dd Mon yyyy HH:mm:ss, immer UTC. Zahlen gruppieren nach aktiver Sprache. Der gemeinsame Go-Katalog `internal/server/web/messages.en.json` übersetzt feste deutsche Quelltexte, einschließlich Handlerfehler und Bedienhilfen. Interne Rollen-/Aktions-/Zustandskennungen bleiben unverändert nachvollziehbar. „Bestätigt“ bezieht sich auf Auditquittung, niemals automatisch auf Backup oder Restore. Unbekannte Kapazität, Leistungsaufnahme und Restorebelege werden als unbekannt ausgewiesen. Quellen-/Zielzahlen zählen ausschließlich über autorisierte Pläne verbundene Objekte, keine angeblich geschützten Workloads.

## Do's and Don'ts

- **Do:** Verwaltungsverfügbarkeit und nachgewiesene Backupfreigabe getrennt zeigen.
- **Do:** Rechte, Tabellen, Fehler und Formulare über dieselben Go-Pakete und Templates führen.
- **Don't:** Secretwerte, Schlüssel oder Tokens in Screenshots, URLs oder Diagnoseausgaben zeigen.
- **Don't:** Fehlende Backends durch klickbare Scheinaktionen oder erfolgreiche Demodaten ersetzen.

## Approved evolution — 28 October 2026

Der Nutzer verwirft den bisherigen hellen technischen Zwischenstand als Produktziel und verlangt moderne Backup-/Applianceinformation, Englisch und Dark Mode. Die [Entscheidung](docs/architecture/2026-10-28-localized-console.md) begründet diese systemweite Anpassung; ältere Screenshots sind historisch. Dark/Light/System verwenden denselben Tokenowner und dieselben Komponenten. Der Browser prüft Hintergrundfarben, beide Sprachen/Themes und Kontraste. Keine japanische Locale oder Japan-Marktanpassung im aktuellen Auftrag.
