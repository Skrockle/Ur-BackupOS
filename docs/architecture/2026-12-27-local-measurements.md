# Kapazität und Systemleistung ohne fremdes Programm (#33, #54)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden.
- REQ-OPS-001, REQ-OPS-002; SEC-018.
- Problem: Auf der Appliance zeigte die Speicherseite keine Kapazität und die Systemleistung keine Werte. Beide warteten auf einen Beobachter von außen, den das Image nicht enthält.

## Optionen und Entscheidung

Kapazität:

1. Nur-Lese-Konto im Speicherdienst. Es bräuchte einen weiteren Schlüssel mit Verwaltungsrechten zum Lesen, und ohne laufenden Speicherdienst gäbe es keine Zahl. Verworfen.
2. **Gewählt:** Der Server fragt die Belegung der acht eingehängten Datenplatten beim Kernel ab (`statfs`). Er braucht dafür weder einen Schlüssel noch Leserechte auf die Daten.

Der Speicherdienst verteilt jedes Objekt auf alle acht Platten, sechs Anteile Daten und zwei Parität (`EC:2` in `rustfs.service`). Nutzbar ist deshalb das Sechsfache der kleinsten Platte, frei das Sechsfache der Platte mit dem wenigsten freien Platz. Ändert sich diese Aufteilung, muss auch `poolDataParts` geändert werden.

- Ist eine Belegung nicht lesbar oder fehlen mehr als zwei Platten, steht dort keine Kapazität.
- Wer eine Beobachtungsdatei (`storage_observation_file`) einträgt, behält sie. Sie hat Vorrang.
- Daten je Rechner, Buckets und Objektzahl kennt nur der Speicherdienst. Diese Angaben fehlen auf der Appliance.

Systemleistung:

1. node_exporter in das Image aufnehmen. Das Paket liegt nicht in Rocky BaseOS, bräuchte eigene Pflege und einen weiteren Dienst mit Netzanschluss. Verworfen.
2. **Gewählt:** Der Server liest `/proc/stat`, `meminfo`, `loadavg`, `net/dev`, `diskstats` und `pressure/io` alle 30 Sekunden selbst. Das sind für jeden lesbare Dateien. Der Verlauf von 60 Minuten bleibt im Arbeitsspeicher.

Der Kernel von Rocky startet ohne Druckmessung (`pressure/io`). Dann zeigt „I/O-Wartezeit“ den Anteil der Prozessorzeit, der auf Platten wartet.

Der Eintrag `local_metrics` gehört zu den festen Einstellungen der Appliance. `host_metrics` für einen vorhandenen node_exporter bleibt möglich und hat Vorrang. Den Durchsatz je Datenplatte ordnet die Gerätenummer des eingehängten Dateisystems zu.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Verfügbarkeit der Anzeige. Backupdaten und Schlüssel werden nicht gelesen.
2. Vertrauensgrenzen: Nur Kernel und Server. Es gibt keinen neuen Dienst, keinen offenen Port und keine Zugangsdaten.
3. Angreifer und Fehler: Eine hängende Platte kann eine Abfrage blockieren. Es läuft höchstens eine, im Hintergrund, und keine Seite wartet länger als zwei Sekunden.
4. Rechte: unverändert. Der Dienst darf die geöffneten Platten weiterhin nicht lesen.
5. Datenerhalt: Die Abfragen schreiben nichts.
6. Wiederherstellung: nicht betroffen.
7. Alternativen: siehe oben.
8. Restrisiken: Die Zahlen beschreiben die Dateisysteme, nicht den Zustand des Speicherdienstes. „Frei“ heißt nicht, dass er gerade Backups annimmt.

## Nachweis und Freigabe

- Tests: gleiche und ungleiche Platten, eine fehlende, eine unlesbare und zu viele fehlende Platten; Kernelwerte, Raten, zurückgesetzte Zähler und fehlende Dateien.
- Appliance-Image in qemu mit acht Platten zu 8 GB: „Pool wird angelegt“ beim Anlegen, danach 49,9 GB von 51,0 GB frei, Seriennummern, Durchsatz und Systemleistung ohne Handarbeit. Nach einem Start ohne eine Platte steht dort „Eine Platte fehlt, Platz s3“.
- Die Seriennummer einer fehlenden Platte erscheint erst, wenn die Platzliste des Pools sie liefert.
- Temperatur und SMART: [Zustand der Platten](2026-12-27-disk-health.md).

Geändert am 30. Dezember 2026: Größe, Parität und nötige Platten folgen der [gespeicherten Aufteilung](2026-12-30-pool-geometry.md); die Zahlen hier gelten für den Achterpool.
