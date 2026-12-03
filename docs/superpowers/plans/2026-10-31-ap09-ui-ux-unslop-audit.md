# AP09 — UI/UX-Qualitätsrunde nach „unslop“ und sechs UX-Prinzipien

**Status:** Vorschlag / nur Planung, keine Produkt- oder UI-Implementierung  
**Datum:** 2026-10-31  
**Owner / Arbeitspaket:** [AP09 #19](https://github.com/Skrockle/Ur-BackupOS/issues/19)  
**Quellen:** [heydamir/unslop](https://github.com/heydamir/unslop/tree/main), vom Betreiber bereitgestellte Bildschirmaufnahme von @motion_ui_interface („UX laws in action“, sechs gezeigte Regeln).  
**Verbindliche Projektregeln:** [DESIGN.md](../../../DESIGN.md), [UX-CONTRACT.md](../../../UX-CONTRACT.md), [AGENTS.md](../../../AGENTS.md), REQ-UI-001–005 und Sicherheitsanforderungen.

## Ziel

Die vorhandene Ur-BackupOS-Konsole als **verlässlichen Backup-Arbeitsbereich** ausarbeiten: klare Priorität für reale Aufträge/Handlungsbedarf, nachvollziehbare Quellen–Ziele–Pläne–Jobpools, sichere Einrichtung und ehrliche Betriebszustände. Keine kosmetische Generalüberholung, kein Marketing-Dashboard und keine Einführung eines neuen Frontend-Stacks.

„unslop“ ist ein **Claude-Code-Skill** für die gestalterische Qualitätsprüfung von Oberflächen. Für Ur-BackupOS wird **die Methode als Review-Checkliste adaptiert**, nicht der Skill ungeprüft installiert, ausgeführt oder in den Build aufgenommen. Go-`html/template`, gemeinsame CSS-Tokens, die vorhandenen SVG-Linienicons, das bestehende Designsystem und Sicherheits-/UX-Verträge haben Vorrang.

## Verbindliche Leitplanken

1. **Funktion vor Optik:** Der tatsächliche Zustand ist maßgeblich. Registrierte Metadaten sind kein abgeschlossener Backup-/Restore-Nachweis. Unbekannte Messungen bleiben unbekannt. Keine dekorativen Erfolgskarten, Scheinbuttons, optimistischen Statuswechsel oder erfundenen Charts.
2. **Einheitlicher Owner:** `internal/server/browser.go`, `internal/server/browser_workspace.go`, `internal/server/web/page.html`, `internal/server/web/app.css`, `internal/server/web/app.js` und `internal/server/web/messages.en.json` nach bestehendem Vertrag nutzen. Keine React-/Vue-Migration, externe Fonts, CDN-Bibliotheken oder unkoordinierten Seitenstyles.
3. **Bestandsdesign erhalten:** Graphit, Türkis, Amber, Dark/Light/System, Typografie und CSS-Tokens aus `DESIGN.md`; Änderung eines Tokens nur gemeinsam mit CSS, dokumentiertem Designkontext und berechneten Browserwerten.
4. **Bedienung und Sicherheit:** de-DE/en vollständig; WCAG 2.2 AA als Ziel; min. 44px Aktionsziele, sichtbarer Fokus, Tastatur/Touch, reduzierte Bewegung, 360/390px und Desktop. Serverseitige Scopeprüfung **vor** Aggregation, Suche und Pagination, CSRF, Rollen und Live-Widerruf unverändert.
5. **Keine irreführenden Shortcuts:** Keine vorausgefüllten Secrets, vermuteten Agent-/Backendparameter oder Schutzversprechen. Keine verdeckte Löschung/Mutation; gefährliche Aktionen bleiben explizit bestätigt. Keine stillen Wiederholungen unsicher abgeschlossener POSTs.
6. **Kein Dogma:** Externe ästhetische Empfehlungen werden nur übernommen, wenn sie den konkreten Operator-Workflow verbessern. Die heute vorhandene visuelle Qualität ist ein Ausgangspunkt, kein zu löschendes Artefakt.

## 1. Review zuerst: Ist-Zustand und Problemhypothesen

**Keine pauschale „AI-Slop“-Unterstellung.** Vor jeder Änderung reale Screens und Browserzustände prüfen:

- Übersicht; Quelle/Ziel/Plan anlegen und anzeigen; Jobpool anlegen/verwalten; Auftragsliste/Detail; verfügbare Restore-, Archiv- und Updateansichten; Rollen-/Fehler-/Widerrufspfade; Login und Ersteinrichtung, sofern vorhanden.
- Pro Route: Default, leer, keine Treffer, lädt/submit, Erfolg nach persistierter Antwort, Validierungsfehler, technischer Fehler, unbekannt, blockiert, unberechtigt; nie Erfolg nur aus lokaler Eingabe ableiten.
- Pro repräsentativem Zustand Screens bei 1440px und 390px, jeweils Dark und Light sowie DE und EN; System-Theme, 360px, Zoom 200%, Tastatur, Touch und Reduced Motion ergänzen.
- Bestehende echte Browser-Screens aus `docs/development/2026-10-28-backup-workspace.md` und verwandte Nachweise als Baseline verwenden. Mängel mit Route, Zustand, Breite, Screenshot, erwarteter Wirkung, Schweregrad dokumentieren.
- Prüfen, ob die Oberfläche bereits gut ist: dann einzelne belegbare Verbesserungen statt großflächiger Neugestaltung.

**Audit-Bewertung:** P0 = falsche oder gefährliche Handlung/Status, Zugriff/Abbruch, unbedienbarer Kernflow; P1 = Orientierungs-/Aufgabenfehler, unklare Hierarchie, Barrierefreiheit; P2 = visuelle Feinheit. Zuerst P0, dann P1. P2 nur mit nachweisbarem Nutzen.

## 2. Neun Review-Durchgänge nach „unslop“ (projektspezifisch)

| Durchgang | Prüfung für Ur-BackupOS | Grenzen / erwarteter Nachweis |
|---|---|---|
| 1. Abstände | Lesbare Rhythmik für Inventar, Detail, Formular, Status und Aufträge; konsistente Tabellen-/Formularabstände | Gemeinsame Spacing-Tokens, keine abgeschnittenen IDs oder horizontaler Seitenoverflow |
| 2. Farbe | Aktion, Warnung, Fehler, Fokus und „unbekannt“ klar auseinanderhalten; ausreichend Kontrast | Graphit/Türkis/Amber bleiben, Semantik nie nur durch Farbe; Dark/Light/System |
| 3. Icons | Wenige gemeinsame SVG-Linienicons, klare Textlabels; gleiche Bedeutung auf allen Routen | Keine Emoji-Navigation, kein Icon-only-Kernbutton, `aria-hidden` für Dekoration |
| 4. Sprache/Microcopy | Aufgabenbezogene DE/EN-Texte, präzise Fehlerbehebung, UTC, „noch nicht geprüft“ statt „geschützt“ | Go-Katalog, sinngleiche Übersetzungen, korrekte Plurale/Formatierung |
| 5. Typografie | Stabile Größen- und Gewichtshierarchie, klar lesbare Zahlen/IDs, sichtbarer Zustand | Lokale Schriftstacks, sinnvolle Monospace-Nutzung, kein Design nur mit Großbuchstaben |
| 6. Layout | Übersicht → Inventar → Detail → Handlung, eindeutige Primary Action; schmaler Bildschirm ohne Informationsverlust | Keine verschachtelten Kartenstapel; 25er-Pagination und rollenbasierte Sicht bleiben |
| 7. Details | Konsistente Hover-/Focus-/Active-/Disabled-/Busy-/Error-Zustände und Trenner | Vollständige Zustandsmatrix; serverbestätigte Erfolge; keine verlorenen Formulardaten |
| 8. Visuals | Daten statt Dekor: Quellen → Ziel → Plan, Jobstatus, echte Nachweise, reale Energie-/Wattwerte wenn vorhanden | Keine generierten Illustrationen oder Fake-Charts für den Betriebsbereich |
| 9. Bewegung | Rückmeldung nur für reale Interaktion, verständliches Busy ohne trügerische Bewegung | Kein animierter Zahlenstand, kein Statusloop; `prefers-reduced-motion` |

Vor der Implementierung pro Screen eine **Fünf-Zeilen-Richtung** dokumentieren: Produkt, Bedienerrolle, Arbeitskontext, wichtigste Handlung, gestalterische Signatur. Vorschlag als Baseline: „nüchterne Betriebsleitwarte; Operator im Störungsfall; echte Jobs und belegte Zustände; sichere nächste Handlung; Quellen → Ziel und Zeitplan als Wiedererkennungsmerkmal“. Abweichungen von `DESIGN.md` sind ausdrücklich zur Prüfung vorzulegen.

## 3. Sechs UX-Regeln aus der bereitgestellten Videoaufnahme

Das Video zeigt vergleichende Beispiele; die Prozentwerte/Zahlen aus den Demonstrationen sind **keine Messwerte für Ur-BackupOS** und werden nicht als Produktnutzen übernommen.

| Prinzip im Video | Anwendung auf BackupOS | Einschränkung |
|---|---|---|
| **Closure** — angeschnittenes Element signalisiert Fortsetzung | Bei langen ergänzenden Listen kann ein sichtbarer Fortsetzungshinweis auf weitere Einträge hinweisen; Pagination deutlich beschriften | **Nicht** aktive Controls, IDs, Tabellenzellen oder kritische Daten abschneiden; native horizontale Tabellen-Scrollfläche behalten |
| **Figure–ground** — Vordergrund klar von Hintergrund trennen | Formular- und Störungsbereiche mit Fläche, Rand, Typografie und Weißraum fokussieren; bei Widerruf Folgen klar hervorheben | Vorhandene eigene Bestätigungsseite statt neuem Modal/Backdrop; kein versteckter Inhalt |
| **Banner blindness** — werblich wirkende Kacheln werden übersehen | Kritische Warnungen unmittelbar bei betroffenen Aufträgen, Plänen oder Jobs und zusätzlich im Handlungsbedarf verankern | Persistentes Banner für echte Fehler, `role=alert`; keine alarmistische Dauerwarnung und keine verkleidete Anzeige |
| **Parkinson's law** — unnötige Arbeit reduzieren | Bereits ausgewählte erlaubte Quelle/Ziel-Kontexte innerhalb des gleichen Flows übernehmen, klare Standardwerte nur wenn fachlich sicher | Keine erratenen Zeitpläne/Backends/Secrets; Änderungen explizit bestätigen und serverseitig prüfen |
| **Connectedness** — Verbindungslinien erklären zusammengehörige Schritte | Erstkonfiguration und Quelle → Ziel → Plan → Ausführung/Prüfung/Restore als nachvollziehbare Abfolge darstellen | Keine visuellen Verbindungen, die falsche Produktbereitschaft oder ein erfolgreiches Backup suggerieren |
| **Choice overload** — Optionen nach Bedarf reduzieren | Primäre Handlung je Zustand klar; seltene Einstellungen geordnet offenlegen; Rollenfilternavigation konsequent | Sicherheitsrelevante Alternativen und Abbruchaktionen dürfen nicht verschwinden; alle Funktionen erreichbar |

## 4. Geplante Arbeitspakete

### Phase A — Audit und Richtungsfreigabe (keine UI-Mutation)

- [ ] Referenzscreens und Zustandsmatrix aufnehmen; alle Findings mit P0/P1/P2, Betroffenenrolle und Vorherbeleg erfassen.
- [ ] Fünf-Zeilen-Richtung je betroffenen Flow prüfen, mit `DESIGN.md` abgleichen.
- [ ] Bediener-Pfade als konkrete Aufgaben testen: Quelle anlegen → Ziel anlegen → Plan; Jobpool mit Planzuordnung; Status/Fehler → Detail → sichere nächste Handlung; bei verfügbarer Implementierung Restore/Archiv/Update.
- [ ] Priorisierte Liste kleiner, rückbaubarer Änderungen mit betroffenen Templates, Handlern, CSS-Tokens, Übersetzungen, Security- und Regressionseinfluss vorlegen.
- [ ] Betreiberfreigabe für Richtung und Änderungen einholen; kein externes Skill-Skript ausführen.

**Abnahme A:** Review-Datei mit echten Screens, Zustandsmatrix, priorisierten Findings, erwarteter Verbesserung und Grenzen; explizite Kennzeichnung offener Backend-/Restore-Features.

### Phase B — Verbindliche P0/P1-Korrekturen als kleine PRs

- [ ] P0: Wahrheitsgetreue Zustände/Handlungsfähigkeit, Scoping und Autorisierung unverändert; Fokus-, Fehler-, Abbruch- und Unsaved-Pfade intakt.
- [ ] P1: Sichtbare Primärhandlung je Screen, bessere Informationshierarchie, kontextnahe Fehlertexte und die sechs relevanten UX-Prinzipien aus Abschnitt 3 prüfen.
- [ ] Gemeinsame HTML-/CSS-/Lokalisierungs-Owner bearbeiten; keine Seiten-Sonderstile und keine duplizierten Komponenten.
- [ ] Einhaltung von `UX-CONTRACT.md` pro Änderung dokumentieren; neue/abweichende Verhaltensregeln dort nur mit bewusstem Contract-Review.

**Abnahme B:** Jeder Änderungs-PR referenziert konkrete Findings/Screens, Testergebnisse, Risiko und Rollback; keine ungetestete Mehrseiten-Neugestaltung.

### Phase C — Feinschliff und Regressionsgate

- [ ] P2-Pass nur dort, wo bessere Lesbarkeit/Konsistenz sichtbar ist; keine künstlichen Illustrationen oder Animationen.
- [ ] Browser E2E: DE/EN, Dark/Light/System, Desktop und 360/390px, min. 200% Zoom, Tastatur/Fokus, Reduced Motion, echte Formfehler und Reload/Back.
- [ ] Sicherheitsnegative: Rollen/Objektscope inkl. direkt aufgerufener URLs, CSRF, Revocation, Recovery/Quota, doppelte Submit-/Konfliktfälle und unbekannter POST-Abschluss.
- [ ] Sichtprüfung von Screenshots **vorher/nachher** plus computed CSS; axe-/WCAG-Checks, DESIGN-Lint, Go-Tests, Vet, Browserprüfungen. Keine falsche Aussage „barrierefrei“, wenn nur automatisierte Prüfungen vorliegen.
- [ ] Externe Requests, CSP und keine neuen Laufzeitabhängigkeiten verifizieren; CI-Einschränkungen separat und wahrheitsgemäß ausweisen.

**Abnahme C:** Dokumentiertes Vorher/Nachher je geändertem Screen, grüne lokale Prüfungen, nachvollziehbarer CI-Status und klare offene Grenzen. Keine Produkt-/Backup-/Restorefreigabe allein aus UI-Tests.

## Nicht-Ziele

- Keine direkte Übernahme/Kopie des vollständigen Claude-Skills in `.claude/skills`, ChatGPT/Codex-Skills oder das Appliance-Image.
- Kein React/Tailwind-/SPA-Rewrite, keine externen Designservices, Fonts, Analytics oder AI-Bildgeneratoren in der Appliance.
- Keine Änderung an Backend-, Backup-, Restore-, Wake-, Energie-, ACL-, mTLS-, CSRF- oder Audit-Semantik durch diese UX-Runde.
- Keine Beauftragung kostenpflichtiger Generierung, keine Veröffentlichung der vom Betreiber bereitgestellten Videoaufnahme.
- Keine Umdeutung von Demo-Kennzahlen des Videos zu belegten UX-Verbesserungen im Produkt.

## Herkunft und Lizenz

Die Review-Reihenfolge und die Denkfigur „Audit → Richtung → neun Pässe → Vergleich“ sind durch **Damir Sokolovsky (@heydamir)**, [heydamir/unslop](https://github.com/heydamir/unslop), inspiriert. Dessen veröffentlichter Skill steht unter **CC BY 4.0**: Urheber nennen, Quelle verlinken und bei tatsächlicher Adaption der Skilltexte die Lizenzbedingungen prüfen. Dieser Plan beschreibt eigenständige projektspezifische Arbeit; er enthält keine vollständige Übernahme der Skilldateien. Die UX-Prinzipien sind der separat vom Betreiber bereitgestellten Bildschirmaufnahme von **@motion_ui_interface** entnommen; das Video wird nicht im Repository veröffentlicht.

## Schnittstellen zu anderen Arbeiten

- [#19 AP09](https://github.com/Skrockle/Ur-BackupOS/issues/19): UI-/Bedienabläufe — zentraler Umsetzungsanker.
- [#27](https://github.com/Skrockle/Ur-BackupOS/issues/27): Observability/Telemetrie — UI darf externe Loki/Prometheus/Grafana-Infrastruktur nicht als lokal laufende Dienste darstellen; bei fehlenden Daten „unbekannt“.
- [Observability-Plan PR #38](https://github.com/Skrockle/Ur-BackupOS/pull/38): Keine Änderungen daran durch diesen UI-Plan.
- `docs/development/2026-10-28-backup-workspace.md` und `docs/development/2026-10-29-job-pools.md`: vorhandene Browsernachweise als Ausgangspunkt.
