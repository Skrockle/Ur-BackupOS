# Interner Backup-Metrikvertrag

`internal/monitoring` ist ein wiederverwendbarer Go-Baustein für den späteren Controller, kein installierter Netzwerkdienst. Er startet keinen Listener und führt keine Backup-, SQLite-, Geräte- oder Cloudoperation aus. Seine 13 Gaugefamilien folgen der [Monitoringentscheidung](../architecture/2026-10-25-prometheus-monitoring.md).

## Zustandsübergabe

Der Controller veröffentlicht nach einem bestätigten Zustandsabgleich einen vollständigen `monitoring.Snapshot` über `store := monitoring.NewStore()` und `store.Publish(snapshot)`. `monitoring.NewHandler(store)` liefert einen internen HTTP-Handler. Ein Scrape liest genau einmal eine unabhängige Kopie; er veröffentlicht keine neue Beobachtung und bestätigt keinen Backendabschluss.

`ObservedAt` ist der Zeitpunkt der tatsächlichen Zustandserfassung. Der spätere Controller muss ihn zusammen mit den bestätigten Backendereignissen aus seinem vertrauenswürdigen Zustand beziehen. Weder ein eingehender Agentenbericht allein noch `time.Now()` beim Scrape ist eine erfolgreiche Zustandsbestätigung. Persistenz, Agentenauthentizität und Backendabgleich werden durch dieses Paket nicht implementiert.

| Synthetischer Testfall | Erwartete Aussage |
| --- | --- |
| Frischer gültiger Zustand | Eigene Status-/Zeitfamilien und konfigurierte Fachwerte. Recoveryzeit und späterer Archivabschluss bleiben getrennte Zeitwerte. |
| Konfiguriert, noch nie erfolgreich | Gültiger Snapshot; betreffende Erfolgswerte sind 0. Nicht mit einem unbekannten Zustand verwechseln. |
| Alter gültiger Zustand | Unveränderter alter Beobachtungszeitpunkt; Sammlung macht ihn nicht frisch. Externe Frischeregel muss den Alterungszustand erkennen. |
| Ungültiges Update nach gültigem Zustand | Store verwirft alle Fachwerte, exportiert `snapshot_valid=0` und erhält nur den vorherigen Erfassungszeitpunkt als Diagnose. |
| Entfernter Bereich | Serien verschwinden beim nächsten gültigen vollständigen Snapshot; keine langlebigen GaugeVec-Altwerte. |

Policy-/Ziel-IDs müssen interne nicht sprechende Kennungen sein. Der Validator prüft Syntax und Referenzen; er kann nicht erkennen, ob ein Controller unter einer syntaktisch gültigen Kennung einen echten Hostnamen kodiert. Diese Zuweisung bleibt ein Controllervertrag. Keine Backup-/Job-/Snapshotnamen, Pfade, Buckets, Secrets oder dynamischen Fehlertexte als Labels weiterreichen.

## Grenzen und Abfrage

Maximal 256 Policies, 256 Ziele und 1.024 konfigurierte Paare. Jedes Ziel hat genau einen Struktur- und einen Inhaltsprüfwert. Das aktuelle Familienmodell ergibt maximal 7.172 Serien und bleibt unter dem zusätzlichen Budget von 20.000. Limits werden vor Kopien/Metric-Materialisierung geprüft. Auch fremde `SnapshotSource`-Implementierungen durchlaufen die Validierung.

Alle gesetzten Zeiten sind positiv und nicht später als `ObservedAt`; Nullzeit heißt „noch nie“. Unix-Sekunden werden als Gaugewerte einschließlich Sekundenbruchteilen ausgegeben, ohne Sampletimestamps. Kein `UnixNano`-Überlauf für Zeitpunkte nach 2262. Die Prüfung belegt keine reale Uhrzeit oder Zeitsynchronisation; das ist später im Controller/Host zu qualifizieren.

Der Handler erlaubt nur GET `/metrics`, keine Queryparameter, Filter oder Debugrouten. Keine globale Go-/Process-Registry, keine Fehlertexte aus Eingaben. Zwei gleichzeitige Sammlungen, fünf Sekunden HTTP-Antwortfrist und deaktivierte Kompression begrenzen den internen Pfad. Eine abgelaufene HTTP-Frist beendet keine beliebige Go-Funktion; Quellen müssen ohne I/O zeitnah liefern. Noch arbeitende Sammlungen halten ihre Plätze bis zum tatsächlichen Abschluss. Beliebig blockierende oder panikende Fremdquellen sind keine unterstützte Integration.

Der spätere Server muss mTLS, getrennte Scraperidentität, Managementbindung, Header-/Verbindungs-/Schreibgrenzen und Firewall davor erzwingen. Der interne Handler ist **kein öffentlich freizugebender unauthentifizierter Endpunkt**. Echte Jobpersistenz, Alarm-/Zertifikats-/Lastabnahme und unabhängig nachgewiesene Restores bleiben gesonderte Aufgaben. Die individuelle externe Prometheus-Konfiguration ist ein davon unabhängiges Betriebsextra.

## Prüfungen

`go test -race ./internal/monitoring` prüft Validierung, Kopien, Parallelität, Fehlerzustände, Seriengrenzen, Expositionswerte, entfernte Objekte, Parameterablehnung, Überlast und Timeout. `make check` prüft das Gesamtmodul. Cross-Compilation bestätigt nur Buildfähigkeit. Ergebnisse und verbleibende Grenzen im [M0mon-a-Nachweis](../superpowers/plans/2026-10-25-m0mon-a-progress.md).
