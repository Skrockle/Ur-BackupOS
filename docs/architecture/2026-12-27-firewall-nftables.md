# Firewall der Appliance auf nftables

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md). Ersetzt den [Firewall-Helfer für firewalld](2026-12-05-firewall-helper.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/firewallprov`, `cmd/urbackupos-firewall`, `internal/server`, `scripts/image`. Issues #33 und #54.
- Das Image enthält nftables und kein firewalld. Der bisherige Helfer konnte dort nichts bewirken.

## Optionen und Entscheidung

1. *firewalld ins Image aufnehmen:* zweiter Verwalter neben dem Regelwerk des Images. Verworfen.
2. *Beide Wege im Helfer pflegen:* doppelter Code für ein System, das nur zum Testen dient. Verworfen.
3. *Nur nftables (gewählt).*

Ablauf:

- Das Image sperrt alles Eingehende und springt für die Zugänge in die Kette `ubos_access` der Tabelle `ubos_filter`. Sie ist zunächst leer.
- `urbackupos-firewall restore` füllt sie beim Start vor dem Server aus `/srv/ubos/system/firewall.json`. Ohne Datei gilt die Grundregel: 9300 (Agenten) und 9301 (Weboberfläche) für alle Netze. Bei einer kaputten Datei gilt sie ebenfalls, und der Zustand heißt „Fehlgeschlagen“.
- Auf der Seite „Firewall“ gilt je Zugang „Alle Netze“ oder eine Liste von ein bis acht Netzen. Die Ports sind fest.
- `urbackupos-firewall handle` prüft die Anfrage erneut, lädt die Kette mit `nft -f -` in einem Schritt und speichert danach. Misslingt das Speichern, lädt er die alten Regeln.
- Es gibt keine Probe mit Bestätigung mehr. Server und Helfer verlangen, dass die Adresse des anfragenden Browsers in den neuen Netzen der Weboberfläche liegt. Wer speichert, bleibt also drin. Der Netzwerkhelfer behält seine Probe, weil sich dort die Erreichbarkeit nicht vorher prüfen lässt.
- Das Auditbuch enthält Anfrage und Ergebnis.

## Sicherheitsbewertung

1. **Schutzgüter:** Erreichbarkeit der Verwaltung und der Sicherungen, Abschottung aller anderen Dienste.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF und Administratorrecht; Server zu Root-Helfer über ein privates Verzeichnis mit einer kleinen Datei.
3. **Angreifer und Fehler:** Ein übernommener Server kann die beiden eigenen Ports weiter oder enger öffnen. Andere Ports, freie Regeln oder eine andere Kette erlaubt der Helfer nicht. Die Browseradresse nennt der Server; gegen einen übernommenen Server schützt diese Prüfung nicht, nur gegen Bedienfehler.
4. **Rechte und Secrets:** Der Helfer hat nur `CAP_NET_ADMIN` und `CAP_DAC_OVERRIDE`, kein IP-Netz und keinen Zugriff auf Datenpool, Serverzustand und Schlüssel. Es gibt keine Secrets.
5. **Datenerhalt:** Agenten in nicht erlaubten Netzen sichern nicht mehr. Die Seite sagt das vor dem Speichern.
6. **Wiederherstellung:** Die Einstellung überlebt Neustart und Slotwechsel. Fehlt der Dienstebereich, bleiben die Ports zu; der Server läuft dann ebenfalls nicht.
7. **Gegenmaßnahmen:** zweifache Prüfung, Laden als Ganzes, Mindestgröße der Netzmaske, Grundregel bei kaputter Datei.
8. **Restrisiken:** Ändert sich später das Netz des Administrators oder die Adresse der Appliance, kann er ausgesperrt sein. Dafür kommt die Grundregel ins Notfallmenü an der Konsole. Bestehende Verbindungen laufen nach einer Einschränkung weiter, bis sie enden.

## Testsystem mit firewalld

Ein Testsystem auf Rocky mit firewalld kann die Seite mit diesem Stand nicht mehr benutzen. Seine dauerhaften firewalld-Regeln bleiben, wie sie sind. `firewall_spool_dir` dort vor dem nächsten Aufspielen entfernen.

## Nachweis

- Tests: Regelwerk je Netz und Port, zu breite Netze, freie Texte, unbekannte Felder, Aussperren, fehlgeschlagenes Laden und Speichern, kaputte Datei, fremde Rolle.
- qemu mit dem Image aus diesem Stand, Bedienung nur über die Weboberfläche: Beim ersten Start sind beide Ports offen. Ein Netz ohne den eigenen Browser wird abgelehnt. Mit einem fremden Netz für Agenten ist 9300 zu und 9301 offen, auch nach einem harten Neustart. „Alle Netze“ öffnet 9300 wieder. Keine SELinux-Ablehnung, keine fehlgeschlagene Unit.
- Nicht geprüft: IPv6-Verbindungen und echte Hardware.
