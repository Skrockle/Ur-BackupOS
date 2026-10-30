# Mehrere Adapter im gemeinsamen Runner

Entwicklung zu #14/#15 auf Rocky10 (192.168.1.119), 30. Oktober 2026. [Entscheidung und Sicherheitsprüfung](../architecture/2026-10-30-adapter-routing.md).

`jobs.NewRouter` verbindet bis zu acht interne ScopedAdapter mit disjunkten Policies und gleicher Jobartenmenge. Der bestehende Runner führt weiterhin allein Claims, Pool-/Lastprüfung, Leaseerneuerung und dauerhaften Abschluss aus. Vor erfolgreicher Inventur aller Adapter bleibt die gemeinsame Ausführung gesperrt. Fremde aktive Aufträge, widersprüchliche Fähigkeiten, partielle Inventurfehler und Abbruch sperren den Start. Die unveränderliche Gesamtscope bleibt innerhalb der vorhandenen 32-Policy-Grenze; eine Kind-/Policy-Kombination wird niemals durch eine zu breite Vereinigung neu autorisiert.

Die gescopte Historie enthält für jeden Adapter auch fehlgeschlagene und abgeschlossene Versuche. Jeder native Adapter muss zusätzlich sein vollständiges Repository-/Prozessinventar prüfen und fremde Artefakte ablehnen. Der Router verändert keine Abschlussbelege oder Outcomes. Es gibt keine dynamische Registrierung, keinen neuen Endpoint und keine neuen Rechte.

## Prüfstand

- RED: neue Routertests vor Implementierung wegen fehlendem `NewRouter` fehlgeschlagen; danach positiv und negativ geprüft.
- Gemeinsame Go-Tests und `go vet ./...` bestanden. Routertests prüfen kopierte Fähigkeiten, eindeutige Zuordnung, Typ-/Größenlimits, gesamte Historie, fremde aktive Jobs, konkurrierende/einmalige Recovery, Teilfehler und Cancellation. Ein echter Store-/Runnertest beweist, dass ein zweiter fehlerhafter Adapter vor jedem Claim sperrt.
- Echte native Probe `TestNativeRouterTwoAdaptersShareRunnerAndRestore`: zwei getrennte synthetische Quellen/Repositories, ein Controller/Vault und ein Runner mit zwei Workern. Beide Jobs erreichen erst mit nativem Journal-/Snapshotbeleg succeeded. Anschließend Originalquellen umbenannt, Restore in neue Ziele mit nativer Verifikation und vollständigem Dateimanifestvergleich bestanden; je eine synthetische Datei. Ein nicht unterstützter dritter Plan bleibt queued mit Attempt 0. Anschließender Neustart beider Adapter und des Controllers mit erneuter gemeinsamer nativer Inventur ebenfalls bestanden; Referenzen und Queue unverändert. Laufzeit 14,812 Sekunden; fixiertes restic 0.19.1/ubos.1, Go 1.27.3, Linux/amd64.
- Raceprüfung des gemeinsamen Jobpakets bestanden. Zusätzliche Router-/native Raceprobe einschließlich Restore und Neustart ebenfalls bestanden (nativ 14,692 Sekunden). Windows/amd64- und macOS/arm64-Crossbuilds bestanden; keine dortige Laufzeitfreigabe.

Lokale Prüfprotokolle liegen außerhalb des Repositories unter `work/qualification-logs/2026-10-30-adapter-router-{go,native,race,race-native}.txt`. Keine Secrets oder echten Quelldaten wurden verwendet. Es wurden keine Hostgeräte, Cloudziele oder Energieaktionen angesprochen.

## Offene Freigaben

Dies ist die gemeinsame Admissiongrundlage für mehrere Adapter, noch keine Integration eines Remoteagenten in die Abschlussautorität. Sourcehelper-/Dispatch-/Secretadmission, tatsächliche Prozessquieszenz und geschützte native Abschlussbelege müssen vor dessen Registrierung zusammenhängend angebunden werden. Kein Erfolg aus Agentmeldung oder Exitcode.

Die separate Labor-VM 192.168.1.173 bleibt unqualifiziert; diese Tests liefen ausschließlich auf Rocky10. Plattform-, Hardware-, unabhängige Sicherheits-/Betriebs- und vollständige v1-Gates bleiben offen. #14/#15 bleiben offen. GitHub-Lauf 41111379761 (Vorgängercommit efc1257) ist jetzt terminal fehlgeschlagen, ohne ausgeführte Schritte; Ubuntu-Check 124254205801 nennt fehlgeschlagene Kontozahlungen/Ausgabenlimit. Keine Abrechnungseinstellung geändert und kein CI-Erfolg daraus abgeleitet.
