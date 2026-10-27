# UX Contract

## Product context

Administratoren verwalten Rollen und prüfen Nachweise; Operator/Prüfer lesen freigegebene Aufträge und Schlüssel-Metadaten; Prüfer zusätzlich die zugehörigen Secret-Auditereignisse. Deutsch/de-DE, technischer Produktregister, UTC bei jedem Zeitpunkt. Markt geografisch nicht festgelegt. WCAG 2.2 AA ist das Abnahmeziel; dieser Integrationsstand ersetzt keinen unabhängigen Accessibilityreview.

## Business-context sources

| Domain / scope | Authoritative source | Source type | Reviewed date |
|---|---|---|---|
| Rechte und Widerruf | internal/access/policy.go; docs/security/security-requirements.md SEC-004/005 | Policy / Sicherheitsanforderungen | 2026-10-28 |
| Recovery-/Sitzungsschutz | docs/architecture/2026-10-28-browser-and-issuer-audit.md | ADR | 2026-10-28 |
| Datenlebenszyklus | docs/requirements/software-requirements.md REQ-UI-001–003 | Anforderungen | 2026-10-28 |
| Sprache und Stack | docs/architecture/2026-10-25-language-policy.md | Nutzerentscheidung | 2026-10-28 |

## Visual contract

DESIGN.md erklärt die kanonischen CSS-Tokens aus internal/server/web/app.css (Modell B), gemeinsame Owner und helles Theme. Keine separaten Seitenstyles. Globales Tokenreview und berechnete Browserwerte sichern Änderungen; Projektentwicklung pflegt beide Quellen zusammen.

## Canonical UI Map

| Capability | Canonical owner | Source of truth | Allowed variants | Verification |
|---|---|---|---|---|
| Form | browserForm + page.html | internal/server/browser.go | login / logout / ID confirmation / public search | native TLS negatives + browser flow |
| Scrollbar | global CSS | internal/server/web/app.css | document / horizontal data table | computed style + narrow viewport |
| Toast | persistent feedback banner | internal/server/web/page.html | error alert / recovery status / actual list state | focus + live-region browser check |
| CRUD | shared state authorization and template | internal/state/identities.go | read / irreversible revoke; create/rotation remain local provisioner | confirmation / duplicate / live revoke |

Select/Listbox, Date and Table Selection sind nicht vorhanden; keine ungeklärten Owner für aktive Komponenten. Keine Modal-/Popoverebenen erforderlich.

## Component behavior

Buttons teilen primary/secondary/danger, Fokusrahmen und 44px Mindesthöhe. Hover Innenrand, Active abgedunkelt, Busy aria-busy/deaktivierter Submit mit Text; Server bestätigt pessimistisch. Felder haben Label, Fehlerbanner und aria-invalid bei falscher ID. Geheimnisfelder, Textarea, Autosave und Bulk sind nicht Teil des Blocks. Fehler erhalten Fokus; sichere Abbruchaktion zuerst auf der Widerrufsvorschau.

## Dataset navigation

Server filtert Berechtigungen vor Zählung/Pagination. 25 Zeilen, q als öffentliche ID/Präfix und page in URL; keine sensiblen oder transienten Werte. Gleichbleibende Reihenfolge, Seite wird bei geschrumpftem Ergebnis geklemmt. Empty/No-results/Fehler sind unterscheidbar mit Rücksetzen/Neuöffnen. Browser Back stellt URL wieder her; aus bfcache erfolgt neue Autorisierung durch Reload. Keine Auswahl. Audit ist ein aktueller begrenzter lokaler Puffer, kein vollständiges unabhängiges Archiv.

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

Titel pro Route, sichtbare Hauptnavigation und aria-current. Verbotene globale Rolle erhält 403-Seite; nicht vorhandenes Objekt 404. Unter 800px Navigation als Zeilen, horizontale Tabellen behalten alle Spalten/Aktionen, Region fokussierbar. Lange IDs umbrechen; keine abgeschnittenen Werte. Skiplink und sichtbarer Fokus. Native vollständige Navigation ohne SPA-Skeleton oder blockierenden Overlay.

## Overlays and feedback

Geschäftsvariante Sicherheitswiderruf: eigene Bestätigungsseite, exakte ID und Folgen, Abbrechen vor Gefahrbutton. Keine native Confirmbox, Modals, Toastwarteschlange oder versteckten Tooltips. Störungs-/Recoverybanner bleiben dauerhaft. Wesentliche Hinweise stehen im Text. Kein Draft/Autosave und keine ungespeicherten produktiven Textänderungen.

## Async and resilience

Pessimistische serverseitige Mutation; keine optimistischen Statusänderungen. Doppelter Submit im Browser gesperrt und Storewiderruf idempotent. Browsercookies an Zertifikat/Origin gebunden, max. 30min/5min idle, Serverneustart verwirft Sitzung. Keine privaten Formdaten in Storage/URL. Mehrere Tabs teilen stabilen CSRF-Token; Abmeldung beendet die gemeinsame Sitzung. Keine Offlinewrites oder stillen Retry. Requestzeiten/Größen/Seiten/Ledger begrenzt. Fehlerseite erlaubt Neuöffnen; POST wird bei unbekanntem Abschluss nicht automatisch wiederholt.

## Validation

Go validiert aktuelle Rollen/Bereiche und begrenzte Inputs. Native Formulare novalidate; Fehlerbanner erhält Fokus, falsche Bestätigung zusätzlich aria-invalid. Mitgebrachte CSRF-Header, doppelte Felder/Cookies, fremder Origin und unbekannte Parameter werden abgelehnt. Keine Formularwerte/Rohfehler in Logs. Public-ID bleibt bei Bestätigungsfehler erhalten, Tokens nur als HttpOnly-Cookie und verstecktes Feld. Keine Secretwerteingabe.

## Permission and clipboard

Adminnavigation für Operator/Prüfer verborgen, direkte verbotene Seiten 403. Agent/Status/Metrics erhalten keinen Browserzugang. Widerruf im Recoverymodus und bei deaktivierten Managed Identities ohne Kontrollbutton; Text erklärt fehlende Änderung. Keine Zwischenablage-/Secretanzeige in diesem Block.

## Verification

Go-Negativtests mit echtem TLS, gemeinsame Session-Frist-/Nebenläufigkeitstests, Migration/Abbruch/Auditquota. Browserprüfung: Desktop 1440px und 390px, Tastatur, leere/gefilterte Tabellen, Fehler/Rollen/Widerruf/Abmeldung, reduced motion und keine externen Requests. Statischer strikter Premiumaudit sowie DESIGN.md-Lint. Ausführbare Browserprobe und bereinigte Nachweise in docs/development/2026-10-28-browser-and-issuer-audit.md. Unabhängiger Domain-/Sprach-/Accessibilityreview bleibt Produktfreigabegate.
