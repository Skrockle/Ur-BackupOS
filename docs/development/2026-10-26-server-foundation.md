# Nativer Entwicklungsserver

`urbackupos-server` ist die erste ausführbare Servergrundlage. Er integriert die gemeinsame Buildidentität und den vorhandenen Metrikhandler. Er verwendet TLS 1.3 und verlangt Clientzertifikate einer expliziten CA sowie eine feste Liste erlaubter Zertifikatfingerprints. Zunächst ist ausschließlich ein expliziter Loopback-IP-Listener erlaubt; kein öffentlicher Dienst wird eingerichtet.

## Bauen und konfigurieren

Mit der Go-Version aus `.go-version`:

```sh
make server
.build/urbackupos-server --version
```

Die [Beispielkonfiguration](../../deploy/server/server.example.json) bewusst in ein eigenes privates Konfigurationsverzeichnis kopieren und anpassen. Verzeichnis 0700, JSON und privater Serverschlüssel 0600; Zertifikate und Schlüssel ausschließlich außerhalb des Repositorys halten. Absolute Pfade auf reguläre Dateien sind Pflicht. Beispielwerte sind absichtlich ungültig. Eine eigene Entwicklungs-CA, Serverzertifikat für die gewählte IP und zwei getrennte Clientzertifikate mit Client-Auth-Verwendungszweck bereitstellen. Fingerprint jeweils aus dem DER-Zertifikat bestimmen:

```sh
openssl x509 -in /absolute/private/status-client.crt -outform DER | openssl dgst -sha256
```

Nur die 64 kleinen Hexzeichen in `fingerprint_sha256` übernehmen. Keine Zertifikats-/TLS-Prüfungen deaktivieren. Die Rollen `status` und `metrics` gelten ausschließlich für die folgenden Leserechte; sie sind keine Administrator-/Operatorrollen. Maximale Liste: 32 Identitäten. Änderungen, Rotation oder Entzug erfolgen durch Konfigurationsänderung und Neustart; es gibt noch keinen PKI-Registrierungsdienst.

```sh
.build/urbackupos-server serve --config /absolute/private/server.json
```

## Endpunkte

| Pfad | Identität | Aussage |
| --- | --- | --- |
| `/healthz` | `status` | HTTP 200 und `alive=true`: Prozess antwortet. |
| `/readyz` | `status` | HTTP 503 und `backup_ready=false`: Backupausführung noch nicht implementiert. |
| `/api/v1/status` | `status` | HTTP 200: gemeinsame Buildidentität, `phase=development`, `backup_ready=false`. |
| `/metrics` | `metrics` | Bestehender Prometheusvertrag. Ohne echte Fachquelle bleibt `metrics_snapshot_valid=0`; Scrapes erzeugen keinen erfolgreichen Backupzustand. |

Nur GET ohne Queryparameter oder Body. Fremde Routen, Rollen und ungeprüfte Identitäten scheitern. Beispiel mit eigener Statusidentität:

```sh
curl --cacert /absolute/private/server-ca.crt \
  --cert /absolute/private/status-client.crt \
  --key /absolute/private/status-client.key \
  https://127.0.0.1:8443/api/v1/status
```

64 gleichzeitige Verbindungen und 8 aktive Handler sind die äußeren Grenzen; Metrikabfragen bleiben zusätzlich auf 2 begrenzt. Lese-/Schreib-/Idlefristen und Headergrenzen sind fest. SIGINT/SIGTERM startet einen auf 5 Sekunden begrenzten Shutdown. Standard-HTTP-Fehlerlogs werden derzeit verworfen, um Eingaben nicht ungeprüft auszugeben; sichere Auth-/Auditereignisse und Betriebsintegration folgen vor Produktfreigabe. Laufende Prozesse, TLS und Konfiguration brauchen für eine reale Installation weiterhin Managementnetz-/Firewall-/Ressourcenqualifikation.

Der signierte Entwicklungskanal enthält weiterhin nur Checker und Updater; Serverbuilds werden noch nicht automatisch ausgerollt. Die [AP01-Zustandsbasis](2026-10-26-sqlite-state.md) ergänzt optionale Metadatenpersistenz und native Onlinekopie. Jobausführung, Rollenverwaltung, Agentregistrierung, Backup/Restore, Zertifikatslebenszyklus und Oberfläche bleiben nächste Schritte. Serverlaufzeit, Metadatenpersistenz und Backupbereitschaft bleiben getrennte Aussagen.
