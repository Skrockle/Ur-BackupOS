# Pläne aus Bündeln starten und im Leerlauf übernehmen (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden; unabhängige Sicherheitsabnahme offen.
- Problem: Sicherung und Wiederherstellung über den Pool brauchen Einträge in `server.json` und Kommandos bei gestopptem Server. Die Appliance hat keine Shell, und ein Fehler in `server.json` sperrt die Weboberfläche aus.
- Dritter Schritt der Vorlage [Sicherungsweg im Web einrichten](2026-12-27-pool-web-setup.md), nach dem [Helfer für Quellen](2026-12-27-pool-source-helper.md). Das Formular folgt als vierter Schritt; bis dahin legt kein Webaufruf Pläne an.
- Betroffen: REQ-UI-002, REQ-RET-001, SEC-004, SEC-007, SEC-010; `internal/server`, `internal/jobs`, `internal/state`, `internal/agentbinding`, `internal/restic`, `cmd/urbackupos-server`, Server-Unit.

## Entscheidung

### Bündel

`server.json` erhält einmalig den Abschnitt `agent_plans` mit vier festen Pfaden. Je Plan entsteht ein Verzeichnis `/srv/ubos/server/plans/<plan>/`:

| Teil | Inhalt |
| --- | --- |
| `registry` | Registrierung genau dieses Rechners |
| `restore-registry`, `restore-target` | Wiederherstellungsziel dieses Plans |
| `restore-runtime`, `restore-scratch` | eigene Restore-Laufzeit |
| `plan` | IDs, Digests, Speicheradresse und Tresorverweise; wird zuletzt geschrieben und macht das Bündel vollständig |

Kein Teil enthält einen Schlüssel. Reste eines abgebrochenen Versuchs liefen nie; sie werden nach `.incomplete-<plan>-<Zeit>` verschoben und weder weiterverwendet noch gelöscht. Ein vollständiges Bündel wird nicht überschrieben.

restic und der Launcher müssen dem Dienstbenutzer gehören. Der Server legt deshalb private Kopien unter ihrem Digest ab. Ein Plan behält so nach einem Update seinen Launcher.

### Start

Der Server liest die Bündel nur beim Start und prüft jedes mit denselben Regeln wie die bisherigen Einzelabschnitte. Daraus entstehen eine gemeinsame Registrierung, eine Abschlussprüfung, ein Gateway und ein Router mit einer Restore-Laufzeit je Plan. Es bleibt bei einem Runner.

- **Fehlerhaftes Bündel**: Nur dieser Plan ist gesperrt und erscheint mit Grund. Beanspruchen zwei Bündel denselben Rechner, dasselbe Ziel oder denselben Bucket, sind beide gesperrt, weil nicht feststeht, welches stimmt.
- **Unfertige Wiederherstellung eines gesperrten Plans**: Sie hält weiterhin alle Aufträge an. Eine unfertige Sicherung des Rechners tut das nicht, denn sie gehört der Vergabe an Rechner und nicht dem Router.
- **Speicher noch nicht bereit**: Die Aufträge warten, bis `/health/ready` über geprüftes TLS antwortet. Die Inventur läuft nur einmal je Prozess ([Ausnahme: Zeitende](2026-12-27-plan-recovery-limits.md)), und jede Schlüsselausgabe zählt gegen die Protokollgrenze des Tresors.
- **Inventur abgelehnt**: Kein Auftrag startet, das Gateway antwortet mit 503, die Weboberfläche bleibt erreichbar.

**Abweichung**: Für [lokale Serverjobs](2026-10-31-managed-local-jobs.md) muss die Inventur vor der Annahme von HTTP fertig sein. Mit Planbündeln startet die Konsole vorher, sonst wäre die Appliance bei einem Speicherfehler nicht bedienbar. Die Schutzwirkung bleibt: Vor der vollständigen Inventur läuft kein Auftrag. Für handgeschriebene Abschnitte gilt die alte Regel unverändert.

### Übernahme

