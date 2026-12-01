# AP05: Native Ausgaben vom Linux-Agentendienst trennen

## Kontext und Status

1. Dezember 2026, Hermes, vorlaeufig entschieden. Gitea #8, REQ-CLIENT-001/002, SEC-006/008/011/017/018. Der Agent vererbt derzeit seine Ausgabe-Deskriptoren an den gepinnten Launcher, der fuer FD1/2 geschriebene Pipes verlangt. Regulare Dateien oder systemd-Journalsockets am Agenten koennen damit auch einen gueltigen Backupauftrag vor dem Workerstart blockieren. Gleichzeitig soll ungepruefte Engineausgabe nicht im Dienstjournal landen.

## Optionen und Entscheidung

- Launcheranforderungen aufweichen: verworfen, verfremdet die qualifizierten Deskriptorgrenzen. Dienst zur Nutzung eines Shell-Wrappers verpflichten: verworfen, macht den normalen CLI-/Dienstpfad vom externen Ausgabetransport abhaengig.
- Gewaehlt: Der Agent startet den Launcher mit von os/exec verwalteten getrennten Ausgabepipes und leert sie ohne persistente oder sichtbare Roh-Ausgabe. Keine Ausgabe wird ausgewertet. Nur feste Agentendiagnosen sowie der bestehende Statuskanal bleiben sichtbar. Kein neuer Loggingdienst, keine ueberschriebenen Startbedingungen und keine eigene Prozessgruppe.

## Sicherheitsbewertung

1. Schutzgueter sind native Deskriptorrollen, Dateinamen, Diagnoseinhalte, Passwoerter und Zustandsbelege. Der Child erhaelt keine Schreibfaehigkeit auf das geerbte Agentenlog.
2. Launcher- und Engineausgabe sind untrusted und werden verworfen. Status und geschuetzte Belege werden weder geparst noch ersetzt. Keine neuen Geheimnisrollen oder Zielpfade.
3. Langsame, grosse oder fehlerhafte Ausgaben werden mit konstanter Speichernutzung geleert. Der bestehende WaitDelay und der Quell-Watchdog begrenzen die Prozessbeendigung wie zuvor. Kein Erfolg aus geschriebenen Bytes oder aus Ausgabeunterdrueckung.
4. Kein Konfigurations-, Rechte-, Repository-, Restore- oder Datenformatwechsel. Ein Rueckfall auf das alte Binary kann am Dienst-Ausgabesink wieder zum qualifizierten Startfehler fuehren, beruehrt bestehende Sicherungen aber nicht.
5. Fehlender unabhaengiger Quellen-/Prozess-/Commitbeleg fuer Agentenbackups bleibt offen. Keine Aktivierung von agent_completion.

## Nachweis und Freigabe

Denselben gepinnten Launcher im echten synthetischen Agentenlauf mit regulaerer, privater Agentenausgabedatei vor und nach der Korrektur testen. Erwartet: RED am bisherigen FD1-Gate, GREEN mit echtem mTLS-/Vault-/Backup-/Kontroll-Restorepfad und ohne native Rohzeilen im Agentenlog. SIGTERM/Wiederverbindung und die getrennte Watchdogprobe bleiben eigene Tests. Keine Produktfreigabe aus der Probe.
