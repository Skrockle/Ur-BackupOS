# Zertifikate und Anmeldung: Zielbild und Stufenplan

## Kontext und Status

- 6. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorgeschlagen, von Justus als Richtung beauftragt („bau das bitte alles … gerne acme“). Jede Stufe bekommt vor der Umsetzung ihre eigene Sicherheitsbewertung nach der [Vorlage](decision-template.md).
- Auslöser: Gitea #105 (Agentenzertifikat gilt 12 h, Erneuerung von Hand) und der Browserfehler `ERR_BAD_SSL_CLIENT_AUTH_CERT`: Die Weboberfläche verlangt heute ein Client-Zertifikat im Browser.
- Bisher: [Offline-PKI](2026-10-27-offline-pki.md) mit einer CA, Zertifikate 12 h, Ausstellung nur per `pki-issue`. Browser und API teilen einen Listener mit Pflicht-mTLS; Identitäten hängen am Zertifikatsfingerabdruck ([verwaltete Identitäten](2026-10-27-persistent-identities.md)), Wechsel über `BeginRotation`/`EnrollIdentity`. Für das Labor gibt es nur die Test-Passwortanmeldung.

## Zielbild

Menschen und Maschinen werden getrennt.

1. **Weboberfläche:** eigener Listener, nur Server-TLS, kein Client-Zertifikat. Serverzertifikat per ACME (Let's Encrypt, DNS-01 für einen internen Namen), ersatzweise aus der eigenen Zwischen-CA. Automatische Erneuerung im Server.
2. **Anmeldung von Menschen:** Benutzerkonten im Zustand, Passwort (argon2id) plus zweiter Faktor (Passkey/WebAuthn, ersatzweise TOTP; seit dem 28. Dezember [freiwillig](2026-12-06-console-accounts.md)). Sitzung per Cookie über den vorhandenen Sitzungs-/CSRF-Owner. Rollen wie heute aus dem Zustand.
3. **Maschinen (Agenten, API, Zeuge):** eigener Listener mit Pflicht-mTLS wie heute.
4. **Zweistufige PKI:** Wurzel-CA bleibt offline (Rettungsbündel). Eine eng begrenzte Zwischen-CA auf der Appliance (nur ClientAuth-Blätter, pathlen 0, Laufzeit z. B. ein Jahr, Schlüssel verschlüsselt) stellt Agentenzertifikate aus.
5. **Agentenerneuerung:** Täglich holt der Agent über mTLS mit dem noch gültigen Zertifikat ein neues (`POST /api/v1/agent/renew`, nur CSR als Eingabe). Der Server prüft die Identität frisch im Zustand, stellt aus und rotiert den Fingerabdruck atomar über denselben Identitätsowner, mit Audit. Laufzeit 30 Tage, nur für Rechner; alle anderen Clientzertifikate höchstens 24 Stunden ([Entscheidung vom 27. Dezember](2026-12-27-agent-certificate-lifetime.md)). Widerruf wirkt sofort, weil jede Anfrage gegen den Zustand geprüft wird.
6. **Überwachung:** Ablaufwarnungen in Oberfläche und Metriken (#20). Ein Agent, der länger als die Laufzeit offline war, braucht eine neue Einladung.

## Stufen

1. Listener trennen (Web ohne Client-Zertifikat, API mit mTLS), Web zunächst mit vorhandenem Serverzertifikat. Browser bleibt ohne Konto gesperrt, bis Stufe 2 da ist (Testanmeldung nur im Labor).
2. Benutzerkonten mit Passwort und zweitem Faktor, Ersteinrichtung des ersten Admins per CLI, Audit. Ersetzt die Test-Passwortanmeldung.
3. Zwischen-CA: `pki-intermediate-init` (offline signiert von der Wurzel), Laden im Server, Laufzeit und Begrenzung geprüft.
4. Agentenerneuerung: Endpunkt, Agent-Erneuerer, Rotation im Zustand, Ablaufwarnung.
5. ACME für das Webzertifikat: DNS-01, Zugangsdaten des DNS-Anbieters im Vault, Erneuerung, Rückfall auf die Zwischen-CA.

## Offene Punkte vor Stufe 5

- DNS-Anbieter und Hostname für DNS-01 (z. B. `backup.<domain>`), Zugangsdaten mit minimalen Rechten nur für diese Zone.
