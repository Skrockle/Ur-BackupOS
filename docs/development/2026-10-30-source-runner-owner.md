# Lokaler Quellprozess am gemeinsamen Runner

Entwicklungsblock vom 30./31. Oktober 2026, AP04 #14 / AP05 #15; [Entscheidung und Sicherheitsprüfung](../architecture/2026-10-30-source-runner-owner.md). REQ-ARCH-002, REQ-JOB-001/003, REQ-CLIENT-001/002; SEC-006/008/011/012/016/020/021. Rocky10 192.168.1.119, Linux/amd64, Landlock ABI 6, Go 1.27.3. Separate Labor-VM 192.168.1.173 unverändert ohne Zugangs-/Ausführungsnachweis.

## Anschluss

`restic.Config.SourceProcess` aktiviert ausdrücklich einen privaten lokalen Prozesspfad für den bestehenden Adapter. Derselbe Runner und Store besitzen Claim, Last-/Poolprüfung, erneuerbare Lease und Resolve. Derselbe Vaultconsumer übergibt das Passwort ausschließlich per Pipe. Derselbe geschützte Request-/Resultjournalowner und unabhängig erneut gelesenes natives Snapshot-/Cipherdigest-/Repositoryinventar bestätigen den Abschluss. Der vorhandene direkte lokale Adapter bleibt unterstützt; es gibt keine zweite Steuerung und keine automatische Produktregistrierung.

Private Konfiguration pinnt Launcherdatei/SHA256, separate Scratchdirectory und maximale Laufzeit. Pro Binding werden unveränderlicher Sourceprofilbundle und SHA256 gebunden. Profilroot muss zur bisherigen SourcePath passen. Der erste lokale Anschluss übernimmt dessen vorhandene Fähigkeit: ganze Rootauswahl `.` mit optionalen literalen Ausschlüssen, ausdrücklich live-files und unprivilegiert. Mehrfach-/Unterpfadauswahl bleibt im allgemeinen Sourceprofil vorhanden, ist aber an diesem Adapter noch nicht qualifiziert. v1-Umfang bleibt davon unberührt.

Scratch, Journal, State, Vault und Source-/Repo-/Profilpfade werden gegen Überlappung geprüft. Der native Quellworker erhält keinen Journal-/State-/Vaultdescriptor. Das Journal bleibt außerhalb seines Landlock-Schreibbereichs. Sourceprofile werden über den gemeinsamen Owner geöffnet, gegen die private Bundlepin und Rootidentität geprüft und als gehaltene Rootfähigkeiten übergeben. Exportierte Profilwerte sind defensive Kopien. Launcher- und Enginepins werden auch vor erneuter Verwendung verifiziert.

Der private Plan trägt die Controllerinstanz. Das kleine gemeinsame Paket `backuptags` liefert dann exakt die vier vorhandenen typisierten Instance-/Policy-/Job-/Execution-Tags. Standalone-Launcher ohne Controllerinstanz behalten ihren separaten bisherigen Labortagpfad; dieser ist kein Controllercommit. Keine freien Tags, Kommandos, Hooks oder Netzwerkziele.

## Technischer Datenfluss dieses lokalen Profils

```mermaid
flowchart LR
  Runner[Eigener Go-Runner] --> Adapter[Eigener restic-Adapter]
  Vault[Eigener Vaultconsumer] -->|Passwortpipe| Supervisor[Eigener gepinnter Supervisor]
  Adapter -->|Claim und privater Plan| Supervisor
  Supervisor --> Worker[Eigener begrenzter Worker]
  Worker --> Engine[Externes gepinntes restic]
  Engine --> Repo[Lokales Repository]
  Supervisor -. private Quieszenzpipe .-> Adapter
  Adapter -->|unabhängiger Inventarabgleich| Repo
  Adapter --> Journal[Privates Controllerjournal]
  Adapter -->|geprüfter Abschluss| Runner
  Scratch[Separater Scratchroot] --- Worker
  classDef own fill:#dbeafe,stroke:#2563eb,color:#172554
  classDef external fill:#ffedd5,stroke:#ea580c,color:#431407
  class Runner,Adapter,Vault,Supervisor,Worker own
  class Engine external
```

