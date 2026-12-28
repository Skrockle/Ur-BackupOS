# Agentenzertifikate automatisch erneuern (#105, Stufe 4)

## Kontext und Status

- 7. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Unabhängige Sicherheitsabnahme bleibt Folgegate.
- Status: vorläufig entschieden. Stufe 4 des [Zertifikats- und Anmeldeplans](2026-12-06-certificates-and-login.md), baut auf der [Zwischen-CA](2026-12-06-intermediate-ca.md) auf. Betroffen: `internal/server`, `internal/agentclient`, `internal/state`, `urbackupos-agent`.
- Nachtrag 27. Dezember 2026: Die Laufzeit für Rechner beträgt jetzt 30 Tage, siehe [Entscheidung](2026-12-27-agent-certificate-lifetime.md). Laufzeiten, Erneuerungszeitpunkt und die Punkte 6 bis 8 unten gelten nur noch für ältere Agenten.
- Problem: Agentenzertifikate gelten höchstens 24 Stunden (Laborlauf: 12 Stunden) und mussten von Hand neu ausgestellt werden; der Agent fiel danach aus.
- Bisher: zweistufige Rotation über `/api/v1/identities/rotate` (mit einem schon vorhandenen Zertifikat) und `/api/v1/identities/enroll`. Sie bleibt der einzige Weg, einen Fingerabdruck im Zustand zu wechseln.

## Optionen und Entscheidung

1. Längere Laufzeiten (Wochen/Monate): verworfen, der 24-Stunden-Identitätsvertrag begrenzt den Schaden eines gestohlenen Zertifikats.
2. ACME/EST/SCEP für Clients: zu groß, eigener Protokollumfang ohne Mehrwert gegenüber dem vorhandenen Rotationsowner.
3. **Gewählt:** `POST /api/v1/agent/renew` am mTLS-Listener, aktiv nur mit `client_issuer`.

- Eingabe nur `csr_pem`. Nur Rolle Agent; statische Bootstrap-Bindungen sind ausgeschlossen. Frühestens nach einem Drittel der Laufzeit (sonst 425).
- Der Server prüft die CSR-Signatur und den Schlüsseltyp, signiert mit der Zwischen-CA ein 24-Stunden-Blatt (keine Namen oder Erweiterungen aus der CSR), prüft es gegen die Wurzeln und ruft `BeginRotation` auf. Antwort: Kette, einmaliges Token (5 Minuten), Ablauf.
- Der Agent schreibt die Kette exklusiv nach `<certificate_file>.next`, meldet sich mit dem neuen Zertifikat bei `/api/v1/identities/enroll` an (das widerruft das alte atomar) und ersetzt danach die Zertifikatsdatei per `rename` und die laufende TLS-Identität. Geht die Antwort verloren, findet der nächste Lauf die `.next`-Datei, prüft sie mit einer harmlosen Abfrage und übernimmt sie. Gelöscht wird sie nur, wenn der Server sie eindeutig ablehnt (401/403) oder sie unbrauchbar ist; bei Netz-, Zeit- oder Serverfehlern bleibt sie für den nächsten Versuch (Befund aus dem Review auf der .68).
- Pro Identität ist höchstens eine Rotation offen; eine zweite wird bis zum Ablauf des Tokens abgelehnt.
- Der Schlüssel bleibt derselbe (CSR aus dem vorhandenen Anforderungsbündel). Schlüsselwechsel oder ein kompromittierter Schlüssel laufen über eine neue Einladung.
- Agent: `certificate_renewal: true` startet eine Prüfung alle 10 Minuten; Erneuerung ab zwei Dritteln der Laufzeit; Warnung im Log, solange weniger als zwei Stunden bleiben. Server: Hinweis auf der Übersicht, wenn ein aktiver Agent in weniger als zwei Stunden abläuft oder schon abgelaufen ist.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Agentenidentitäten und damit Grants, Offers und Statusmeldungen.
2. Vertrauensgrenzen: Agent zu Server über mTLS; Zwischen-CA-Schlüssel nur im Serverprozess.
3. Angreifer/Fehler: Ein gestohlenes, noch gültiges Agentenzertifikat mit Schlüssel kann erneuert werden. Dann verliert der echte Agent seine Identität (seine eigene Erneuerung scheitert, Warnung auf der Übersicht), statt still parallel zu laufen. Widerruf der Identität beendet beides sofort. Ein Angreifer ohne Schlüssel kann nichts erneuern (mTLS). Ein verlorenes Netzwerkpaket sperrt den Agenten nicht aus.
4. Rechte und Secrets: Kein privater Schlüssel im Netz oder in Ausgaben (getestet). `.next` ist 0600 und wird synchronisiert geschrieben.
5. Datenerhalt: keine Auswirkung auf Backups.
6. Wiederherstellung: Ein Agent, der länger als 24 Stunden offline war, braucht eine neue Einladung über die Agentenseite.
7. Gegenmaßnahmen und Alternativen: siehe oben; die Drittelsperre verhindert eine Kette frisch erneuerter Zertifikate unmittelbar nach Ausstellung.
8. Restrisiken: Ein Angreifer mit Zertifikat und Schlüssel eines Agenten kann ab einem Drittel der Laufzeit mit eigener CSR erneuern und so den Zugang bis zum Widerruf der Identität verlängern; Gegenmaßnahme ist der Widerruf. Ein Agent oder Server, der im Fenster zwischen 16 und 24 Stunden nicht erreichbar ist, verliert das Zertifikat und braucht eine neue Einladung (Laptops, Nachtruhe). Signierte, aber nie gebundene Blätter (abgelehnte zweite Rotation) sind wirkungslos, weil Rechte nur aus dem Zustand kommen.

## Nachweis und Freigabe

- `internal/server`: `TestAgentRenewalRotatesThroughIntermediate` (Rolle, ungültige CSR, Kette, keine Schlüssel in der Antwort, eine offene Rotation, Widerruf des alten Zertifikats nach Enroll, Drittelsperre), `TestOverviewWarnsAboutExpiringAgentCertificates`.
- `internal/agentclient`: `TestRenewRotatesCertificateAndRecoversLostEnrollment` (nicht fällig, verlorene Enroll-Antwort, Wiederaufnahme, zweite Erneuerung, veraltete `.next`).
- Offen: Lauf auf der .68, Laborlauf auf der .173 mit echtem Agentendienst über mehr als 24 Stunden.