1. Nach dem Schreiben des Bündels nimmt der Speicherzustand keinen neuen Auftrag mehr an (`Store.PauseIntake`). Die Sperre gilt nur in diesem Prozess und endet mit ihm.
2. Angebote, zu denen noch kein Schlüssel ausgegeben wurde, gehen zurück in die Warteschlange. Sonst hielte ein ausgeschalteter Rechner die Übernahme auf.
3. Sobald kein Auftrag läuft und kein Bündel geschrieben wird, endet der Prozess mit Code 75. Die Unit startet ihn dafür neu (`RestartForceExitStatus=75`). Die Ports bleiben dabei [offen](2026-12-27-restart-without-gap.md).

Laufende Sicherungen und Wiederherstellungen werden nicht abgebrochen.

**Nachtrag 31. Dezember, Neustart im selben Prozess**: Die Anmeldungen stehen nur im Speicher. Mit dem Prozess endeten sie, und wer gerade einen Rechner anband, musste sich neu anmelden. Der Server beginnt deshalb nach Schritt 3 im selben Prozess von vorn: Er schließt Aufträge, Zustand und Tresor, liest Konfiguration und Bündel neu und macht die Inventur wie bei jedem Start. Der Neubeginn übernimmt nur zwei Dinge:

- die beiden offenen Ports (`heldsocket` behält dafür eine eigene Kopie),
- die laufenden Anmeldungen (`Sessions.Adopt`): nur im Speicher, mit ihren alten Fristen, nur für dieselbe Adresse und dieselbe Art der Anmeldung. Jeder Aufruf prüft Konto und Rechte weiterhin neu am Zustand.

Endet beim Schließen etwas nicht sauber oder scheitert der Neubeginn, endet der Prozess wie bisher und systemd startet ihn. Dann ist eine neue Anmeldung nötig, ebenso nach Update, Neustart des Geräts und Wechsel der Adresse. Bündel im laufenden Betrieb einzuhängen bleibt verworfen: Registrierung, Abschlussprüfung, Gateway, Router und Runner entstehen gemeinsam aus einer vollständigen Inventur.

Sicherheit: Anmeldungen kommen nicht auf Platte und nicht zu systemd; gespeichert sind wie bisher nur Prüfsummen von Sitzung und CSRF-Schutz. Sie leben nicht länger als ohne Neustart. Restrisiko: Ein Fehler, den nur ein neuer Prozess behebt, bleibt über die Übernahme bestehen.

### Nur Rechner, die sich melden

Ein Angebot hält die Sperren für Quelle und Ziel und belegt einen der beiden Sicherungsplätze. Bisher bekam auch ein ausgeschalteter Rechner eins und behielt es bis zu 24 Stunden; so lange war sein Restore blockiert. Mit Planbündeln erhält ein Rechner nur dann Aufträge, wenn er in den letzten fünf Minuten danach gefragt hat. Schweigt er danach, geht ein Angebot ohne ausgegebenen Schlüssel zurück in die Warteschlange. Das Abfrageintervall des Rechners muss deshalb deutlich unter fünf Minuten liegen.

Nach der Schlüsselausgabe gilt das nicht: Ein Laptop darf während der Sicherung schlafen und danach weitermachen.

### Feste Werte

Zwei Sicherungen gleichzeitig, daneben eine Wiederherstellung, höchstens acht Pläne (Grenze des Routers), höchstens 24 Stunden je Auftrag.

## Sicherheitsbewertung