Das Diagramm zeigt Prozess- und Belegfluss, keine Produktoberfläche. Der Worker hat keine Journal-/State-/Vaultfähigkeit. Die private Quieszenzpipe bestätigt keinen Backupabschluss; dieser bleibt beim unabhängigen Journal-/Inventarowner.

## Privater Prozessbeleg

Expliziter Launcheraufruf `run-owned` erhält zusätzlich FD11 als ausschließliche Supervisor-Schreibpipe. Vorhandene FDrollen dürfen diese Pipe nicht aliasieren. Der Worker erhält sie nicht; vor seinem exec sind unbekannte FDs einschließlich dieser Pipe close-on-exec. Native Probe prüft die fehlende Belegpipe und den erhaltenen kooperativen Guard FD10 am tatsächlich gestoppten Engineprozess.

Ein Beleg ist ein einzelnes strikt decodiertes Objekt bis 1024 Bytes mit Format, ExecutionID, möglichem Start, bestätigter Quieszenz und Rückgabecode. Fehlende/null-/zusätzliche/mehrdeutige Felder, falsche Ausführung und widersprüchlicher Exit werden abgewiesen. Vor Planannahme kann die ExecutionID leer sein, jedoch nur bei bestätigt nicht gestartetem Worker. Nach Start wird Quieszenz ausschließlich nach tatsächlichem Wait und leerer eigener Workerprozessgruppe bestätigt. Timeout bleibt unbestätigt. Dies ist lokale Kommunikation eines vom Owner gestarteten gepinnten Programms, kein Netzwerk-Agentenbericht und kein Backupcommit.

Der Adapter hält den erzeugenden OS-Thread bis zum Supervisor-Wait. Bei Abbruch signalisiert er zuerst den eigenen Supervisor; dessen vorhandener Stop-/Waitpfad beendet den Worker. Bounded WaitDelay bleibt die harte Rückfallebene. Steuerfeed wird gejoint, Belegpipe begrenzt und mit eigener Lesefrist gelesen. Keine Secretwerte in Belegen/Argumenten/Umgebung.

Fehlender oder widersprüchlicher Beleg sowie unbestätigtes Ende fencen den gesamten Adapter bis zum Neustart. Weitere Inspect-/Execute-Aufrufe geben keine Quieszenz und keine neue Vaultfreigabe aus. Der gemeinsame Runner persistiert den unbekannten Zustand und stoppt seine Arbeitsannahme über `jobs.ErrAdapterFenced`; kein fortgesetztes Rechnen im selben Owner. Close meldet die Unsicherheit. Beim Wiederanlauf müssen Journal- und Scratchguard neu exklusiv übernommen werden. Modellprüfung zeigt, dass ein geerbter Guard den neuen Scratchowner auch nach Schließen des ursprünglichen Owners blockiert, bis die letzte geerbte Referenz endet. Reale Rechte-/Hosttrennung und Schutz gegen kompromittierten Root-/Parentcode bleiben eigenständige Freigabegates.

Ein bestätigter Abbruch vor Workerstart hat keinen nativen Exitcode: der Journaladapter verwendet -1 statt des Supervisorcodes. Bei inzwischen geschlossenem Startfenster kann der unverändert geschützte Deferpfad greifen. Ein begonnener Worker wird konservativ als möglicher nativer Start behandelt. Exit 0 oder Prozessbeleg allein genügen niemals zum erfolgreichen Backup.

## Prüfung und Grenzen

- Funktionaler RED/GREEN-Test: Ein gefenceter Adapter ließ den Runner zuvor bis zur äußeren Frist weiterlaufen; danach speichert er Unknown/reconciling und stoppt. Zweiter RED/GREEN-Test: Supervisorcode 126 bei nicht gestartetem Worker war kein gültiger nativer Abwesenheitsbeleg; Normalisierung auf -1 korrigiert dies.
- Erste native Ownerprobe: gemeinsamer Runner/Vault, gepinntes Quellprofil, Supervisor-/Workerprozess, private Quieszenz, geschützter Commit, Controller-/Adapterneustart und isolierter Restore (264 Manifesteinträge) bestanden.
- Fehlender Beleg durch ausdrücklich falsches privates Programmbinding führt zu Unknown, keiner erneuten Ausführung/Vaultfreigabe und unsicherem Close. Eigener nativer Runnertest stoppt nach genau einem Versuch, Job bleibt reconciling ohne Erfolgsreferenz.
- Drei native Exit-3-Teilfehler behalten verworfene Punkte; Job scheitert nach drei begrenzten Versuchen ohne gesunde Referenz. Wiedergeöffnetes natives Inventar akzeptiert die erhaltenen verworfenen Artefakte.
- Private Belegpipe ist am tatsächlichen Nativeworker nicht vorhanden; FD10-Guard bleibt erhalten. Steuer-EOF führt zu tatsächlichem Gruppenende und explizitem quieszentem Beleg ohne Snapshot. stdout-Alias wird vor Ausführung abgewiesen. Abgelaufenes Owned-Startfenster muss explizit keinen Worker belegen.

