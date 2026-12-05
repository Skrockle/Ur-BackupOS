# Systemleistung in der Konsole (lokaler node_exporter)

Stand: 5. Dezember 2026 · Bezug: #54 (Redesign), [Prometheus-Monitoring](../architecture/2026-10-25-prometheus-monitoring.md), REQ-MON, SEC-004/006/011.

## Entscheidung (Justus, 2026-12-05)

Die Seite `/admin/system` zeigt Host-Leistungswerte aus dem **lokalen `node_exporter`**. Der Verlauf der letzten 60 Minuten liegt nur im Arbeitsspeicher (120 Messpunkte, 30 s). Längere Verläufe, Alarme und Dashboards bleiben beim externen Prometheus/Grafana. Temperaturen und SMART sind **nicht verfügbar**, bis ein eigener begrenzter Adapter existiert; sie werden nie aus anderen Werten abgeleitet.

## Konfiguration (optional, standardmäßig aus)

Im privaten Serverconfig-JSON:

```json
"host_metrics": {
  "url": "https://127.0.0.1:9100/metrics",
  "ca_file": "/etc/urbackupos/monitoring/monitoring-ca.crt",
  "client_cert_file": "/etc/urbackupos/monitoring/console-client.crt",
  "client_key_file": "/etc/urbackupos/monitoring/console-client.key"
}
```

Das Clientzertifikat muss von der Monitoring-CA ausgestellt sein, die der `node_exporter` mit `RequireAndVerifyClientCert` prüft. Der Schlüssel muss privat sein (wie die anderen Serverschlüssel). Ohne den Block zeigt die Seite „Keine lokale Systemmessung konfiguriert“.

## Sicherheitsbewertung

- **Ziel und Identität:** nur `https`, IP-Literal mit Port, Pfad ausschließlich `/metrics`, keine Zugangsdaten/Query, keine Weiterleitungen, kein Proxy. Das Clientzertifikat wird deshalb nur an das konfigurierte Ziel gesendet. Kein HTTP-Ersatzpfad, auch nicht auf Loopback.
- **Eingabe:** Antwort höchstens 4 MiB, Textformat streng geparst, nur eine feste Metrik-Allowlist; unbekannte Metriken werden ignoriert, fehlende bleiben „unbekannt“ statt 0. Zählerrücksprünge ergeben keine Rate.
- **Rechte:** nur lesend, Seite nur für Administratoren (wie Energie), GET ohne Query. Kein Scrape startet Aufträge, Scans oder Schreibvorgänge; keine Datenbank, keine Dateien.
- **Last:** ein Abruf alle 30 s mit 5 s Timeout; Fehler markieren die Daten als veraltet, der letzte Stand bleibt sichtbar und ist als veraltet gekennzeichnet.
- **Offen:** Ausstellung und Rotation des Konsolen-Clientzertifikats durch den Installer; `node_exporter`-Dienst im Produkt (bisher nur Laborunit); Pressure-Collector ist dort aktiv, andere Werte (Temperatur) bewusst nicht. Keine Produktfreigabe daraus.
