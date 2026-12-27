# Weg der Sicherungen in den Pool und zurück (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Entscheidungsvorlage (Claude im Auftrag von Justus). Status: Weg der Rechner entschieden (Justus, 27.12., Entscheidungskarte: „Über die Appliance“). Der Bestand ist aus dem Quelltext auf main 47d5bd8 gelesen.
- Ziel: ein echtes Backup mit Wiederherstellung über den [Datenpool im Image](2026-12-20-pool-create-rustfs.md).

## Bestand

| Strecke | Stand |
| --- | --- |
| Serverlokale Quelle → RustFS | Der S3-Adapter sichert (`local_jobs.s3`), im Labor qualifiziert. Läuft nur neben einer nicht leeren lokalen Bindung mit Quellprozess. `local-jobs-init` lehnt den S3-Abschnitt ab. |
| Rechner (Agent) → RustFS | Fehlte. `agent-provision` richtet nur ein lokales Repository auf demselben Host ein; die Abschlussprüfung lehnt S3 ab. |
| Rechner → Appliance (Netz) | Der [REST-Gateway](2026-10-30-rest-repository-gateway.md) mit mTLS besteht, ist aber über keine Serverkonfiguration einschaltbar (`NewWithReceiver` wird nur in Tests aufgerufen) und schreibt über rest-server in ein Verzeichnis, nicht nach RustFS. |
| RustFS → Wiederherstellung | Fehlt. Der [isolierte Restoreprozess](2026-10-31-restore-process-boundary.md) hat kein Netz und liest nur ein lokales Repositoryverzeichnis. Der S3-Abschnitt kennt keine Restoreziele. Bisherige S3-Restores waren direkte restic-Aufrufe im Labor. |
| Einrichtung im Image | Fehlt. `s3-source-provision` ist ein Kommando bei gestopptem Server; die Appliance hat keine Shell. |

## Rechner → Pool: Optionen und Entscheidung

1. **Über die Appliance** (gewählt): Der Agent nutzt weiter den REST-Gateway mit seinem Zertifikat. Hinter dem Gateway ersetzt eine begrenzte Objektablage auf S3 den rest-server. RustFS bleibt auf Loopback, S3-Schlüssel bleiben im Tresor der Appliance, vorhandene Objekte werden vor dem Schreiben erkannt und nicht ersetzt. Preis: eigener Code zwischen restic-REST-Routen und S3-Objekten. Das weicht von der Entscheidung vom 30. Oktober ab, die eine eigene REST-Engine verworfen hat. Verschlüsselung, Deduplizierung und Repositoryformat bleiben vollständig bei restic.
2. **Direkt in den Pool** (verworfen): RustFS lauscht im LAN, jeder Rechner erhält eigene S3-Schlüssel. Kein Übersetzer nötig. Preis: RustFS wird im Netz erreichbar, langlebige Schlüssel liegen auf den Rechnern, Widerruf läuft getrennt vom Zertifikat. Ein übernommener Rechner kann seine Repositorykonfiguration durch eine neue Version ersetzen und das Repository damit bis zur Reparatur unlesbar machen ([Nachweis](../development/2026-11-16-rustfs-multipart-object-lock.md)); alte Versionen bleiben bis zum Ende der Sperrfrist geschützt.

## Umgesetzt: Objektweg und Wiederherstellung aus dem Pool

`internal/objectrepo` übersetzt die begrenzten restic-REST-Routen genau eines Repositorys in S3-Objekte. Die Objektnamen entsprechen dem Layout, das restic selbst in S3 anlegt; das Repository bleibt deshalb ohne diesen Zwischenteil direkt mit restic lesbar.

