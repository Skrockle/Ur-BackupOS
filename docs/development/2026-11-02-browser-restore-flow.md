# Wiederherstellung über die gemeinsame Weboberfläche

2. November 2026, #17/#19. REQ-UI-001–003, REQ-RESTORE-001/002; SEC-005/006/008/011/016/020. [Teilplan und Sicherheitsprüfung](../architecture/2026-11-01-browser-restore-flow.md).

## Bedienung und tatsächlich gespeichertes Verhalten

Aufträge → Wiederherstellung vorbereiten → Sicherungspunkt und Restoreziel auswählen → literale relative Pfade je Zeile → Vorschau prüfen → Restoreauftrag anlegen. Ausschließlich passende erfolgreiche Backupjobs und private Zielkennungen im vollständigen aktuellen Objektbereich erscheinen in den nativen Auswahlfeldern. Ohne passendes automatisches privates Serverprofil/Restoreberechtigung keine aktive Restoreaktion; direkter Zugriff ist gesperrt. Fehlen passende Punkte, erklärt die Ansicht den Zustand und sperrt den Submit.

Die Vorschau zeigt Auftragskennung, Quelle/Repository, Punkt, opakes Ziel und kanonische Pfade. Sie legt nichts an und bestätigt keine native Existenz oder Ausführung. Auswahl ändern erhält Pfade und ID in einem CSRF-geschützten POST, einschließlich Unsaved-Schutz beim anschließenden Abbrechen. Eine bestätigte Anlage führt per 303 zum gespeicherten Auftragsdetail. Dessen Zustand ist maßgeblich; kein Browser-Erfolg ersetzt den nativen Restoreabschluss. Dieselbe Auftrags-ID/Absicht bleibt bei Wiederholung derselbe Auftrag.

Mehrere Pfade sind literale Namen, keine Engineoptionen oder Globs. Höchstens 32 gemäß bestehendem 16-KiB-Auswahlvertrag; nur ausdrückliches `.` bedeutet ganze Quelle. Der native Dateibaumbrowser bleibt noch ausstehend. Keine Überschreib-/Hookoption, keine privaten Rootpfade, Snapshotreferenzen, Digests oder Secrets im Browser/URL/Storage. Eingabefehler bewahren Werte und fokussieren das ungültige Feld. Neuer GET-Anlageentwurf erhält neue zufällige ID; laufenden Entwurf/Retry-ID deshalb erhalten und ungewissen Abschluss lesend prüfen.

## Integration und gemeinsame Komponenten

Bestehende Go-Session-/CSRF-/Origin-/mTLS-Owner, `browserForm`, `browserConfigurationForm`, `browserField`, Template, Katalog und CSS-Tokens. Gemeinsame Varianten Hidden/Multiline/ReadOnly, Form-Facts/Alternativaktion und expliziter Unsaved-Entwurf. Textarea mit Label, Hinweisen/Feldfehlern, Auto-Grow bis 30rem, sichtbarem Scrollbereich und demselben Unsaved-Dialog. Keine neue UI-Laufzeit, keine seitenweisen Farben oder separate Schreib-/Secretpipeline. Nur die drei Restore-POSTs besitzen 64-KiB-Transportlimit für percentkodierte Pfade; vorhandene Limits bleiben sonst unverändert.

## Tatsächliche Prüfungen

- TLS-/Go-Test `TestBrowserRestorePreviewCreateScopeAndCSRF`: Operatorzugang, Auditorverweigerung, fremde Punkte nicht in Optionen, stabile ID, CSRF und doppelte Felder, Werteerhalt/Feldfehler, Vorschau ohne Auftrag, kanonische Auswahl, Änderung mit Werterhalt, idempotente Anlage/303/gespeichertes Detail und tatsächlicher Identitätswiderruf. Vorhandene Browser-/Session-/Scopeprüfungen weiter bestanden.
- Chromium 151.0.7922.34 mit aktivem TLS und ausdrücklich vertrauter synthetischer CA: beide Sprachen, Dark/Light, native Select-Tastatur, Labelaktivierung, lange 32-Zeilen-Eingabe mit begrenzter Höhe/Scrollbar, Fehlerfokus, Unsaved/Escape auch nach Auswahl ändern, kanonische Vorschau, erhaltene ID/Pfade, tatsächliche Anlage/Detail sowie 390px ohne Seitenoverflow in hell/dunkel. Zehn axe-Ansichten ohne gefundene A/AA-Verstöße. Synthetische Statefixture, kein nativer Backupbeleg.
- Konfigurierte bisherige Browser-/Accessibilityprobe: 39 Prüfgruppen bestanden, keine externen Requests. Neue Restoreprobe läuft zusätzlich im selben Linux-CI-Owner; keine zweite Produktsteuerung.
- **Echte native Raceprobe auf Rocky10:** `TestNativeServerOwnsPinnedLiteralRestoreWithoutSource` jetzt in getrennten Varianten `api` und `browser-form`. Jeweils tatsächlicher Runnerbackup, Originalquelle nicht verfügbar, neuer Server mit exakt provisioniertem Profil, Vorschau ohne Zielanlage, idempotente Anlage über mTLS; `browser-form` verwendet echte Anmeldung, Cookie-/CSRF-/Originprüfung und HTML-Formulare. Danach gemeinsamer nativer Runnerrestore, jeweils 257 Einträge unabhängig auf Inhalt/Metadaten verglichen, genau ein Versuch. Tatsächlicher Serverneustart mit globaler Recoverybarriere und erfolgreichem mTLS-Status, sauberer Owner-/Storejoin, `/readyz` weiter 503. Gesamter Native-Race PASS **68,392 s**; API 33,78 s, Webformular 33,56 s. Chromiumbedienung und nativer Formularlauf sind getrennte sich ergänzende Nachweise.
- `go test ./...`, `go vet ./...`, `gofmt`, `git diff --check`, actionlint 1.7.12 und Windows/amd64-/Darwin/arm64-Crossbuilds bestanden. Crossbuilds sind keine Plattform-Restorefreigabe. Finaler Server-Race PASS 11,939 s.
- DESIGN.md-Lint mit gepinntem `@google/design.md@0.4.0`: 0 Fehler/0 Warnungen. Palette/Fonts/Tokens unverändert. Strikter Premiumaudit wurde ausgeführt, **nicht als grün behauptet**: acht `affordance.actionless-button`-Meldungen für existierende externe JS-Listener. Unveränderter HEAD bd36d85 hat exakt dieselben acht Meldungen; der Auditor erkennt nur Inlinehandler, während CSP diese bewusst verbietet. Theme-, Sprach-, Unsaved- und Suchaktionen sind tatsächlich im gemeinsamen JS angeschlossen und durch die Browserproben geprüft. Kein Dummyhandler, kein Entfernen realer Semantik und keine CSP-Abschwächung zum Umgehen des Audits. Statische Einschränkung und JSON-Belege bleiben sichtbar.

