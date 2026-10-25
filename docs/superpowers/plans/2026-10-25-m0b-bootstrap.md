# M0b: Test-VM Bootstrap Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Die ausdrücklich bereitgestellte Rocky-Test-VM sicher per SSH verwaltbar machen, Podman bereitstellen und einen geschützten Node Exporter samt Prometheus-Anbindung vorbereiten.

**Architecture:** Dedizierter unprivilegierter schlüsselbasierter Laborzugang, unveränderte offizielle Pakete/Binaries, unprivilegierter Node-Exporter-Dienst und separate mTLS-Monitoringidentität. Die bestehende vom Nutzer geöffnete VNC-Rootkonsole dient für die begrenzte Installation; es wird kein dauerhaftes passwortloses sudo eingerichtet. Systemplatte, SELinux und Firewall bleiben erhalten.

**Tech Stack:** Rocky 10.2 x86_64, OpenSSH, systemd/firewalld/SELinux, Podman, offizieller Node Exporter/Exporter Toolkit. Eigene Produktlogik bleibt Go; die Bootstrapbefehle sind Entwicklungs-/Plattformintegration.

## Umfang, Autorisierung und Sicherheitsentscheidung

Der Nutzer hat die VM `ur-backupos-dev` (`192.168.1.173`) ausschließlich für diese Entwicklung bereitgestellt und Einrichtung einschließlich SSH ausdrücklich autorisiert. Der bestehende Admin hat über VNC einmalig `sudo -i` geöffnet; das Passwort bleibt beim Nutzer. Prometheus `192.168.2.121:9090` ist bereit und hat noch kein VM-Target. Auf dem Prometheus-Host sind dadurch keine Betriebssystemzugänge bekannt.

Laborzugang ist keine Produktoberfläche: Das eigene Konto `backupdev` bleibt unprivilegiert. Die zunächst vorgesehene breite Sudo-Regel wurde durch die automatische Freigabeprüfung abgelehnt und nicht installiert; privilegierte Installation erfolgt ausschließlich über die bestehende Rootkonsole, ohne neuen dauerhaften Rootzugang. Eigener Ed25519-Schlüssel nur für diese VM, private Datei außerhalb des Repositorys mit 0600, separate bekannte Hostidentität, kein geteilter Produktionsschlüssel. Der Schlüssel ist auf `192.168.1.129` begrenzt und erlaubt keine Weiterleitungen. Vorhandene Nutzerzugänge werden erhalten. Hostschlüssel über VNC gegen SSH prüfen, nicht ungeprüft akzeptieren. Die VM-Autorisierung rechtfertigt keine Rechteänderung auf anderen Hosts.

Relevante Regeln: REQ-ARCH-001, REQ-MON-001/002/005 und SEC-004/006/008/018/021/022. Risiken: Schlüsselkompromittierung erlaubt den begrenzten Laborbenutzerzugang; unabhängige Hostprüfung und Quell-/Zielbindung begrenzen Verwechslung. Root-Shell am Ende schließen; Schlüssel/Widerrufspfad dokumentieren. Externe Exporterfreigabe nur für den angegebenen Scraper und nach mTLS-Prüfung. Keine TLS-/Signaturprüfung ausschalten. TLS-Server-/Testschlüssel auf der VM erzeugen; ausschließlich öffentliche CSR zum Signieren übertragen. Der CA-Schlüssel bleibt auf dem Entwicklungsrechner, der Scraperkey im lokalen Integrationspaket für den benannten Prometheus.

Keine Datenträgerformatierung und kein Speicherpool in diesem Bootstrap; die acht Zusatzplatten bleiben für einen gesonderten konkreten Speicher-/Ausfalltest. Kein PBS-Container ohne eigenen getesteten Mount-/UID-/Dienstplan. Keine Änderung am externen Prometheus-Host ohne passenden Zugriff; gegebenenfalls ein vollständiges geprüftes Integrationspaket liefern.

## Task 1: SSH-Bootstrap

- [x] Bereits vorhandenen Zugang streng prüfen; fehlende Hostidentität als gesperrt behandeln.
- [x] Public Hostkey/-fingerprint über die bereitgestellte VNC-Rootkonsole lesen und mit Netzbeobachtung vergleichen.
- [x] Eigenes Schlüsselpaar außerhalb des Repositorys erzeugen; nur Publickey in die VM übertragen.
- [x] Dedizierten unprivilegierten Laborbenutzer mit passwortgesperrtem Konto, passendem Home/SELinux-Kontext und quellenbegrenztem Publickey anlegen. Die abgelehnte Sudo-Regel wird nicht installiert; Stagingdatei entfernen. Normale Admin-/Produktrechte nicht umstellen.
- [x] SSH mit eigenem Schlüssel, separater Known-Hosts-Datei und `StrictHostKeyChecking=yes` testen; Identität/Hostname/Release und verweigertes `sudo -n` bestätigen. Keine Secretinhalte protokollieren.

