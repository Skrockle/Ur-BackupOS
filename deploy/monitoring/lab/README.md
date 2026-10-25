# Laborprofil: Node Exporter und Prometheus

Dieses Profil gilt ausschließlich für die bereitgestellte Rocky-Test-VM `ur-backupos-dev` (`192.168.1.173`) und den benannten Prometheus `192.168.2.121`. Die Produktionskonfiguration wird daraus nicht ungeprüft abgeleitet.

Eigene Dienste bleiben Go. Der unveränderte offizielle Node Exporter ist eine versioniert integrierte Fremdkomponente. Private Schlüssel gehören ausschließlich in geschützte lokale Bereitstellungsverzeichnisse und auf die dafür vorgesehenen Systeme, niemals in dieses Verzeichnis.

## Aufteilung

- `node-exporter.service`: unprivilegierter Hostdienst mit begrenzter Collectorauswahl und zwei gleichzeitigen Scrapes. Kein Vault-/Repositoryzugang, keine Capabilities.
- `node-exporter-web.yml`: mTLS mit separater Monitoring-CA. Fehlende Clientidentität wird abgelehnt.
- `prometheus-scrape.yml`: einzufügender Job und Regeldateireferenz. Bestehende Prometheus-Konfiguration einschließlich vorhandener Targets erhalten.
- `alerts.yml`: erste Hostalarme. Diese Datei bewertet noch keine nicht implementierten Backup-/Archiv-/Restoremetriken. Die konkrete VM-Adresse im Missing-Target-Alarm ist laborbezogen.
- `alerts.test.yml`: acht synthetische Regelfälle für Ausfall, fehlendes Target, Reserve, degradiertes RAID, gesunden Zustand, kurze Störung, fehlgeschlagene/fehlende Pflicht-Collector und fehlende Root-Dateisystemwerte.

Der Dienst verwendet bewusst kein `ProtectSystem=strict`, `ProtectHome` oder `PrivateTmp`, das die vom Collector beobachtete Mountsicht bzw. Read-only-Attribute verfälschen könnte. Schutz erfolgt durch dedizierten Benutzer, DAC-Rechte, Capabilityentzug, minimale Eingaben und geprüfte systemd-Einschränkungen. Dateisystemwerte und Read-only-Zustände sind gegen die tatsächlichen Hostmounts zu vergleichen; eine schöne Hardeningbewertung allein genügt nicht. Privilegierte SMART-/Plattenscans sind nicht enthalten.

## Geprüfter Laborstand

Node Exporter 1.12.1 aus offizieller, SHA-256-geprüfter Veröffentlichung; Podman 5.8.2 aus signierten Rocky-Paketen. Exporter auf der Test-VM aktiv, mTLS und Negativfälle lokal geprüft, Hostmountwerte abgeglichen. Das Regelpaket enthält nach der unabhängigen Prüfung sechs Regeln und acht synthetische Tests; der zugehörige Prüfstand steht im Bootstrap-Protokoll. Diese Aussagen ersetzen keinen echten externen Scrape, physischen RAID-Ausfalltest oder vollständigen Ressourcen-/Restoretest.

Für dieses festgelegte Laborprofil sind zwölf Collector Pflicht: cpu, diskstats, filesystem, loadavg, mdadm, meminfo, netclass, netdev, stat, time, uname und xfs. Erfolgreiches HTTP bei fehlenden oder fehlerhaften Pflichtwerten löst einen eigenen Alarm aus. Zusätzlich wird die erwartete Root-Dateisystemserie geprüft. Bonding und PSI melden auf dieser nicht gebondeten VM ohne verfügbare Pressurewerte keinen Erfolg und sind hier optional; daraus wird kein gesunder Bond-/PSI-Zustand abgeleitet. Sobald solche Funktionen verwendet werden, muss ihr qualifiziertes Profil sie verpflichtend überwachen. Fehlende bekannte RAID-Arrays benötigen die spätere konkrete Poolinventarprüfung; derzeit wurde kein Array angelegt.

Serverkey auf der VM erzeugen und nur eine öffentliche CSR an die getrennte CA geben; private Serverschlüssel nicht zwischen Rechnern kopieren. Installierte Schlüsseldatei nur root/Exportergruppe zugänglich halten. Das temporäre Installations-/Teststaging nach Prüfung entfernen. Rootadministration der VM erfolgte über die bestehende VNC-Konsole; der Labor-SSH-Benutzer hat kein passwortloses sudo und ist kein Produktagent.

## Prometheus-Integration

Das fertige lokale Integrationspaket enthält zusätzlich `monitoring-ca.crt`, `client.crt` und den privaten `client.key`. Im Prometheus-Prozess müssen diese unter `/etc/prometheus/urbackupos/` lesbar sein. Verzeichnis nur für Administrator/Prometheus zugänglich machen; Schlüssel 0600 für den tatsächlichen Prometheus-Benutzer. Bei Docker ist die Prozess-UID innerhalb des Containers zu berücksichtigen; dieses Verzeichnis read-only einbinden. Keine Weltleserechte als Rechteproblembehebung.

Den Job unter bestehendes `scrape_configs` und die Alarmdatei unter bestehendes `rule_files` übernehmen. Dateien und zusammengeführte Konfiguration mit `promtool check config`/`promtool check rules` der eingesetzten Version prüfen, dann über den bereits verwendeten Betriebsweg neu laden. Die Änderung am externen Prometheus führt der Nutzer durch; beauftragt ist zunächst nur das Integrationspaket. Keine automatische Testnachricht an reale Empfänger.

Netzfreigabe auf der VM ist ausschließlich für die benannte Scraperadresse vorgesehen. Geänderte Quelladresse durch NAT/VLAN muss vor Änderung geprüft werden. Ohne Clientzertifikat oder bei falschem Schlüssel darf keine Metrikausgabe erreichbar sein. Das Monitoringzertifikat erteilt keine Administrationsrechte. Zertifikate laufen ab; Rotation und Scrapezustand müssen überwacht werden.

Die aktuellen Laborzertifikate laufen am 23. Januar 2027 ab; vor diesem Datum manuell erneuern. Automatische Rotation gehört erst zur späteren Produktintegration. Das geschützte Paket enthält die genauen Gültigkeitsdaten und ein Manifest; CA- und Server-Privatschlüssel gehören nicht hinein.

## Noch fehlende Abnahmen

Echter Scrape vom Prometheus-Prozess, Alarmtests, Zertifikatsrotation, volle Ressourcenmessung, Verhalten bei Controllerausfall und später die realen Fachmetrikpfade bleiben eigene Nachweise. Eine lokale erfolgreiche mTLS-Abfrage ersetzt diese Abnahmen nicht. Die VM mit virtuellen Laufwerken beweist keinen physischen HDD-Durchsatz und kein echtes LACP-Verhalten.
