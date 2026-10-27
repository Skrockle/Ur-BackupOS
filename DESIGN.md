---
version: alpha
name: Ur-BackupOS
description: "Eine ruhige Betriebskonsole mit sichtbarer Schutzkette und belegten Zuständen."
colors:
  primary: "#076C73"
  navy: "#172C42"
  background: "#F4F7FA"
  surface: "#FFFFFF"
  text: "#263D50"
  muted: "#536779"
  border: "#C4D0DA"
  danger: "#B33C3C"
  warning: "#925B11"
  warning-bg: "#FFF4DE"
  error-bg: "#FFF0F0"
  focus: "#087C83"
  scroll-thumb: "#718798"
  scroll-track: "#E4EBF0"
  scroll-hover: "#536779"
  scroll-active: "#263D50"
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
    textColor: "{colors.surface}"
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
    textColor: "{colors.surface}"
  input-focus-ring:
    backgroundColor: "{colors.focus}"
  divider:
    backgroundColor: "{colors.border}"
  warning-border:
    backgroundColor: "{colors.warning}"
  danger-button:
    backgroundColor: "{colors.danger}"
    textColor: "{colors.surface}"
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

Eine technische Leitwarte: eine nummerierte Schutzkette zeigt Verwaltungszustand, unabhängigen Nachweis und Backupfreigabe. Jede Stufe besitzt einen tatsächlichen Zustand statt einer dekorativen Erfolgszahl.

### Product context and register

Deutsche Administratoren, Backupoperatoren und Prüfer bedienen eine Backup-Appliance, auch unter Störung. Nutzerauftrag und REQ-UI-001–003 begründen den Produktregister; ein geografischer Absatzmarkt ist nicht festgelegt. Aktive UI-Sprache de-DE, Zeitangaben ausdrücklich UTC. Desktop mit schmaler Vergleichsansicht ab 360 CSS-Pixeln. Signatur ist die Schutzkette; Formulare und Tabellen bleiben vertraut und ruhig. Keine Marketinghelden, Neonflächen, erfundenen Datengrafiken oder grünen Backupversprechen. Domain-/Sprachreview durch Projektbetreiber vor Betriebsfreigabe.

Tokenmodell B: `internal/server/web/app.css` ist die kanonische Laufzeitquelle. Frontmatter spiegelt die gleichnamigen Variablen. `colors.X` → `--color-X`, `typography.X.fontFamily` → `--font-X`, `rounded.X` → `--radius-X`, `spacing.X` → `--space-X`; Ausnahme `spacing.page-max` → `--page-max`. Keine Frameworkadapter oder externen Fonts. Browserprüfung verifiziert berechnete Farben und Fokus; Änderungen an globalen Werten müssen dieses Dokument mitändern.

## Colors

Navy bildet die feste Kopfleiste, Weiß die lesbaren Arbeitsflächen, kühles Hellgrau den Hintergrund. Petrol bezeichnet Navigation und primäre Aktionen. Warnungen verwenden warning/warning-bg, irreversible Widerrufe danger/error-bg. Farbe trägt nie allein die Bedeutung; Text nennt Zustand und Folgen. Fokus verwendet focus mit drei Pixeln und Abstand. Nur helles Theme; erzwungene Systemfarben behalten ihren Kontrast. Kein versteckter Darkmode.

## Typography

Lokaler Sans-Stack für deutsche Texte, Mono für technische IDs, Sequenzen und kleine Register. Grundtext 1rem/1.55, Tabellen .875rem, technische Erstspalte .8rem. Überschriften 1.7–2.5rem mit engerem Lauf. Systemfonts vermeiden Nachladen und Layoutsprünge. Werte werden nicht abgeschnitten; lange IDs umbrechen, Tabellen bleiben horizontal zugänglich. Keine japanische Lokalisierung im aktuellen Umfang.

## Layout

90rem Maximalbreite, 244px Navigation links, flexible Inhaltsbreite. 88px Kopf, 2rem Abschnittsrhythmus. Unter 800px Navigation als umbrechende Zeile, Inhalte einspaltig. Tabellen scrollen horizontal mit sichtbaren Scrollleisten, ohne verlorene Spalten. Bestätigungsformulare maximal 46rem. Nicht klebende Kopf-/Navigationselemente verdecken keinen Tastaturfokus.

