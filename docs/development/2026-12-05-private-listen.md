# Optionale private Listen-Adresse (Sicherheitsbewertung)

Status: Entwicklungs-/Testserver. Standard bleibt Loopback.

## Änderung
`allow_private_listen: true` in der Serverkonfiguration erlaubt zusätzlich genau eine
explizite private IP (RFC 1918 / ULA, `netip.Addr.IsPrivate`) als `listen`.
Nicht erlaubt bleiben: Wildcard (`0.0.0.0`, `::`), öffentliche Adressen, Link-Local,
Hostnamen.

## Unverändert
- Client-Zertifikat mit hinterlegtem Fingerabdruck ist Pflicht (RequireAndVerify), keine Anmeldung ohne.
- Serverzertifikat muss die Listen-IP abdecken, `BrowserOrigin` muss exakt `https://<listen>` sein.
- Host-Prüfung, CSRF, Rollenprüfung und CSP gelten wie bisher.

## Risiko
Der Dienst ist dann im LAN erreichbar und damit für jeden Rechner dort ein TLS-Ziel
(Portscan, Handshake-Last). Schutz: mTLS, Rate-/Zeitlimits des HTTP-Servers, Firewall
auf das benötigte Netz begrenzen (z. B. firewalld rich rule nur für das Admin-Subnetz).
Kein neuer Authentifizierungsweg.

## Rückbau
Schalter entfernen und `listen` auf `127.0.0.1:<port>` setzen.
