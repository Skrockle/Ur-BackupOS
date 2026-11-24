# AP04: Quellreads, TLS-Netzbytes und Speicherzuwachs getrennt gemessen

24. November 2026, Gitea #7; `REQ-DATA-001`–`REQ-DATA-003`, `REQ-PERF-001`. Linux/amd64-Entwicklungsnachweis für ein privates REST-Repository, kein allgemeiner Durchsatzbenchmark.

## Messgrenzen

- **Quellreads:** Die Rückgabewerte der `read`-/`pread64`-Syscalls des explizit gestarteten, gepinnten restic-Prozesses und seiner Threads werden für annotierte FDs unter der synthetischen Quellwurzel summiert. `strace -ff -y -s 0` protokolliert keine Nutzdatenpuffer, und der Go-Test zählt keine eigenen Manifestreads. Null ist beobachtet, nicht aus `total_bytes_processed` abgeleitet. Unterbrochene Tracezeilen werden je Thread strikt gepaart, fehlende Endmarker und beobachtete alternative Source-I/O-Formen abgewiesen. Keine Messung physischer Plattenreads, Page-Cache-Treffer oder sämtlicher möglicher Linux-Dateizugriffe beliebiger Engines.
- **TLS-Netzbytes:** Je Lauf frischer Loopback-Listener vor TLS. Gezählt werden die tatsächlichen `net.Conn`-Rückgabebytes am lokalen HTTPS-Empfänger in beide Richtungen, einschließlich TLS-/HTTP-Overhead, ohne Ethernet/IP/TCP-Header oder Wiederübertragungen. Der private Unix-Socket des Backends ist nicht Teil der Netzbytes. Keine Messung eines externen NICs oder einer RustFS-Strecke.
- **Zusatzbelegung:** Summe der logischen Größen regulärer Repositorydateien vor und nach abgeschlossenem Backup (ohne temporäre Locks nach Prozessende), nicht physisch belegte Blöcke. Native `data_added`/`data_added_packed` enthalten auch Baumdaten; nicht mit Netzbytes oder separater Speicherbelegung gleichsetzen. Die beobachtete Laufzeit enthält den Tracer und den Verbindungsabbau.

## VM-Ergebnis

Drei vollständige Läufe auf `ur-backupos-dev` als UID 1000; restic 0.19.1, rest-server 0.14.0-ubos.1 und strace 6.12 vor Ausführung per SHA-256 geprüft. Synthetische kleine Dateien, wiederholte/komprimierbare Daten und inkompressible Zufallsdaten. Jede Phase verarbeitet logisch 40.257.114 Byte. Geändert wurden 512 KiB in einer 4-MiB-Datei. Alle Werte der Tabelle sind tatsächlich gemessene Bytewerte, außer der Zahl neuer Datenblobs und der Laufzeit.

| VM-Lauf | Phase | Quellreads | TLS-Upload | TLS-Download | Repo-Zuwachs | Logisch | Neu roh | Neu gepackt | Neue Datenblobs | Laufzeit |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | Erstbackup | 40257114 | 12617844 | 4471 | 12594836 | 40257114 | 39973473 | 12592922 | 17 | 1.269s |
| 1 | Unverändert | 0 | 11362 | 13597 | 2803 | 40257114 | 2414 | 1906 | 0 | 814ms |
| 1 | Teiländerung | 4194304 | 1295442 | 17078 | 1282235 | 40257114 | 1808952 | 1281104 | 1 | 863ms |
| 2 | Erstbackup | 40257114 | 12617414 | 4471 | 12594407 | 40257114 | 39974609 | 12592573 | 15 | 1.314s |
| 2 | Unverändert | 0 | 11365 | 13337 | 2806 | 40257114 | 2416 | 1904 | 0 | 860ms |
| 2 | Teiländerung | 4194304 | 1538364 | 16842 | 1524830 | 40257114 | 2051516 | 1523710 | 1 | 879ms |
| 3 | Erstbackup | 40257114 | 12617469 | 4471 | 12594462 | 40257114 | 39974269 | 12592663 | 14 | 1.319s |
| 3 | Unverändert | 0 | 11359 | 13477 | 2800 | 40257114 | 2421 | 1904 | 0 | 827ms |
| 3 | Teiländerung | 4194304 | 1086474 | 16951 | 1073530 | 40257114 | 1600164 | 1072404 | 1 | 861ms |

Das unveränderte Backup liest keinen Dateiinhalt der Quelle und schreibt keine neuen Datenblobs, benötigt aber Netzverkehr und Speicher für Metadaten. Beim Teilbackup liest restic die gesamte geänderte Datei, überträgt jedoch deutlich weniger als beim Erstbackup. Native gepackte Daten inklusive Bäumen sind beim Erstbackup kleiner als die native Rohgröße. Das ist kein separat ermitteltes Kompressionsverhältnis je Datei. Für jeden VM-Lauf wurden erster und geänderter Punkt bei umbenannter Originalquelle über mTLS in getrennte Ziele restauriert und jeweils 264 Inhalts- und Metadateneinträge verglichen. Der [separate REST-Fehlernachweis](2026-11-24-ap04-rest-target-failures.md) deckt falschen Schlüssel, Quotenfehler und unerreichbaren Empfänger ab.

## Reproduktion

```bash
export URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/privater/pfad/restic-ubos.1
export URBACKUPOS_NATIVE_REST_SERVER_BIN=/absoluter/privater/pfad/rest-server-ubos.1
export URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborparent
export URBACKUPOS_NATIVE_STRACE_BIN=/usr/bin/strace

go test ./internal/nativelab -run '^TestNativeRESTTransferMeasurements$' -v -count=3 -timeout=4m
```

Nur mit synthetischen isolierten Quellen ausführen. Testdateien sind privat, der Tracer sieht die von ihm gestarteten Fixture-Prozesse, und nur Messsummen werden gemeldet. Nichts an CLI, Produktinstrumentierung oder Engineformat geändert. Kein S3-, Controller-Commit-, Dauerbetriebs- oder Produktnachweis.
