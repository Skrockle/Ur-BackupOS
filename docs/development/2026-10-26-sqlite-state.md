# AP01: Dauerhafter Serverzustand

Fortschreibung vom 27. Oktober: [AP02](2026-10-27-persistent-jobs.md) ergänzt Schema 2 und interne Jobsteuerung. Die folgenden Schema-1-Angaben dokumentieren den ursprünglichen AP01-Stand. [AP03](2026-10-27-managed-identities.md) verwendet inzwischen Schema 3; vorhandenes Schema 1 oder 2 benötigt ausdrücklich `state-migrate` mit geprüfter Vorherkopie. Periodische Selbstsicherung und vollständiges Recoverybundle bleiben Folgearbeit AP20.

[Issue #11](https://github.com/Skrockle/Ur-BackupOS/issues/11), [Sicherheitsentscheidung](../architecture/2026-10-26-sqlite-state.md), [Arbeitsplan](../superpowers/plans/2026-10-26-sqlite-state.md). Dies ist die erste persistente Verwaltungsbasis; noch keine Auftragsausführung oder vollständige verschlüsselte Selbstsicherung.

## Schnittstellen und Schema

`internal/state.Initialize(ctx, dir)` legt ausschließlich ein neues privates Verzeichnis mit Datenbank an. `Open(ctx, dir)` öffnet nur vorhandenen passenden Zustand. Beide liefern einen `Store`; `Close()` gibt SQLite und den exklusiven Prozesslock frei. Zunächst Linux/macOS; Windows-ACL-/Lockbetrieb für State bleibt gesperrt.

Schema 1 hat die feste Anwendungskennung `0x55524231`, 4096-Byte-Seiten, maximal 64 MiB Datenbank und je höchstens 4096 Quellen, Ziele, Policies und Jobs. SQL-Schema, Integrität und Fremdschlüssel werden geprüft. Die Anfangsmigration ist atomar; unbekannte Versionen, fremde Tabellen/Trigger oder beschädigte Daten ergeben Fehler. Es gibt keine stille Neuinitialisierung oder automatische Rückwärtsmigration.

| Operation | Gespeicherter Inhalt |
| --- | --- |
| `CreateSource(ctx, Source)` | Quellen-ID und Typ Linux/Windows/QNAP/Unraid/macOS; keine Freigabe einer Plattformfähigkeit. |
| `CreateTarget(ctx, Target)` | Ziel-ID und Typ local/usb/s3; keine Secrets oder Mountfreigabe. |
| `CreatePolicy(ctx, Policy)` | Policy-ID und vorhandene Quellen-/Zielreferenz. |
| `Enqueue(ctx, Job)` | Eindeutiger Job mit vorhandener Policy, ausschließlich `queued`. |
| `Snapshot(ctx)` | Konsistente deterministisch sortierte Metadaten, begrenzt gelesen. |
| `Backup(ctx, newDirectory)` | Native konsistente Onlinekopie mit Schema-/Integritätsprüfung und Flush. |

IDs bestehen aus 1–64 kleinen ASCII-Buchstaben/Ziffern mit `-`/`_` innerhalb der Kennung. Keine Passwörter, Nutzdaten, Chunkkataloge oder ausführbare Konfiguration werden hier gespeichert. Jobübergänge, Leases, Erfolg und Backendabgleich sind AP02. Objektlimits/Dateigröße ersetzen nicht die noch ausstehende freie Reserve-/WAL-Überwachung auf dem qualifizierten lokalen XFS.

## Explizit initialisieren und starten

Mit dem lokal gebauten `urbackupos-server` und selbst gewählten neuen Testpfaden:

```sh
.build/urbackupos-server state-init --dir /absolute/private/new-state
```

Der übergeordnete Ordner muss bereits existieren. Elternpfade werden kanonisiert und bis zur Wurzel auf vertrauenswürdigen Besitz und fehlende Schreibrechte anderer Benutzer geprüft; vertrauenswürdig besessene Sticky-Verzeichnisse wie `/tmp` sind zulässig. Die Initialisierung erzeugt 0700/0600; fremde bestehende Bestände werden nicht umberechtigt. Für den Produktbetrieb ist lokales qualifiziertes verschlüsseltes Storage erforderlich. Keine Netzwerkdateisystemfreigabe aus diesen Tests ableiten.

In der vorhandenen privaten Serverkonfiguration optional `state_dir` auf dieses Verzeichnis setzen. Der Server öffnet es nach TLS-Prüfung und vor dem Listener. Fehlt es oder hält ein anderer Controller den Lock, scheitert der Start. Ohne `state_dir` bleibt der bisherige read-only Entwicklungsserver nutzbar. `/api/v1/status` meldet bei erfolgreicher Zustandsabfrage `state_available=true` und reine Objektsummen; Objektkennungen und Inhalte werden nicht ausgegeben. `/readyz` bleibt 503 und `backup_ready=false`.

## Onlinekopie und isolierter Wiederanlauf

Im laufenden Prozess verwendet `Store.Backup` die native SQLite Online Backup API. Kopie und andere Storeoperationen sind zunächst über eine gemeinsame begrenzte Zugriffsschranke koordiniert; fachliche Schreiber warten während der Kopie. Es wird keine offene `.db` per Dateikopie gesichert. Die Routine prüft Kontext/Arbeitslimit pro Seitenschritt, nativen Abschluss, Zielverbindungsende, Integrität, Schema und Datei-/Verzeichnisflush. Ein vorhandenes Ausgabeverzeichnis wird abgewiesen. Ein Fehler bestätigt keinen erfolgreichen Export; eigene unvollständige Ordner oder ein unbestätigter finaler Name hinter der Flushgrenze können zur Diagnose verbleiben.

Für einen kontrollierten CLI-Lauf bei beendetem Server:

```sh
.build/urbackupos-server state-backup \
  --dir /absolute/private/new-state \
  --out /absolute/private/new-state-backup
```

Die CLI öffnet keine zweite aktive Controllerinstanz; bei laufendem Server scheitert sie am Lock. Automatische 15-Minuten-Sicherung und eine autorisierte Verwaltungsaktion werden erst mit der Jobsteuerung ergänzt. Nach Erfolg kann die Kopie über `Open` beziehungsweise eine darauf gerichtete private Serverkonfiguration isoliert geöffnet werden. Keine Produktionsdaten überschreiben; künftige AP02-Leases und Backends benötigen nach Restore einen expliziten Abgleich.

Die Kopie ist eine private SQLite-Datei mit Metadaten, noch kein verschlüsseltes Recoverybundle. Geheimnisse, LUKS-Header, externe Aufbewahrung und vollständiger Appliancewiederaufbau gehören zu AP20. Reale XFS-/Stromausfallabnahmen bleiben als eigene Betriebsnachweise offen.

## Abhängigkeit und Lizenz

`modernc.org/sqlite v1.61.0` und passendes `modernc.org/libc v1.79.0` sind gepinnt; die Mindestabhängigkeit hebt `golang.org/x/sys` auf v0.49.0. Moderne SQLite-Transaktions-/Backupfunktionen stammen aus der Fremdengine; unsere Go-Codebasis implementiert die sicheren Ein-/Ausgangs- und Zustandsverträge. BSD-Lizenzhinweis des Treibers siehe [Lizenznotiz](../licenses/modernc-sqlite.txt); vollständige transitive Lizenz-/Releaseinventarisierung bleibt Teil AP19.