Abschließender gezielter nativer Lauf bestanden (60,311 Sekunden); Go-Gesamttests, Gesamtrace, Vet und Crossbuilds Windows/amd64 sowie macOS/arm64 bestanden. Vollständige native Racematrix am endgültigen Stand bestanden (303,668 Sekunden), einschließlich der neuen Quelleigentümer-/Beleg-/Teilfehler-/Fencing-/Abbruch-/Wiederanlauffälle sowie der bestehenden Vault-/mTLS-/Gateway-/Schema-/Restorematrix. Ein früherer vollständiger Racelauf vor der zusätzlichen No-Worker-Korrektur bestand ebenfalls (305,808 Sekunden); er wird nicht als alleiniger Nachweis des Endstands verwendet. Protokolle unter `work/qualification-logs/2026-10-30-source-runner-{go,race,native,full-native}.txt` werden vor Veröffentlichung auf nicht öffentliche Inhalte geprüft. Synthetische Daten, keine Geräte-/Produktions-/Cloud-/Power-/Kostenänderungen.

Entwicklungslauncher aus 89e6509+dirty, kein signiertes Releaseartefakt:

| Profil | SHA256 |
| --- | --- |
| source-exec-owner-dev, CGO=0 | `5849d84f031051ca48a19c3e9747c1af6baa1f758be48114f4619c5d038a742f` |
| source-exec-owner-race | `9d6edf389bec1ea2c2ccd60117c83c7453ed8c231ac4afd64f470b553c176ec6` |

Gepinnte externe Engines gemäß [Buildprofilen](../../deploy/backends/README.md) unverändert. Keine Paket-/v1-Freigabe. Konkreter Remoteagentendienst, kontrollierte Registry-/Installations-/Mount-/Repository-/Helperadmission, breitere Auswahl, privilegierte Konsistenzprofile, reale Source-/Zielplattformen, NAS-/Hardware-/Energie-/unabhängige Sicherheits-/Betriebsabnahmen und erfolgreicher CI-Gate bleiben offen. Der private lokale Owner ist kein öffentlicher Agentengrantendpunkt.

## Abhängigkeitsprüfung

`govulncheck` 1.9.0 prüfte 41 Rootpackages, 29 Module und die Go-1.27.3-Standardbibliothek: keine erreichbaren betroffenen Symbole und keine betroffenen importierten Packages. Ein Modulhinweis betrifft [GO-2026-5932 / golang.org/x/crypto/openpgp](https://pkg.go.dev/vuln/GO-2026-5932); dieses Package wird nicht importiert. Das ist kein pauschaler Beweis, dass alle Abhängigkeiten oder Zielplattformen frei von Sicherheitsproblemen sind. Einfacher und ausführlicher Scan werden als Protokoll erhalten. Der Source-Launcher-Depsgraph enthält weiterhin weder State-/Vault- noch age-/Ausstellercode.

## Versionierte Prüfprotokolle

[Go-Gesamttests](evidence/2026-10-30-source-runner-go.txt), [Gesamtrace](evidence/2026-10-30-source-runner-race.txt), [gezielte native Probe](evidence/2026-10-30-source-runner-native.txt), [endgültige native Racematrix](evidence/2026-10-30-source-runner-full-native.txt), [Vulnerabilitätsscan](evidence/2026-10-30-source-runner-vuln.txt) und [ausführlicher Scan](evidence/2026-10-30-source-runner-vuln-verbose.txt) enthalten geprüfte synthetische Ausgaben. Das Dateidatum bezeichnet den Beginn des über den 31. Oktober laufenden Entwicklungsblocks. Keine separate VM-, unabhängige Sicherheits- oder Releaseabnahme.
