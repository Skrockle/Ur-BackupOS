# AP05: Kontrollierter Stop und begrenzte Wiederverbindung des Linux-Agenten

24. November 2026, Gitea #8. Siehe [Lebenszyklusvertrag](../architecture/2026-11-24-agent-service-lifecycle.md). Der vorhandene Agent pollt mit mTLS 1.3; nach jedem vollständigen Pollzyklus wartet er mindestens die konfigurierte Pause. Die CLI berichtet eine vom eigenen Signalkontext angeforderte Beendigung nicht als Fehler. Rückkehr einzelner nativer Prozesse, Watchdog und gespeicherter Abschluss sind separate Grenzen.

## Ausgeführte Funktionsprobe

- Separater Linux-Prozess mit öffentlicher Test-CA, privater Clientidentität und echtem HTTPS-Empfänger. Die erste Verbindung wird nach 1,25 s gezielt nur im lokalen Fixture getrennt. Altes Verhalten: Retry nach etwa 2,7 ms statt nach der konfigurierten Sekunde. Neues Verhalten: authentifizierter Folgepoll nach mindestens einer vollständigen Sekunde, gültige leere Offerantwort.
- Der nächste Poll bleibt bis SIGTERM in Bearbeitung; der Empfänger beobachtet Context-Abbruch und der Prozess endet mit Exit 0 ohne Fehlerdiagnose. Vor dem Fix lief derselbe Pfad mit Exit 1 und `context canceled` aus. Im getrennten zweiten Prozess nach Neustart: leere Offerantwort und nochmals bestätigter Stop mitten im HTTP-Poll. Konfigurationsdatei mit Modus 0644 wird vor dem ersten Request verweigert.
- Drei Läufe auf `ur-backupos-dev` unter UID 1000 mit nativ gebautem `urbackupos-agent`; Test- und Produktbinary beim Transfer per SHA-256 abgeglichen. Jeder Lauf beobachtete genau fünf authentifizierte Polls; gemessene Wiederverbindungspause 1,0028–1,0033 s. Keine Offer-/Grant-/Launcher- oder Statusmutation: der Server liefert niemals eine ausführbare Arbeit. Kein systemd-Installations-, Produktionsjob-, Restore- oder Quieszenznachweis.

```bash
go test ./cmd/urbackupos-agent -run '^TestAgentLifecycleReconnectsAndStopsCleanly$' -v -count=3 -timeout=45s
```

Für die gleiche Probe mit dem separat gebauten nativen Programm kann der Test zusätzlich `URBACKUPOS_AGENT_LIFECYCLE_BIN` auf den eigenen geprüften Build setzen; standardmäßig startet er einen eigenen Testprozess mit demselben `main`. Nur in isolierter Umgebung und ohne bestehende Agentlaufzeit ausführen.
