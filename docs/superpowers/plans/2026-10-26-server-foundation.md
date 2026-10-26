# Servergrundlage: Arbeitsvertrag und Ausführungsstand

Stand: 26. Oktober 2026. [Umfang/Sicherheitsentscheidung](../../architecture/2026-10-26-v1-server.md).

## Ziel und Grenzen

Proxmox/PBS aus v1 und aktiven Serverplänen entfernen; später ausschließlich Proxmox-Clientteil. Anschließend ein ausführbares `urbackupos-server` mit mTLS, getrennten read-only Status-/Monitoringidentitäten und bestehendem Metrikvertrag bauen. Kein UI, keine persistente Jobausführung, keine Backupfreigabe in diesem Teilabschnitt.

Anforderungen: REQ-ARCH-001–003, REQ-MON-002/003 teilweise, REQ-OPS-003; SEC-004/005/006/008/011/012/020/021/022. Geheimnisse nur aus geschützten expliziten Dateien; keine produktiven Testziele. Sicherheitsbewertung im verknüpften Dokument.

## Ausführung

- [x] Konzept, Anforderungen, Agentenvorgaben, Roadmap und beide Grafiken an v1 anpassen; historische Laborbelege erhalten und als überholt einordnen.
- [x] `internal/server` mit Konfigurationsprüfung, autorisierten Handlern, TLS und Shutdown; Negativtests zuerst fehlschlagend ausführen.
- [x] `cmd/urbackupos-server` an gemeinsame Buildidentität und striktes JSON anbinden; Beispiel unter `deploy/server/`, Startanleitung und lokales Buildziel. Entwicklungskanal nicht ungeprüft erweitern.
- [x] Echte synthetische Loopback-mTLS-Anfragen, Rollen-/Zertifikats-/Methoden-/Parameterfehler, Konfigurationsgrenzen und Shutdown prüfen; Gesamt-Go-Tests, Vet, Formatierung, Grafik und Dokumentlinks prüfen. Lokaler Race-Versuch wegen fehlendem C-Compiler/CGO nicht ausführbar; GitHub-CI separat auswerten.
- [x] Ergebnis/Limitierungen dokumentieren, committen und GitHub-Stand aktualisieren. Implementierungscommit `67fdc25496003d1460e9fa69a91ee887395cd0f5` auf main; vollständige CI erfolgreich.

## Wiederanlauf und Rückfall

Start nur nach vollständiger Konfigurations-/TLS-Prüfung; Fehler öffnet keinen Listener. Neustart liest eine neue feste Identitätsliste und verwirft alte Verbindungen. SIGINT/SIGTERM endet mit begrenztem Shutdown. Keine persistenten Geschäftsänderungen oder Migrationspflicht in diesem Abschnitt; vorhandene Programme bleiben nutzbar.

## Nachweise

Linux amd64, Go 1.27.3 aus offiziellem Archiv; SHA256 `65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40` vor Verwendung bestätigt. Beide neuen Testpakete zuerst RED wegen fehlender Implementierung, anschließend GREEN. Zusätzlicher Startfehler für abgelaufenes Serverzertifikat funktional RED beobachtet und korrigiert.

`go test -count=1 ./...`, `go vet ./...` und `gofmt -l cmd internal` bestanden (Formatprüfung ohne Ausgabe). Zehn neue Top-Level-Tests einschließlich echter Loopback-TLS-Rollenmatrix, fremder/fehlender/abgelaufener/falsch verwendbarer Clientzertifikate, unbekannter erlaubnisloser CA-Identität, Klartextabwehr, Kapazitätsfreigabe und Kontextabbruch. `go build -trimpath -buildvcs=true -o .build/urbackupos-server ./cmd/urbackupos-server` und `--version` bestanden; vor Commit erwartungsgemäß `modified=true`.

`make` und ein C-Compiler sind in dieser Entwicklungsumgebung nicht installiert; direkte Go-Befehle ersetzen hier `make server`. `go test -race` meldet fehlendes CGO und wurde lokal nicht als bestanden gewertet. Die bestehende CI prüft native Linux-/macOS-Races und Windows-Tests nach Veröffentlichung. Alle geänderten Markdownverweise/Codeblöcke und SVG-XML geprüft; SVG mit `rsvg-convert` gerendert und visuell geprüft. Keine neue Modulabhängigkeit, kein Hostdienst installiert.

Nachweisstufe: begrenzte Server-/TLS-Integration mit synthetischen Identitäten. Persistente Jobs, produktive Zertifikatsverwaltung/Audit, unabhängiger Sicherheitsreview und echte Backup-/Restorefreigabe bleiben offen. Nächster Serverausbau: SQLite-Zustand/Jobs nach M0e und ein tatsächlicher restic-Backup-/Restorepfad nach M0c/M1, auf derselben Servergrundlage.

GitHub-Nachweis für exakt den Implementierungscommit: [CI 40407767493](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40407767493), alle acht Jobs erfolgreich: native Tests/Vet auf Linux, Windows und macOS, Race Detector auf Linux/macOS, native bestehende Update-/Rückfalltests, Formatierung/Fuzzing, Advisoryscan, bestehende Cross-Builds, Gate und Entwicklungspublisher. Der Publisher verteilt weiterhin nur Checker/Updater. Der neue Server wurde zusätzlich lokal für Windows amd64 und macOS arm64 crossgebaut; diese lokalen Builds sind keine fremden Laufzeitnachweise. Nach dem Commit meldet der native Server exakt `67fdc25496003d1460e9fa69a91ee887395cd0f5` und `modified=false`.
