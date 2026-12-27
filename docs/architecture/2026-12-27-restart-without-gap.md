# Neustart des Dienstes ohne Verbindungsfehler (#33, #54)

## Kontext und Status

- 27. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden; unabhängige Sicherheitsabnahme offen.
- Problem: Nach dem Einrichten eines Rechners startet der Server neu, um den [Plan zu übernehmen](2026-12-27-pool-plan-takeover.md). Die Unit wartete zehn Sekunden, und so lange waren beide Ports zu. Wer in dieser Zeit eine Seite öffnete oder das Rettungspaket lud, bekam einen Verbindungsfehler.
- Betroffen: REQ-UI-002, SEC-004, SEC-010; `internal/heldsocket`, `internal/server`, `cmd/urbackupos-server`, Server-Unit.

## Optionen und Entscheidung

| Option | Bewertung |
| --- | --- |
| Skript im Browser wartet und versucht es erneut | erreicht weder Downloads noch Agenten, braucht JavaScript auf jeder Seite |
| Socket-Unit von systemd | die Adresse steht in `server.json` und ändert sich mit DHCP; eine Unit müsste sie bei jedem Wechsel neu schreiben |
| **systemd hält die Sockets des Dienstes** | gewählt: gilt für Browser, Downloads und Agenten, keine zusätzlichen Rechte |

1. Der Server übergibt jeden selbst geöffneten Port gleich nach dem Öffnen an systemd (`FDSTORE=1`). Das wirkt auch nach einem Absturz.
2. Beim nächsten Start bekommt er ihn zurück. Bis dahin nimmt der Kernel Verbindungen an, und sie warten.
3. Passt die Adresse nicht mehr zur Konfiguration, schließt der Server den alten Socket, lässt ihn aus dem Speicher entfernen und öffnet einen neuen.
4. Beim geordneten Ende nimmt der Dienst zuerst 0,3 Sekunden lang nichts Neues mehr an und beantwortet, was schon da ist. Ohne das verwirft Go eine Anfrage, die auf einer eben angenommenen Verbindung kommt.
5. `urbackupos-agent install` versucht es bis zu 45 Sekunden weiter, wenn der Server gar nicht antwortet. Lehnt der Server ab, gibt es sofort auf.
6. Die Pause zwischen zwei Starts beträgt drei statt zehn Sekunden und hat keine Obergrenze an Versuchen, wie vorher.

Wird der Dienst gestoppt statt neu gestartet, gibt systemd die Sockets frei. Ohne systemd öffnet der Server seine Ports wie bisher.

## Sicherheitsbewertung

1. Schutzgüter: Erreichbarkeit der Konsole und der Agentenschnittstelle. Die Sockets tragen keine Daten und keine Schlüssel.
2. Vertrauensgrenzen: nur Dienst und systemd auf demselben Gerät. TLS, Anmeldung und mTLS beginnen erst im neuen Prozess und sind unverändert.
3. Angreifer/Fehler: `NotifyAccess=main` nimmt Meldungen nur vom Hauptprozess an, höchstens vier Sockets. Der Server übernimmt nur Sockets mit seiner eigenen Prozessnummer und genau der eingestellten Adresse. Wer während des Neustarts viele Verbindungen öffnet, füllt die Warteschlange des Kernels; das ging bisher ebenso.
4. Rechte und Secrets: keine neuen Rechte. Die Variablen von systemd werden sofort entfernt, die Sockets vererben sich nicht an restic oder die Launcher.
5. Datenerhalt und Wiederherstellung: nicht berührt. Ein Auftrag läuft während der Übernahme ohnehin nicht.
6. Verworfen: Wiederholung im Browser, weil sie eine Anfrage doppelt senden könnte.
7. Restrisiko: Eine Übertragung, die beim Beenden läuft, hat weiterhin fünf Sekunden und bricht dann ab. Kommt der Dienst nicht hoch, wartet der Browser bis zu seiner eigenen Zeitgrenze, statt sofort einen Fehler zu zeigen.

## Nachweis

- `internal/heldsocket`: Eine Verbindung, die ohne laufenden Prozess entsteht, beantwortet der nächste; Socket einer anderen Adresse wird geschlossen; ohne systemd unverändert.
- `internal/server`: Eine Anfrage auf einer schon angenommenen Verbindung wird während des Endes beantwortet.
- `cmd/urbackupos-agent`: Die Einrichtung wartet auf einen Server, der nicht antwortet, und verbraucht ihre Einladung dabei nur einmal.
- `cmd/urbackupos-server`: Die Unit enthält die nötigen Zeilen.
- qemu mit SELinux: ein neuer Verbindungsversuch alle 0,2 Sekunden, während die Appliance den Plan eines neuen Rechners übernimmt. Keiner schlug fehl, einer wartete 4,0 Sekunden. Rettungsbündel, Einrichtungsdatei und `urbackupos-agent install` liefen ohne Wartezeit von Hand durch. Keine neue SELinux-Ablehnung.
- Nachtrag 28. Dezember: Beim Weitergeben stellte `File().Fd()` den Socket auf blockierend. Das erste Beenden nach einem Start mit neuem Socket hing deshalb, bis systemd den Dienst abbrach. Jetzt geht der Deskriptor über `SyscallConn` weiter; `TestStopDoesNotWaitForAConnection` schlug vorher fehl.
