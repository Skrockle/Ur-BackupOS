# Speicherseite: Plattenersatz (#113)

Stand 2026-12-19. Aus dem Abgleich mit der RustFS-Konsole, Bezug #98.

Bisher zeigte `/admin/storage` nur „Heal verifiziert ja/nein“. Die RustFS-Konsole zeigt zusätzlich die Ersatzvorgänge, blockierte Wiederherstellungen und Datenträger, die online sind, aber keine RustFS-Kennung tragen. Diese Angaben stehen jetzt im Panel „Plattenersatz“.

Quelle ist der neue optionale Block `pool.recovery` der Speicherbeobachtung (Version 3):

```json
{"definitive": true,
 "records": [{"state": "waiting_for_replacement", "targets": 1, "reason": "…"}],
 "blocked": [{"reason": "…", "since": "2026-12-19T20:00:00Z", "reserves_targets": true}],
 "unidentified_drives": 0}
```

- `records` kommt aus `cluster.records` von `GET /rustfs/admin/v4/heal/replacement-recovery`, `state` aus der festen RustFS-Liste (`waiting_for_replacement`, `running`, `incomplete`, `unrecoverable`, `cleanup_pending`, `completed`, `unknown`), `targets` ist die Zahl der Zielplätze.
- `blocked` kommt aus `localBlocked`, `since` aus `blockedSince` (UNIX-Sekunden).
- `unidentified_drives` zählt Laufwerke aus `/rustfs/admin/v3/info` mit Zustand `ok` und leerer `uuid`.
- Gründe sind höchstens 160 druckbare ASCII-Zeichen, je Liste höchstens 16 Einträge. Alles andere verwirft die ganze Beobachtung.

Das Panel meldet „Braucht Aufmerksamkeit“ bei blockierten, unvollständigen, nicht wiederherstellbaren oder unbekannten Vorgängen und bei Datenträgern ohne Kennung, „Ersatz läuft“ bei offenen Vorgängen, sonst „Kein Ersatz offen“ (oder „Nicht bestätigt“, wenn RustFS den Stand nicht clusterweit bestätigt).

`deploy/appliance/rustfs-usage.py` liefert den Block. RustFS verlangt für diesen Lesezugriff `admin:Heal`. Dieses Recht erlaubt auch das Starten eines Heals (nicht zerstörend). Ohne das Recht fehlt der Block, und das Panel erscheint nicht. Ob das Nur-Lese-Konto das Recht bekommt oder der Beobachter dafür einen eigenen Schlüssel nutzt, wird beim Einbau des Beobachters ins Image entschieden.