- **Kein Ersetzen**: Geschrieben wird nur mit `If-None-Match: *`; RustFS beantwortet ein vorhandenes Objekt mit 412. Der Name eines Objekts ist der SHA-256 seines Inhalts. Der letzte Teil eines Uploads geht erst nach passender Prüfsumme an RustFS, ein falscher Inhalt wird nie zum Objekt. Dieselbe geprüfte Datei nochmals zu senden gilt als Erfolg ohne Schreiben.
- **Zwei feste Profile**: *Append* ergänzt Daten, Index, Snapshots und Locks. *Restore* liest und verwaltet nur die selbst angelegten Locks. Schlüssel und Konfiguration schreibt keines, Daten und Punkte löscht keines.
- **Vollständige Listen oder Fehler**: restic wertet eine fehlende Liste als leer. Fehlender Bucket, abgebrochene Seite oder unbekanntes Objekt enden deshalb als Fehler, nie als kürzere Liste.

Der Restoreprozess behält sein leeres Netz. Der erste Vorschlag (Kanal zum RustFS-Endpunkt mit TLS und Zugangsdaten in restic) ist durch einen engeren ersetzt: Das Repositoryverzeichnis des Prozesses enthält nur einen privaten Unix-Socket mit dem Profil *Restore*. Endpunkt, CA und S3-Schlüssel bleiben im Server. Supervisor und Worker lesen Konfiguration und Snapshot vor dem Start über denselben Kanal und vergleichen beide mit dem gebundenen Digest. Ziel, Schreibgrenzen, Journal und unabhängige Inhaltsprüfung sind unverändert.

Eine Restorebindung (`restore_only`) darf jetzt ein S3-Repository tragen. `native_config_sha256` muss dafür der echte Digest des Konfigurationsobjekts sein.

### Nachweise und Grenzen

In einem Cloud-Container, nicht auf der Labor-VM: gepinntes restic 0.19.1 und das unveränderte RustFS 1.0.7 (`rustfs-1.0.7-ubos.1`, nicht der AP36-Build) mit acht Verzeichnissen und EC:2.

- Sicherung über *Append*, `check --read-data` direkt über S3, Wiederherstellung über *Restore* mit gleichem Inhalt. *Restore* lehnt eine Sicherung ab, *Append* das Löschen eines Punkts (`TestObjectRepositorySichertUndStelltUeberRustFSWiederHer`).
- Acht gleichzeitige Schreiber desselben Objekts über zwei Verbindungen, falscher Inhalt (`TestObjectRepositoryErsetztKeineObjekte`).
- Dieselben Läufe gegen einen Bucket mit Object Lock (COMPLIANCE, 1 Tag).
- Produktrestore über den Server mit mTLS aus RustFS nach entferntem lokalem Repository, Inhalt und Metadaten gleich (`TestNativeAgentPointProductRestoreAusRustFS`). Der Punkt wurde lokal erzeugt und dann in den Bucket kopiert.

Offen: Lauf auf der Labor-VM und im Image, Abbruch und Wiederanlauf eines Restores aus S3, Ausfall von Platten, große Bestände. Eine Liste endet bei 1.048.576 Objekten je Art mit einem Fehler.

## Umgesetzt: Weg der Rechner in den Pool

```
restic auf dem Rechner → privater Socket → Agent → mTLS → Gateway der Appliance → internal/objectrepo (Append) → RustFS
```

