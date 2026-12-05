# Test-Passwortanmeldung für Laborinstanzen (Sicherheitsbewertung)

Status: nur Test. Standard aus. Nie auf einer echten Appliance aktivieren.

## Änderung
`test_password_login {username, password, client_fingerprint_sha256}` in der Serverkonfiguration:
- TLS akzeptiert dann auch Verbindungen ohne Clientzertifikat (`VerifyClientCertIfGiven`).
- Solche Verbindungen erreichen nur `/` und `/admin/*`; alle API-Routen liefern 401 und brauchen weiter ein verifiziertes Zertifikat.
- Anmeldung per Formular (Benutzername/Passwort, Vergleich in konstanter Zeit, nach 5 Fehlversuchen eine Minute Sperre für alle Versuche). Danach dieselbe begrenzte Sitzung (30 min, 5 min Leerlauf) mit CSRF-Schutz und Origin-Prüfung wie bei der Zertifikatsanmeldung, gebunden an die konfigurierte Administrator-Identität.
- Der Schalter verlangt: Browseroberfläche aktiv, Fingerabdruck gehört zu einem konfigurierten Administrator-Client, Passwort 4–128 Zeichen.

## Risiko
Passwort statt Zertifikat: Wer das Passwort kennt, ist Administrator der Testinstanz. Ein schwaches Passwort (z. B. `admin`) ist nur vertretbar, wenn die Instanz nur erfundene Testdaten hält und nur im Labornetz steht. Die Sperre bremst Raten, schützt aber nicht gegen gezielte Dauerangriffe (globale Sperre ist zugleich ein Denial-of-Service-Hebel auf die Anmeldung).

## Rückbau
`test_password_login` aus der Konfiguration entfernen und den Dienst neu starten; ab dann gilt wieder Zertifikatspflicht.