1. Schutzgüter: Sicherungspunkte, Repositorypasswörter und S3-Schlüssel im Tresor, Restore-Nachweise, laufende Aufträge, Bedienbarkeit der Appliance.
2. Vertrauensgrenzen: Administrator → Server → Dienstbereich → RustFS über TLS; Rechner → Gateway über mTLS wie bisher. Der Neustart braucht keine Root-Rechte.
3. Angreifer/Fehler: Ein Bündel kann nur anlegen, wer den Dienstbereich schreiben kann; dort liegen Zustand und Tresorschlüssel ohnehin. Links, fremde Einträge, falsche Rechte und geänderte Digests sperren den Plan oder das ganze Verzeichnis. `AddAgentPlan` verlangt einen Administrator, prüft aber keine Browsersitzung; das muss der spätere Handler tun.
4. Rechte und Secrets: Bündel, Status und Meldungen enthalten keine Schlüssel und keine Pfade. Die Bereitschaftsabfrage sendet keinen Schlüssel und folgt keiner Umleitung.
5. Datenerhalt: Es wird kein Bündel, Restoreziel und keine Laufzeit gelöscht oder repariert. Ein zurückgegebenes Angebot hat keinen Schlüssel ausgegeben, also auch nichts geschrieben.
6. Wiederherstellung: Fällt ein Bündel aus, bleiben Bucket, Tresor und Zustand erhalten. Einen Weg, ein beschädigtes Bündel im Web zu ersetzen, gibt es noch nicht.
7. Alternativen: `server.json` umschreiben, im Betrieb nachladen und eine gemeinsame Restore-Laufzeit, alle in der Vorlage verworfen.
8. Restrisiken:
   - **Rechner fällt während einer Sicherung endgültig aus**: Er belegt seinen Platz bis zu 24 Stunden; so lange wartet auch eine Übernahme, und währenddessen startet kein anderer Auftrag. Danach bleibt der Auftrag nach der bestehenden Regel der [Vergabe](2026-12-03-agent-dispatch-owner.md) auf Dauer ungeklärt und sperrt weitere Sicherungen und Wiederherstellungen dieses Rechners. Einen Weg, ihn aufzulösen, gibt es bisher nur für Wiederherstellungen. Das muss vor dem Dauerbetrieb gelöst sein und ist ein eigenes Arbeitspaket.
   - Zustand und Runner nahmen höchstens 4096 Aufträge auf; [seit Schema 25](2026-12-27-ledger-limits.md) reichen sie zehn Jahre.
   - Eine neue restic-Version macht bestehende Restore-Laufzeiten unbrauchbar. Vor dem ersten solchen Update muss ein geprüfter Übergang stehen.
   - Bestehende Appliances haben kein Feld `agent_plans` und behalten ihr bisheriges Verhalten.
   - Das Restoreziel liegt im kleinen Dienstbereich; eine Platzprüfung fehlt.
   - Der Start der Programme aus `/srv/ubos` ist unter SELinux nicht geprüft. Keine Betriebsfreigabe.

## Nachweise

- `internal/server`: beschädigtes, unvollständiges und widersprüchliches Bündel sperrt nur seinen Plan; laufender Auftrag verzögert den Neustart; Angebot ohne Schlüssel kehrt zurück; nur Rechner, die sich melden, erhalten Aufträge; abgelehnte Inventur lässt die Konsole laufen.
- `internal/jobs`, `internal/state`, `internal/agentbinding`: Aufträge der Rechner blockieren den Router nicht, keine Annahme nach der Pause, Zusammenführen der Registrierungen.
- `internal/nativelab`: `TestAgentPlansTakeoverAusRustFS` mit echtem restic, Launcher und RustFS auf Loopback. Ersten Plan übernehmen, ganze Wiederherstellung mit Inhaltsvergleich, zweiten Plan nach dieser abgeschlossenen Wiederherstellung übernehmen, danach eine einzelne Datei wiederherstellen. Der Test startet den Server im selben Prozess neu, nicht über systemd. Nur synthetische Daten.
- Nachtrag: `TestSignInSurvivesThePlanTakeover` (zwei Übernahmen, Seite und Formular mit derselben Anmeldung), `TestSessionsSurviveARestartInTheSameProcess` (Fristen, fremde Adresse, andere Anmeldung), `TestConnectionWaitsForTheNextServerOfThisProcess`.
- Offen: Neustart über die Unit im Image, Sicherung zweier echter Rechner nebeneinander, unabhängige Sicherheitsabnahme.
- Rückfall: Ein älterer Stand kennt `agent_plans` nicht und lehnt eine `server.json` mit diesem Feld ab. Vor einem Rückfall muss der Abschnitt entfernt werden; die Bündel bleiben liegen.
