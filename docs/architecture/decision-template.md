# Vorlage für Architekturentscheidungen mit Sicherheitsprüfung

Für eine konkrete Entscheidung eine eigene datierte Datei unter `docs/architecture/` anlegen und diese Vorlage ausfüllen. Keine offenen Vorlagefelder in eine als angenommen bezeichnete Entscheidung übernehmen. Maßgeblich sind [Sicherheitsanforderungen](../security/security-requirements.md), [Anforderungskatalog](../requirements/software-requirements.md) und das technische Gesamtkonzept.

## Kontext und Status

- Titel, Datum, Verantwortlicher/Reviewer.
- Status: vorgeschlagen, vorläufig entschieden, angenommen oder ersetzt.
- Problem, Auslöser, betroffene `REQ-*`-/`SEC-*`-IDs und Komponenten.
- Bisherige Entscheidung und Grund, warum sie geändert oder präzisiert werden muss.

## Optionen und Entscheidung

- Realistische Optionen einschließlich Fortführung des bisherigen Zustands.
- Gewählte Option und Begründung; Sicherheit, Restaurierbarkeit, Wartung, Leistung und Kosten getrennt bewerten.
- Konkrete Datenflüsse, Schnittstellen, Betriebsabhängigkeiten und Plattform-/Versionsgrenzen.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Nutzdaten, Metadaten, Schlüssel, Identitäten, Steuerzustand und unabhängige Kopien.
2. Vertrauensgrenzen: Quelle, Agent/Helper, Appliance, Browser, Fremdbackend, USB, S3 und Updatequelle. Wer kann welche Daten lesen, schreiben oder löschen?
3. Angreifer/Fehler: kompromittierter Client, Operator, Server, manipulierte Eingabe/Updatequelle, fehlendes Ziel, Abbruch, Platzmangel und veralteter Steuerzustand. Nicht betroffene Fälle mit Grund benennen.
4. Rechte und Secrets: notwendige Minimalrechte, Ausgabe-/Speicherpfade, Schlüsselbesitz, Widerruf und Rettungsweg.
5. Datenerhalt: Commitgrenze, Integrität, Abhängigkeiten, Sperren, Schutzfristen und Verhalten bei Wiederholung/Teilabschluss.
6. Wiederherstellung: Restore ohne Originalquelle/Appliance, benötigte Schlüssel/Werkzeuge, Isolierung und Auswirkungen auf vorhandene gesunde Kopien.
7. Gegenmaßnahmen und Alternativen: Welche Risiken werden verhindert, erkannt oder begrenzt? Welche sicherere Alternative wurde mit welcher Begründung verworfen?
8. Restrisiken: verbleibende Angriffswege, Schadensumfang und betroffene Betriebsfreigabe. Offene wesentliche Risiken nicht durch den allgemeinen Hinweis „Backup vorhanden“ abhandeln.

## Nachweis und Freigabe

- Positiv-, Negativ-, Angriffs-, Ausfall- und Wiederanlauftests mit messbaren Kriterien.
- Ausgeführte Tests mit Version/Umgebung/Ergebnis; noch offene Nachweise eindeutig getrennt.
- Migration und Rückfall; Folgen für Backupformate, API-/Schemaspannen, bereits vorhandene Sicherungen und Rettungsmedien.
- Abgleich der Entscheidung mit Anforderungen und Schutzregeln; benötigte Dokument-/Planänderungen.
- Wesentliche offene Sicherheitsfragen: Entscheidung nur vorläufig; betroffene Implementierung/Betriebsfreigabe gesperrt, bis ein sicherer Pfad feststeht. Eine gefahrlose isolierte Machbarkeitsprüfung kann den Nachweis liefern und erhält eigene Grenzen.

Eine Entscheidung ist nicht allein durch Mehrheitsmeinung, Modellantwort, Leistungsgewinn oder geringeren Entwicklungsaufwand sicher. Schutzanforderungen dürfen nur durch einen ausdrücklich geänderten Auftrag und nachvollziehbare Auswirkungen neu festgelegt werden; unbewiesene Schutzbehauptungen bleiben unzulässig.