## Reconcile drift

| Vertrag | Ergebnis | Maßnahme |
| --- | --- | --- |
| Gemeinsame Tokens/Graphit/Türkis, keine seitenweisen Styles | MATCH | Textarea verwendet vorhandene semantische Variablen; keine Farb-/Fontänderung. |
| Gemeinsame Formulare und pessimistische Anlage | Erweiterung | Multiline/ReadOnly/Unsaved-Entwurf im gemeinsamen Owner und DESIGN/UX dokumentiert. |
| native Selects, Session/CSRF, Objektgrenzen | MATCH | Bestehende Owner, aktuelle Rechte vor Vorschau/Commit. |
| Statischer Buttondetektor gegen externe Listener | Toolgrenze | Acht identische Baseline-/Arbeitsstandmeldungen separat erhalten; tatsächliche Aktionen im Browser geprüft. |

## Noch offene Releasegates

Nativer Dateibaumbrowser, sichtbare weitergehende Point-/Restorezeit-/RPOinformationen, vollständige Eigentümer-/ACL-/Volume-/Plattformmatrix, volle Medien/Abbrüche/Ausfälle und unabhängige Sicherheits-/Betriebsabnahme bleiben offen. Keine separate Labor-VM-Qualifikation: diese Läufe sind **Rocky10, nicht 192.168.1.173**. Nur synthetische private Ressourcen; keine Produktionsdaten, Hostgeräte, Cloud- oder Poweraktion. AP08 und v1 bleiben offen.

## English

Jobs → Prepare restore → select a backup point and destination → enter literal relative paths → review preview → create restore job. The same private runtime bindings, current authorization and atomic State owner are used throughout. The preview creates nothing and does not prove native path existence. Confirmed creation opens the persisted job details; follow its actual state. Change selection retains paths and job ID. No overwrite, hooks, secrets or private filesystem roots are exposed. The file-tree browser and wider release qualification remain pending.

## Bereinigte Artefakte

[Browsermatrix](evidence/2026-11-02-browser-restore-result.json), [bisherige 39 Prüfgruppen](evidence/2026-11-02-browser-base-result.json), [statischer aktueller Audit](evidence/2026-11-02-browser-restore-audit-current.json), [identische Baselinebefunde](evidence/2026-11-02-browser-restore-audit-baseline.json). Bei Audit-JSON ist nur der lokale Checkoutroot durch einen Platzhalter ersetzt; Befunde unverändert.

![Deutsche Restoreauswahl, Dark](evidence/2026-11-02-restore-de-dark.png)

![English restore selection, Light](evidence/2026-11-02-restore-en-light.png)

![Deutsche Vorschau, Dark, 390px](evidence/2026-11-02-restore-preview-de-dark-narrow.png)

![English preview, Light, 390px](evidence/2026-11-02-restore-preview-en-narrow.png)

## Gespeicherte Restoreauswahl im Auftragsdetail

Das gespeicherte Detail enthält jetzt den gewählten Punkt, das opake Restoreziel, die tatsächliche Anlagezeit in UTC und alle kanonischen Pfade. Die Daten kommen aus erneuter aktueller Objektprüfung durch Store.RestoreRequest; keine privaten Bindungsfelder werden dargestellt. Dateinamen bleiben auch bei einem Übersetzungsschlüssel als Name unverändert (`Aufträge` wird in Englisch nicht zu `Jobs`), HTML-ähnliche Namen werden escaped. Historische Jobs ohne Absicht zeigen weiterhin ihren Status, aber keine erfundene Auswahl oder neue Startbefugnis.

Regression vor Implementierung rot (Detail enthielt nur Status), danach grün. Zusätzliche TLS-Tests: gespeicherte Auswahl einschließlich Unicode/HTML-ähnlicher Namen, berechtigter Auditorlesezugriff, historischer Restore ohne Absicht und weiter verweigerter widerrufener Operator. Aktuelle Chromium-DE/EN-/Dark/Light-/390px-Restorematrix zusätzlich mit sichtbarem Ziel und Pfadliste im gespeicherten Detail bestanden; [aktueller Ergebnisbeleg](evidence/2026-11-02-restore-detail-result.json). Vollständige Go-Tests/Vet und Server-Race **11,787 s** bestanden. Keine neuen Tokens oder Eingabe-/Sessionowner, keine Änderung der nativen Ausführung. V1-/Dateibaum-/Plattform-/Ausfallgates unverändert offen.