- **Eine Bindung für beide Seiten**: Jede S3-Bindung in `agent_completion` öffnet genau ihr Repository für genau den gebundenen Rechner. Dieselbe Bindung prüft danach den Sicherungspunkt direkt über S3. Eine zweite Liste, die abweichen könnte, gibt es nicht. S3-Bindungen und der Verzeichnisempfänger (`NewWithReceiver`) schließen sich aus.
- **Rechner**: `launcher.remote` in der Agentkonfiguration. `repository_path` ist dann ein leeres privates Verzeichnis, in dem nur während eines Laufs ein Socket liegt. Der Rechner kennt weder RustFS-Adresse noch S3-Schlüssel. Vor dem Lesen der Quelle vergleicht der Launcher die Repositorykonfiguration mit `native_config_sha256`.
- **Rechte**: Der Rechner ergänzt Daten, Index, Punkte und Locks. Er legt keine Schlüssel oder Konfiguration an und löscht nur Locks. Das Zertifikat wird bei jeder Anfrage geprüft, ein Widerruf wirkt deshalb auch während eines Laufs.
- **Last**: Objektübertragungen belegen die 16 Plätze des Gateways und nicht mehr die acht gemeinsamen Anfrageplätze des Servers. Eine Sicherung verdrängt so keine Lebenszeichen anderer Rechner. Anfragen darüber hinaus warten bis zu einer Minute.
- **Abschluss**: Punkt, Manifest und Auswahl werden wie bei einem lokalen Repository geprüft. Ein Lock blockiert den Abschluss, solange er jünger als 30 Minuten ist (Grenze von restic). Ein älterer stammt von einem beendeten Lauf, etwa nach Stromausfall des Rechners; er bleibt liegen, verhindert aber keine spätere Bestätigung.

Je Repository ist ein eigener Bucket nötig, wie beim bestehenden S3-Adapter.

### Nachweise und Grenzen

Umgebung wie oben, im Cloud-Container: Der Produktserver vergibt den Auftrag, der Agent sichert über mTLS nach RustFS, der Server prüft den Punkt und bestätigt ihn. Danach liegt auf dem Rechner kein Repositoryinhalt, `check --read-data` ist fehlerfrei und der Inhalt lässt sich direkt über S3 wiederherstellen (`TestNativeAgentCompletionServerProcessUeberDieApplianceInRustFS`). Fremde Rechner, verbotene Routen, fremde Repositorykonfiguration, Weiterleitungen und das Übertragungsbudget sind durch Unittests abgedeckt.

Offen: Lauf auf der Labor-VM und im Image, zwei getrennte Maschinen, Verbindungsabbruch und Neustart der Appliance während einer Sicherung, mehrere Rechner gleichzeitig, große Bestände, Durchsatz. Eine Mengengrenze je Rechner fehlt: Ein übernommener Rechner kann seinen Bucket füllen. Die Einrichtung muss deshalb eine Quota je Bucket festlegen.

## Sicherheitsbewertung (vorläufig)

1. Schutzgüter: alte Sicherungspunkte, Repositorykonfiguration, S3-Schlüssel, Restoreziel.
2. Vertrauensgrenzen: Rechner → Gateway (mTLS, aktueller Widerruf) → Tresor/S3-Schlüssel → RustFS auf Loopback. Bei Option 2 entfällt die Prüfung durch das Gateway.
3. Angreifer/Fehler: Überschreiben vorhandener Objekte, fremde Repositorypfade, Abbruch beim Schreiben, zwei gleichzeitige Schreiber desselben Objekts. Existenzprüfung und Schreiben fallen durch das bedingte Schreiben in RustFS zusammen.
4. Rechte und Secrets: S3-Schlüssel nie in Argumenten, Logs oder Antworten.
5. Datenerhalt: Erfolg erst nach bestätigtem Backendabschluss; ein Upload ist kein Backupabschluss.
6. Wiederherstellung: Das Repository bleibt mit unverändertem restic direkt über S3 lesbar, ohne Gateway.
7. Alternativen: rest-server auf einem eigenen Verzeichnis statt RustFS umgeht die Plattenausfallsicherung des Pools und widerspricht der [RustFS-Entscheidung](2026-11-14-rustfs-primary-storage.md).
8. Restrisiken: siehe Preis je Option; keine Betriebsfreigabe.

## Reihenfolge nach der Entscheidung

1. Wiederherstellung aus dem Pool im Produktpfad (umgesetzt, Laborlauf offen).
2. Weg der Rechner in den Pool über die Appliance (umgesetzt, Laborlauf offen).
3. Einrichtung über die Weboberfläche (Quelle, Ziel, Repository, Schlüssel).
4. Laborlauf im Image: Backup eines zweiten Rechners, Neustart, Wiederherstellung, Inhaltsvergleich, Ausfall von zwei Platten.
