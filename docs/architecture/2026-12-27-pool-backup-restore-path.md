# Weg der Sicherungen in den Pool und zurück (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Entscheidungsvorlage (Claude im Auftrag von Justus). Status: **offen**. Keine Implementierung, keine Tests zu diesem Dokument; der Bestand ist aus dem Quelltext auf main 47d5bd8 gelesen.
- Ziel: ein echtes Backup mit Wiederherstellung über den [Datenpool im Image](2026-12-20-pool-create-rustfs.md).

## Bestand

| Strecke | Stand |
| --- | --- |
| Serverlokale Quelle → RustFS | Der S3-Adapter sichert (`local_jobs.s3`), im Labor qualifiziert. Läuft nur neben einer nicht leeren lokalen Bindung mit Quellprozess. `local-jobs-init` lehnt den S3-Abschnitt ab. |
| Rechner (Agent) → RustFS | Fehlt. `agent-provision` richtet nur ein lokales Repository auf demselben Host ein; die Abschlussprüfung lehnt S3 ab. |
| Rechner → Appliance (Netz) | Der [REST-Gateway](2026-10-30-rest-repository-gateway.md) mit mTLS besteht, ist aber über keine Serverkonfiguration einschaltbar (`NewWithReceiver` wird nur in Tests aufgerufen) und schreibt über rest-server in ein Verzeichnis, nicht nach RustFS. |
| RustFS → Wiederherstellung | Fehlt. Der [isolierte Restoreprozess](2026-10-31-restore-process-boundary.md) hat kein Netz und liest nur ein lokales Repositoryverzeichnis. Der S3-Abschnitt kennt keine Restoreziele. Bisherige S3-Restores waren direkte restic-Aufrufe im Labor. |
| Einrichtung im Image | Fehlt. `s3-source-provision` ist ein Kommando bei gestopptem Server; die Appliance hat keine Shell. |

## Zu entscheiden: Rechner → Pool

1. **Über die Appliance** (empfohlen): Der Agent nutzt weiter den REST-Gateway mit seinem Zertifikat. Hinter dem Gateway ersetzt eine begrenzte Objektablage auf S3 den rest-server. RustFS bleibt auf Loopback, S3-Schlüssel bleiben im Tresor der Appliance, vorhandene Objekte werden vor dem Schreiben erkannt und nicht ersetzt. Preis: eigener Code zwischen restic-REST-Routen und S3-Objekten. Das weicht von der Entscheidung vom 30. Oktober ab, die eine eigene REST-Engine verworfen hat. Verschlüsselung, Deduplizierung und Repositoryformat bleiben vollständig bei restic.
2. **Direkt in den Pool**: RustFS lauscht im LAN, jeder Rechner erhält eigene S3-Schlüssel. Kein Übersetzer nötig. Preis: RustFS wird im Netz erreichbar, langlebige Schlüssel liegen auf den Rechnern, Widerruf läuft getrennt vom Zertifikat. Ein übernommener Rechner kann seine Repositorykonfiguration durch eine neue Version ersetzen und das Repository damit bis zur Reparatur unlesbar machen ([Nachweis](../development/2026-11-16-rustfs-multipart-object-lock.md)); alte Versionen bleiben bis zum Ende der Sperrfrist geschützt.

## Unabhängig davon: Pool → Wiederherstellung

Vorschlag: Der Restoreprozess behält sein eigenes leeres Netz. Der Starter reicht nur einen einzigen Kanal zum RustFS-Endpunkt durch; TLS endet in restic mit der gepinnten CA. Kein Hostnetz, keine Kopie des Repositorys (die bei großen Beständen den Dienstbereich sprengen würde). Ziel, Schreibgrenzen und die unabhängige Inhaltsprüfung bleiben unverändert. Zu qualifizieren: Zugangsdaten ausschließlich über private Pipe, keine andere Adresse erreichbar, Abbruch und Wiederanlauf, Leserechte statt Schreibrechte.

## Sicherheitsbewertung (vorläufig)

1. Schutzgüter: alte Sicherungspunkte, Repositorykonfiguration, S3-Schlüssel, Restoreziel.
2. Vertrauensgrenzen: Rechner → Gateway (mTLS, aktueller Widerruf) → Tresor/S3-Schlüssel → RustFS auf Loopback. Bei Option 2 entfällt die Prüfung durch das Gateway.
3. Angreifer/Fehler: Überschreiben vorhandener Objekte, fremde Repositorypfade, Abbruch beim Schreiben, zwei gleichzeitige Schreiber desselben Objekts. Bei Option 1 müssen Existenzprüfung und Schreiben je Objekt zusammenfallen (bedingtes Schreiben in RustFS ist zu prüfen).
4. Rechte und Secrets: S3-Schlüssel nie in Argumenten, Logs oder Antworten.
5. Datenerhalt: Erfolg erst nach bestätigtem Backendabschluss; ein Upload ist kein Backupabschluss.
6. Wiederherstellung: Das Repository bleibt mit unverändertem restic direkt über S3 lesbar, ohne Gateway.
7. Alternativen: rest-server auf einem eigenen Verzeichnis statt RustFS umgeht die Plattenausfallsicherung des Pools und widerspricht der [RustFS-Entscheidung](2026-11-14-rustfs-primary-storage.md).
8. Restrisiken: siehe Preis je Option; keine Betriebsfreigabe.

## Reihenfolge nach der Entscheidung

1. Wiederherstellung aus dem Pool im Produktpfad.
2. Weg der Rechner in den Pool nach gewählter Option.
3. Einrichtung über die Weboberfläche (Quelle, Ziel, Repository, Schlüssel).
4. Laborlauf im Image: Backup eines zweiten Rechners, Neustart, Wiederherstellung, Inhaltsvergleich, Ausfall von zwei Platten.
