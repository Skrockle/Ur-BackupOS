# Rechner in der Konsole einrichten

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden; unabhängige Sicherheitsabnahme bleibt Folgegate. Paket D der Pool-Einrichtung (#33, #17, #54), baut auf [Root-Helfer](2026-12-27-pool-source-helper.md), Planübernahme (PR #129) und [Server-CA](2026-12-27-server-ca.md) auf. REQ-NET-001, SEC-005, SEC-006.
- Problem: Einen Rechner anzubinden hieß Quelle, Ziel, Plan, Bucket, Schlüssel, Repository, Zertifikat und Agentenkonfiguration einzeln von Hand anzulegen.

- Der Normalfall ist seit dem 31. Dezember 2026 [ein Befehl auf dem Rechner](2026-12-31-pair-computer.md). Der Weg mit Dateien bleibt für Rechner ohne direkte Verbindung; die Anfrage kommt als Datei.

## Optionen und Entscheidung

1. Weiter von Hand mit Vorlagen: fehleranfällig, Schlüssel gehen durch Menschenhände. Bleibt für fremde Ziele bestehen.
2. Der Agent legt sein Repository selbst an: Dafür bräuchte er Speicherschlüssel. Verworfen.
3. **Gewählt:** ein Formular mit Name, Anfrage des Rechners, Verzeichnis, Löschschutz, Limit und Uhrzeit. Den Rest legt die Appliance an.

- **Ablauf:** registrieren, Speicher (Root-Helfer), Repository, Plan, Übernahme durch Neustart. Jeder Schritt ist wiederholbar, nach einem Abbruch geht es mit „Fortsetzen“ weiter. Es läuft immer nur eine Einrichtung, höchstens acht Rechner. Alle Namen folgen aus dem Rechnernamen.
- **Repository:** `r1` bis `r5` im eigenen Bucket. Der Object Lock schützt auch abgebrochene Versuche, deshalb nimmt ein neuer Versuch den nächsten Platz. Der Schlüssel der Quelle darf Locks unter genau diesen Plätzen lösen, sonst nichts löschen.
- **Rettungsbündel:** Endpunkt, Bucket, Pfad, Repository-ID und Repositorypasswort, verschlüsselt an den Wiederherstellungsschlüssel auf Papier. Erst nach dem Herunterladen gibt es die Einrichtungsdatei.
- **Einrichtungsdatei:** Zertifikat, Einmal-Token, Adressen und Server-CA aus `Config.AgentEndpoint`, Prüfsummen und Instanzkennung des Servers. Sie gilt zehn Minuten und nur für den Rechner, von dem die Anfrage stammt. Würde ein Agent das Serverzertifikat ablehnen, gibt es keine Datei, sondern diesen Grund.
- **Agent:** `prepare` erzeugt die Schlüssel auf dem Rechner, `install` meldet ihn an. Der Agent läuft als Benutzer der gesicherten Dateien ([Dienstdatei](../../deploy/agent/README.md)); `prepare` verweigert root, weil der Launcher als root nicht liest.
- **Planliste:** `planRun` nennt je Plan genau einen Zustand: läuft, nächster Lauf, nur von Hand oder was fehlt.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Repositorypasswort, Speicherschlüssel, private Schlüssel des Rechners, Sicherungen.
2. Vertrauensgrenzen: Nur Administratoren richten ein. Der Rechner erhält weder Repositorypasswort noch Speicherschlüssel in der Datei; das Passwort kommt je Lauf über die vorhandene Freigabe.
3. Angreifer und Fehler: Eine abgefangene Einrichtungsdatei nützt ohne die privaten Schlüssel des Rechners nichts. Die Prüfsumme der Anfrage steht in der Konsole zum Vergleich. Abbruch nach jedem Schritt und verlorene Antworten sind getestet.
4. Rechte und Secrets: Passwörter und Schlüssel liegen nur im Vault. Das Rettungsbündel verlässt den Server ausschließlich verschlüsselt.
5. Datenerhalt: Es wird nichts gelöscht oder überschrieben. Bestehende Repositories mit anderem Passwort werden verweigert. Die erweiterte Lock-Freigabe erlaubt kein Löschen von Daten, Index, Snapshots oder Schlüsseln.
6. Wiederherstellung: Mit Papierschlüssel, Rettungsbündel und einem Zugang zum Speicher öffnet restic das Repository ohne die Appliance.
7. Alternativen: siehe oben.
8. Restrisiken: Das Rettungsbündel enthält keinen Speicherzugang. Fällt ein Rechner mitten in der Sicherung aus, bleibt der Auftrag ungeklärt und sperrt weitere (eigenes Arbeitspaket). Dateien, die der Benutzer nicht lesen darf, lassen die Sicherung scheitern; eine Sicherung des ganzen Systems geht so noch nicht.

## Nachweis und Freigabe

- `internal/server/computer_setup_test.go`, `browser_computers_test.go`, `browser_agents_test.go`: Abbruch und Fortsetzen, Rechte, Formularfehler, Reihenfolge der Dateien, unbrauchbares Zertifikat, Appliance ohne Server-CA.
- `internal/server/plan_run_test.go`: jeder Zustand der Planliste.
- `internal/nativelab/computer_setup_test.go` gegen eine eigene RustFS-Instanz: Formular, Anlage, Übernahme, `install`, zwei Sicherungen, Wiederherstellung mit Inhaltsvergleich, Öffnen mit dem Rettungsbündel. Einmalig auch mit den Einschränkungen der Dienstdatei als Benutzerdienst gelaufen.
- Grenzen: nur Linux. Die erste Sicherung beginnt gleich nach der Verbindung. Neue Buckets antworten nach dem Setzen des Limits einige Sekunden mit 503; die Anlage wiederholt.
- Lauf im Image in qemu am 27. Dezember 2026 mit acht virtuellen Platten und eigenen Rechnern:
  - Einrichten über die Konsole, sichern und wiederherstellen; Inhalt, Rechte, Zeiten und Links gleich (416 Vergleichszeilen).
  - Zwei Platten im Betrieb entfernt: Sicherung und Wiederherstellung laufen weiter (420 Zeilen gleich). RustFS schreibt dabei laufend Fehlerzeilen über die fehlenden Platten.
  - Neustart mit nur sechs Platten: RustFS startet nicht, weil die Unit alle acht Einhängepunkte verlangt. Der Server läuft, der Speicher fehlt. Mit allen acht Platten ist alles wieder da.
  - Drei Fehler beim Einrichten gefunden und behoben (PR #139).
- Bekannte Grenzen aus dem Lauf:
  - Dateien eines anderen Benutzers als des Dienstbenutzers lassen sich noch nicht wiederherstellen; der Auftrag endet ohne Ergebnis.
  - Eine Quelle mit setuid-, setgid- oder sticky-Rechten bleibt nach der Sicherung auf „Läuft“.
  - Startet der Server ungeplant neu, während eine Rechnersicherung läuft oder nachgeprüft wird, bleibt sie auf „Abgleich erforderlich“ und sperrt den Rechner.
- Das Paket für den Agenten gibt es seit dem 28. Dezember 2026 [auf der Einrichtungsseite](2026-12-28-agent-download.md).
- Offen: Neustart mit fehlender Platte. Keine Betriebsfreigabe.