## Elevation & Depth

Hierarchie durch Flächen, Abstände und einpixelige Trennlinien. Keine Kartenstapel, Overlays, Schatten oder Unschärfe. Hover zeigt einen Innenrand am Button. Die nummerierte Schutzkette bleibt offen und linear.

## Shapes

sm für Buttons/Felder, md für Daten- und Formularflächen. Rechteckige Datenstruktur; keine Pillen für jede Zahl. Trennlinien ordnen Zeilen. Die kleine Markenfläche verwendet dieselbe reduzierte Kantensprache.

## Components

### Foundational visual states

Default/hover/focus-visible/active liegen in gemeinsamen CSS-Regeln. Ausgewählte Navigation nutzt aria-current und linke Linie. Busy setzt aria-busy und deaktiviert ausschließlich Submit. Fehlerbanner bleiben dauerhaft mit role=alert und Fokus. Erfolgszustände stammen aus bestätigtem Backendzustand; leere Listen haben erklärenden Text. Read-only benennt Ursache. Keine künstlichen Ladezustände: komplette Seitennavigation nutzt den Browser, Formulare ergänzen sichtbares „Wird verarbeitet …“.

### Buttons and actions

Primary petrol; Secondary weiße Fläche mit Rand; irreversibler Widerruf rot auf eigener Vorschauseite mit sicherem Abbrechen zuerst. Mindestens 44px Höhe. Keine Icon-only-Aktionen. Identitätswiderruf ist der einzige Domainwrite und verlangt exakte ID-Bestätigung.

### Navigation and data display

Gemeinsames Template für alle Seiten. Statische Hauptnavigation, Hauptüberschrift und eindeutiger Dokumenttitel. Listen maximal 25 Einträge pro Seite, URL enthält ausschließlich öffentliche ID-Präfixsuche und Seitennummer. Serverseitiger Scopefilter vor Zählung und Pagination. Keine Zeilenauswahl oder Bulkaktionen. Auditströme zeigen UTC und feste Aktionsnamen; keine Secretwerte.

### Forms and overlays

Native Go-Formulare mit novalidate, sichtbaren Labels und serverseitiger Validierung. Fehlertext bleibt app-eigen; keine alert/confirm/prompt-Aufrufe. Keine Select-, Date-, Datei- oder Secretfelder in diesem Block. Bestätigung erfolgt als eigene Seite statt Modal; dies ist die gemeinsame Variante für den aktuellen Sicherheitsworkflow. Keine Toasts: persistentes Banner oder tatsächlicher neuer Listenstatus.

### Iconography

Textlabels und kleines typografisches U/-Markenzeichen. Keine Iconbibliothek oder externen Bildrequests erforderlich. Zahlen der Schutzkette sind dekorativ ergänzend zum Text.

### Motion

Keine animierten Übergänge. Reduced-motion behält sofortige Navigation. Keine zählenden Kennzahlen oder Statusanimationen. Busy ist ein klarer Textzustand und kein dekorativer Spinner.

### Content and data visualization

Sachliche deutsche Verben, UTC-Datumsformat dd.MM.yyyy HH:mm:ss. Interne Rollen-/Aktions-/Zustandskennungen bleiben unverändert nachvollziehbar. „Bestätigt“ bezieht sich auf Auditquittung, niemals automatisch auf Backup oder Restore. Die Schutzkette besitzt eine vollständige Textalternative.

## Do's and Don'ts

- **Do:** Verwaltungsverfügbarkeit und nachgewiesene Backupfreigabe getrennt zeigen.
- **Do:** Rechte, Tabellen, Fehler und Formulare über dieselben Go-Pakete und Templates führen.
- **Don't:** Secretwerte, Schlüssel oder Tokens in Screenshots, URLs oder Diagnoseausgaben zeigen.
- **Don't:** Fehlende Backends durch klickbare Scheinaktionen oder erfolgreiche Demodaten ersetzen.
