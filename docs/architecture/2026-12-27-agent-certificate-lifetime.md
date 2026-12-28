# Rechner dürfen 30 Tage aus sein (#33, #105)

## Kontext und Status

- 27. Dezember 2026. Entschieden von Justus: „30 Tage“ auf die Frage, wie lange ein Rechner ausgeschaltet sein darf, bevor er neu eingeladen werden muss. Umsetzung durch Claude. Status: umgesetzt.
- Betrifft SEC-009, SEC-011, REQ-OPS-003, `internal/access`, `internal/pki`, `internal/state`, `internal/server`, `internal/agentclient`, `internal/restgateway`.
- Ersetzt die Laufzeiten aus der [Agentenerneuerung](2026-12-07-agent-certificate-renewal.md).

**Problem:** Der Ausweis eines Rechners galt höchstens 24 Stunden. Nach einem Wochenende sicherte er nicht mehr, bis er neu eingeladen wurde.

## Entscheidung

1. **30 Tage nur für Rechner.** Verwaltung, API, Zeuge und Status behalten höchstens 24 Stunden. Ob eine Identität ein Rechner ist, steht im Zustand. Beim Einladen, beim Erneuern und bei jedem Start vergleicht der Zustand die Laufzeit mit dieser Rolle.
2. **Erneuerung jeden Tag.** Ein Rechner schaltet also mit mindestens 29 Tagen Restlaufzeit ab. Der Server erlaubt eine Erneuerung frühestens nach zwölf Stunden, bei kurzen Ausweisen nach einem Drittel.
3. **Eine Sperre wirkt sofort.** Jede Anfrage wird wie bisher gegen den Zustand geprüft. Neu: Auch eine gerade laufende Übertragung bricht ab. Bisher durfte ein begonnenes Objekt (höchstens 64 MiB, fünf Minuten) noch fertig werden. Eine offene Erneuerung lässt sich nach der Sperre nicht abschließen.
4. **Nie länger als die Zwischen-CA.** Ihr Ablauf wird 60 statt 30 Tage vorher gemeldet, damit auch ausgeschaltete Rechner ihre 30 Tage behalten.
5. **Wechsel der Zwischen-CA:** Der Ausweis bringt seine alte Zwischen-CA mit und wird gegen die Wurzel geprüft. Er bleibt bis zu seinem eigenen Ende gültig; die nächste Erneuerung nutzt die neue.
6. **Übergang:** Der Agent sagt beim Erneuern, dass er lange Ausweise annimmt. Bestehende Rechner wechseln bei der nächsten Erneuerung, sobald ihr Programm aktualisiert ist. Ältere Agenten bekommen weiter 24 Stunden. Ein neuer Agent an einem alten Server fragt ohne die Angabe noch einmal.
7. **Hinweis in der Oberfläche,** wenn weniger als ein Zwölftel der Laufzeit bleibt: zweieinhalb Tage bei 30 Tagen, zwei Stunden bei 24.

Verworfen: 24 Stunden behalten und abgelaufene Ausweise zum Erneuern annehmen (ein abgelaufener Ausweis hätte damit doch eine Wirkung); 31 Tage Laufzeit für volle 30 Tage Abwesenheit (die Karte nennt 30 Tage als Grenze für einen gestohlenen Ausweis).

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Identität der Rechner, Zugang zum eigenen Repository, Schlüssel eines laufenden Auftrags.
2. Vertrauensgrenzen: unverändert. Rechner zu Server über mTLS, Rechte nur aus dem Zustand.
3. Angreifer/Fehler: Ein gestohlener Rechner behält seinen Zugang bis zu 30 Tage, wenn ihn niemand sperrt, und kann ihn wie bisher durch Erneuern verlängern. Er kann in sein eigenes Repository schreiben, aber dort nichts löschen und keine anderen Rechner sehen. Die Angabe über lange Ausweise kommt vom Rechner, ändert aber keine Rolle.
4. Rechte und Secrets: keine neuen Rechte, keine privaten Schlüssel im Netz.
5. Datenerhalt: Eine abgebrochene Übertragung hinterlässt kein gültiges Objekt. Vorhandene Sicherungen bleiben.
6. Wiederherstellung: Ein Rechner, der länger aus war, braucht eine neue Einladung. Seine Sicherungen sind davon nicht betroffen.
7. Alternativen: siehe oben.
8. Restrisiken:
   - Die Sperre muss ein Mensch auslösen.
   - Die Zwischen-CA gilt ein Jahr und braucht zum Erneuern den Schlüssel vom Papier. Läuft sie ab, enden alle Ausweise, und jeder Rechner braucht eine neue Einladung. Ganz ohne Eingriff laufen Rechner deshalb höchstens ein Jahr.
   - Die Wurzel gilt zehn Jahre und lässt sich nicht erneuern.
   - Ein älterer Server lehnt den Zustand mit langen Ausweisen ab. Zurück geht es nur mit der Kopie von vor dem Update.

## Nachweis und Freigabe

- Rolle und Laufzeit: `TestOnlyComputersHoldLongCertificates`, `TestAgentCertificateLifetime` (auch Ende und Wechsel der Zwischen-CA).
- Sperre: `TestRevocationStopsTheRunningUpload` (HTTP/1.1 und HTTP/2, bestehende Verbindung, laufende Übertragung, wenige Millisekunden), `TestRevocationEndsRunningWorkAndRenewal`.
- Dauer: `TestDailyRenewalAfterTenYears` erneuert mit simulierter Zeit ein weiteres Jahr täglich, nachdem zehn Jahre von acht Rechnern im Protokoll stehen ([Grenzen](2026-12-27-ledger-limits.md)).
- Anbinden und Neustart mit einem 30-Tage-Ausweis: `TestInstallConnectsAndMayBeRepeated`, `TestRenewRotatesCertificateAndRecoversLostEnrollment`. Bis zum 28. Dezember 2026 lehnte der Agent solche Ausweise beim Laden ab, neue Rechner ließen sich nicht anbinden. Aufgefallen ist das erst im Durchlauf mit dem Image, weil die Tests 24-Stunden-Ausweise benutzten.
- Übergang: `TestRenewRotatesCertificateAndRecoversLostEnrollment`, `TestAgentRenewalRotatesThroughIntermediate`, `TestOverviewWarnsAboutExpiringAgentCertificates`.
- Offen: ein echter Rechner, der wirklich Wochen aus war. Keine Betriebsfreigabe.
