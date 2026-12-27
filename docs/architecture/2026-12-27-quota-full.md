# Volles Speicherlimit eines Rechners (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: umgesetzt. Gilt für die Pläne der Appliance.
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-011; `internal/objectrepo`, `internal/server`, `internal/state` (Schema 24).
- Problem: Erreichte ein Rechner sein Speicherlimit, meldete der Server restic nur „nicht erreichbar“ (502). restic wiederholte 15 Minuten lang, der Auftrag verbrauchte alle drei Versuche, und nirgends stand, woran es lag. Schließt den offenen Punkt aus [Unterbrochene Rechnersicherung](2026-12-27-agent-interrupted-backup.md).

## Woran das volle Limit erkannt wird

RustFS nimmt das Objekt an und lehnt es dann mit HTTP 400 ab, Code `InvalidRequest`, Meldung `Bucket quota exceeded. …`. Einen eigenen Code gibt es nicht. `objectrepo` verlangt deshalb Status, Code und Anfang der Meldung zusammen; alles andere bleibt wie bisher eine Störung (502). Der Labortest mit dem echten RustFS schlägt fehl, wenn sich diese Antwort mit einer neuen Version ändert.

**Grenze: „Pool insgesamt voll“ bleibt ununterschieden.** Dafür antwortet RustFS mit 503, genauso wie bei Zeitüberschreitungen und fehlenden Platten. Eine Vermutung wäre hier falsch; der Auftrag wird wie bisher bis zu dreimal versucht und nennt den allgemeinen Grund.

## Entscheidung

1. Der Server antwortet restic mit 507. Das ist für restic endgültig: Es hört sofort auf, entfernt seine eigene Sperre und endet mit Fehler. Der Rechner meldet `failed`.
2. Der Server merkt sich an der laufenden Ausführung dieses Plans, dass er das volle Limit selbst gesehen hat. Die Aussage des Rechners zählt dafür nicht.
3. `Store.ResolveAgentInterrupted` beendet den Auftrag beim ersten Versuch als fehlgeschlagen, Schritt `execute`, Grund **`quota`**. Erfolg kann daraus nicht entstehen; Sperre und Auftrag werden wie bisher in einer Transaktion gelöst, nachdem der Zugang geschlossen ist.
4. Die Rechnerseite zeigt „Speicherlimit erreicht“ mit einem Knopf zum Limit, solange die zuletzt beendete Sicherung daran gescheitert ist. Auftrag, Übersicht und Rechnerliste nennen denselben Grund.
5. Der nächste Termin läuft normal. Ist das Limit dann noch voll, endet er wieder nach einem Versuch.

Schema 24 erweitert nur die geschlossene Liste der Gründe. Vorhandene Gründe bleiben unverändert.

Verworfen: das Limit vor jedem Lauf mit der Belegung vergleichen. Die Belegung wird nur von Zeit zu Zeit gemessen, und wie viel eine Sicherung braucht, ist vorher unbekannt.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: ehrlicher Zustand der Sicherungen, Repository, Sperren.
2. Vertrauensgrenzen: Der Grund stammt allein aus der Antwort des eigenen Speichers über die geprüfte TLS-Verbindung. Die Meldung des Speichers wird nicht weitergegeben.
3. Angreifer/Fehler: Ein übernommener Rechner kann sein eigenes Limit füllen und damit nur seine eigene Sicherung beenden. Andere Pläne bleiben unberührt. Unlesbare oder unbekannte Antworten zählen als Störung.
4. Rechte und Secrets: keine neuen. Das Limit ändert weiterhin nur ein Administrator.
5. Datenerhalt: Es wird nichts gelöscht. Schon gespeicherte Blöcke des abgebrochenen Laufs verwendet der nächste weiter.
6. Wiederherstellung: Bestätigte Punkte bleiben erhalten. Eine Wiederherstellung schreibt nur ihre eigene kleine Sperre; dafür reicht der Rest unter einem von Backupdaten gefüllten Limit im Regelfall. Senkt ein Administrator das Limit unter die belegte Menge, passt auch diese Sperre nicht mehr. Dann wartet die Wiederherstellung als „Läuft“ ohne Grundangabe und geht nach dem Anheben von selbst weiter. Dasselbe gilt für die Abschlussprüfung einer Sicherung, die das Limit fast genau füllt.
7. Alternativen: siehe Verworfen.
8. Restrisiken: Startet der Server zwischen Ablehnung und Abschluss neu, ist die Beobachtung verloren; der Auftrag bekommt einen weiteren Versuch, der wieder am Limit endet. Das separate Entwicklungsprofil `agent_repositories` antwortet ebenfalls mit 507, führt den Grund aber nicht.

## Nachweis und Freigabe

- `TestReachedLimitIsToldApart` (Limit gegen acht andere Antworten), `TestReachedLimitEndsTheJobAtOnce`, `TestReachedLimitEndsTheRunWithoutRetry` (auch: Limit eines anderen Plans zählt nicht), `TestQuotaCauseMigrationKeepsRecordedCauses`, Migration und Rettungsarchive aus Schema 23, `TestComputerRowNamesTheReachedLimit`.
- Labor mit echtem RustFS, restic und Agenten (`TestComputerSetupVomFormularBisZumRestore`), Limit 4 MiB, 40 MiB neue Zufallsdaten: nach etwa 30 Sekunden und einem Versuch fehlgeschlagen mit `quota`, keine Sperre im Bucket, Anzeige auf der Rechnerseite, Wiederherstellung trotz vollem Limit erfolgreich, nach dem Anheben nächste Sicherung erfolgreich. Zusätzlich Limit nachträglich auf 1 Byte gesenkt: Sicherung sofort `quota` ohne Sperre im Bucket; Wiederherstellung wartete fünf Minuten und lief nach dem Anheben erfolgreich durch. Nicht im Labor geprüft: die Abschlussprüfung bei fast genau gefülltem Limit; sie verwendet denselben Weg wie die Wiederherstellung.
- Migration ausdrücklich mit geprüfter Kopie wie bisher. Rückfall: Ältere Server öffnen Schema 24 nicht; dafür dient die Kopie vor der Migration.
- Keine Betriebsfreigabe.
