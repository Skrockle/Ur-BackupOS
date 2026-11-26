# AP05: Agenten-Lebenszyklus ohne Abschlussautorität

24. November 2026, Hermes; vorläufig entschieden. Gitea #8, REQ-CLIENT-001/002, SEC-008/011/017/018. Ergänzt den [Agentenlaufvertrag](2026-11-03-agent-run.md).

Der eigenständige Linux-Agent kann in einem Dienst überwacht werden, läuft aber noch außerhalb des signierten Release- und Installationsvertrags. Eine angeforderte Beendigung gilt auf Prozessebene nur dann als regulär, wenn die vorhandene Run-Schleife vom eigenen abgebrochenen Kontext zurückkehrt. Fehler vor oder aus dem Lauf bleiben sichtbar; besonders Konfigurations-/Identitätsfehler dürfen nicht als Stopserfolg gelten. Alternative wäre unverändertes Exit 1 bei jedem `SIGTERM`: das signalisiert einem Supervisor einen falschen Dienstfehler. Die Behandlung bleibt daher am Prozessrand, nicht in der Backup-, Watchdog- oder Claimlogik. Die Pollpause wird nach dem bearbeiteten Zyklus abgewartet, damit ein langsamer/abgebrochener Request keine unmittelbar folgende Wiederverbindung aus einem aufgelaufenen Ticker auslöst.

1. Schutzgüter sind Agentenidentität, private Laufzeit, Quelldaten und getrennte Abschluss-/Wiederanlaufautorität. Die Änderung erzeugt keine Daten, Anmeldedaten, Hostrechte oder Hostdienste.
2. mTLS, Offer-/Grant-/Startbindungen und Clienttimeouts bleiben unverändert; der echte Controller ist alleiniger State-/Erfolgsowner.
3. Fehler und Unterbrechungen: langsamer/abgerissener Controller bleibt transient, Pollfrequenz weiterhin explizit beschränkt; keine automatische Wiederholung einer nativen Ausführung aus dem neuen Pausenverhalten. Der Stop unterbricht die Pause.
4. Keine neuen Secretpfade, Schlüsselausgaben, Betriebssystem-Privileges oder Netzwerkendpunkte; ungültige lokale Identität bleibt Startfehler.
5. Exit 0 bedeutet nur lokal regulär beendeter Agent, nicht native Quieszenz, abgeschlossener Job, Repositoryzustand, Grant-Rückgabe oder Unlock. Native Waits und ihre bisherigen Diagnosegrenzen werden nicht geändert.
6. Agenten-Neustart im Leerlauf gewinnt keine zusätzliche Authority. Aktive Ausführungen, Verlust der Claimbindung und Restore bleiben außerhalb des Nachweises.
7. Kein Dienstinstaller und keine Beschleunigung durch wiederholtes Polling; vorhandenen Kontext bis zum HTTP-Request wiederverwenden und Fehler nicht pauschal verschlucken.
8. Restrisiken: keine Aussage über Watchdog/Prozessgruppen bei aktiven Backups, Neustart nach ungewissem Backendabschluss, Grant-Provenienz oder Produktfreigabe; hierfür gelten die offenen abgesicherten AP05-Abschnitte.

Positiv-/Negativnachweis: echter Linux-Prozess mit privater synthetischer PKI, authentifizierter Loopback-Controller, leere Offerlisten; temporärer Transportabbruch, erfolgreiche erneute Verbindung, SIGTERM während HTTP-Anfrage, anschließender separater Start und Ablehnung unzulässiger Konfigurationsrechte. Eine langsame, abgerissene Pollprobe verlangt mindestens eine vollständige konfigurierte Pause vor dem nächsten Request. Keine Migration; unveränderter Service-/API-Vertrag außerhalb der lokalen Diagnose.