## Task 2: Reproduzierbare Basis

- [x] Über SSH Release, Paketquellen, Dateisystemreserven, SELinux, Firewall, vorhandene Dienste und Geräte lesend erfassen. Bestehende System-/Zusatzplatten unverändert lassen; stabile Geräteidentitäten bleiben vor späteren Speichertests separat zu qualifizieren.
- [x] Offizielle Rocky-Paketquellen und Signaturprüfung bestätigen; Podman und benötigte Bootstrapwerkzeuge daraus installieren. Versions-/Paketnachweis und vorhandene Konfiguration festhalten.
- [x] Podman lokal ohne pauschalen privilegierten Container testen. Kein Docker-/Podman-API-Port, kein ausgeschaltetes SELinux. Bestehende VM-Dienste erhalten. Rootless-Smoketest mit vor Ausführung festgelegtem Digest erfolgreich; vollständige Isolations-/Cgroupqualifikation bleibt offen.
- [x] Verifizierte offizielle Node-Exporter-Version festlegen; Archiv/Digest prüfen, Benutzer und systemd-Dienst mit festem Collectorprofil ohne Vault-/Repositoryzugriff vorbereiten.

## Task 3: Geschütztes Monitoring

- [x] Separate Labor-Monitoring-CA, VM-lokal erzeugten Serverkey mit öffentlich signierter CSR sowie Scraperzertifikat mit restriktiven Dateirechten außerhalb des Repositorys erzeugen. CA-Schlüssel bleibt außerhalb der VM; Scraperkey gehört nur zum Integrationspaket für den autorisierten Monitoringhost. Die abgelehnte Serverschlüsselübertragung entfällt vollständig.
- [x] Native Node-Exporter-Webkonfiguration für mTLS, expliziten Bind und Collector-Allowlist aus der Monitoringentscheidung erstellen; von der VM aus testen. Unberechtigte/falsche Identität muss scheitern.
- [x] Dienst-/SELinux-/erste RSS-Prüfung durchführen. Nur die konkrete Managementadresse und Prometheus-Quelladresse freigeben; keine allgemeine Portfreigabe. Volle Leerlaufmessung bleibt eine eigene M0b-Abnahme.
- [x] Prometheus-Scrape-/Regelkonfiguration samt Zertifikatsdateien als separates geschütztes Integrationspaket vorbereiten; öffentliche Konfigurationen im Repository, private Schlüssel ausschließlich außerhalb. Sechs Regeln und acht synthetische Fälle mit promtool 3.15.0 geprüft.
- [x] Nutzerentscheidung: ausschließlich das fertige Integrationspaket vorbereiten, externen Prometheus nicht verändern. Echten Scrape und Benachrichtigungen erst nach dessen gesonderter Integration nachweisen.

## Task 4: Abschluss und Grenzen

- [x] SSH-/Sudo-/Podman-/Exporter-/mTLS-Negativtests und noch offene Integrations-/Lastmessungen mit Versionen festhalten. Paket-/Dienstkonfiguration unabhängig prüfen lassen; Collector-/Statusbefunde mit RED→GREEN beheben.
- [x] Bestehende VM-Konsole sauber verlassen, Sudo-Sitzung invalidieren und ursprüngliche Konsolentastatur wiederherstellen. Temporäre Schlüsselkopien entfernen. Zugangsanleitung/Widerruf und tatsächlichen Zustand dokumentieren; Roadmap aktualisieren.
- [x] PBS-Laufzeit, vollständige Leerlaufmessung, Speicherfehlertoleranz, produktive Backup-/Restorepfade und M0mon-a-Fachmetriken ausdrücklich als separate noch offene Arbeit behandeln.

Fortschritt wird in `2026-10-25-m0b-bootstrap-progress.md` neben diesem Plan geführt. Kein Git-Repository vorhanden: keine Commits/Branches vortäuschen. Eigene Sicherheitskonfiguration anhand fehlgeschlagener Vorbedingungen und konkreter Positiv-/Negativtests verifizieren; keine künstlichen Unit-Tests für reine Paketinstallationsbefehle schreiben.
