# Sicherungsweg in den Pool über die Weboberfläche einrichten (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Entscheidungsvorlage (Claude im Auftrag von Justus). Status: vorgeschlagen, noch kein Code; die vier offenen Produktfragen sind als Annahmen gesetzt, nicht als Entscheidung von Justus. Gelesen auf main 49efe60.
- Problem: Sicherung und Wiederherstellung [über den Pool](2026-12-27-pool-backup-restore-path.md) funktionieren im Test, sind auf der Appliance aber nicht einrichtbar. Die nötigen Schritte sind Kommandos bei gestopptem Server; die Appliance hat keine Shell.
- Ziel: Ein Administrator richtet im Web einen Rechner samt Plan ein. Danach sichert der Rechner in den Pool, und derselbe Plan lässt sich wiederherstellen.
- Betroffen: REQ-UI-002, REQ-UI-003, REQ-RET-001, SEC-004, SEC-007, SEC-009, SEC-010; `internal/server`, `internal/rustfsiam`, `internal/restic`, `cmd/urbackupos-agent`, ein neuer Root-Helfer und die Units im Image.

## Bestand und Lücken

| Punkt | Stand im Quelltext |
| --- | --- |
| Konfiguration | `appliance-init` schreibt `server.json` einmalig ([applianceinit.go](../../cmd/urbackupos-server/applianceinit.go)) ohne `agent_dispatch`, `agent_completion` und `local_jobs`. Der Server öffnet diese Abschnitte nur beim Start (`newServer` in [server.go](../../internal/server/server.go)). |
| Mehrere Pläne | Die Agentenregistrierung ist ein unveränderliches Bündel mit höchstens 32 Einträgen ([binding.go](../../internal/agentbinding/binding.go)). Die Abschlussprüfung bindet ihre Liste nicht ans Laufzeitverzeichnis und lässt sich erweitern. Die Restore-Laufzeit schreibt alle Bindungen und Ziele in ein Manifest; jede Änderung endet mit `native runtime binding changed` (`openRuntime` in [config.go](../../internal/restic/config.go)). |
| Speicherzugang | Der Wartungszugang zu RustFS liegt unter `/srv/ubos/rustfs/maintenance.key` (root, 0600, Verzeichnis 0700; [rustfsinit.go](../../internal/storageprov/rustfsinit.go)). `/srv/ubos/keys` enthält die LUKS-Schlüssel. Der Benutzer `urbackupos` kann beides nicht lesen ([tmpfiles](../../deploy/appliance/tmpfiles.d/urbackupos.conf)). |
| Bucket und Benutzer | `rustfsiam.Provisioner` legt Bucket, Policy und Benutzer an und schreibt die Schlüssel selbst in den Tresor ([provision.go](../../internal/rustfsiam/provision.go)). Dafür braucht er Wartungszugang und Zustand im selben Prozess. Eine Quota setzt er nicht. |
| Quota-Helfer | Vorhanden, aber nicht in der Nutzlast ([appliance_payload.py](../../scripts/appliance_payload.py)); seine [Unit](../../deploy/appliance/systemd/urbackupos-quota.service) zeigt auf Laborpfade. |
| Tresor | `appliance-init` legt keinen an. `agent-provision` erzeugt ihn mit einem eigenen Schlüssel und scheitert, sobald einer besteht ([agentprov.go](../../internal/agentprov/agentprov.go)). |
| Rechnerkonfiguration | [browser_agents.go](../../internal/server/browser_agents.go) gibt Platzhalter aus und setzt `launcher.remote` nicht. Als Adresse steht dort die der Weboberfläche (Port 9301). Die Agentenschnittstelle liegt auf der Appliance auf Port 9300; der Weblistener beantwortet `/api/` mit 404. |
| Erstes Zertifikat | Die Seite verlangt ein fertiges Agentenzertifikat. Die Appliance stellt aber nur Verlängerungen aus ([agent_renew.go](../../internal/server/agent_renew.go)); für das erste gibt es keinen Weg im Web. |
| Agent auf dem Rechner | `urbackupos-agent` kennt nur `--config`. Schlüssel, Quellprofil und Laufzeitverzeichnis legt auf einem entfernten Rechner bisher nichts an ([main.go](../../cmd/urbackupos-agent/main.go)). |

## Optionen und Empfehlung

### 1. Speichern und Übernehmen

1. **Ein Bündel je Plan, geordneter Neustart** (empfohlen): Der Server schreibt `/srv/ubos/server/plans/<plan>/` mit `privatefs.CreateBundle`: exklusiv, privat, nur IDs, Digests und Tresorverweise. `server.json` erhält einmalig ein Feld für dieses Verzeichnis und bleibt sonst fest. Beim Start baut der Server aus allen vollständigen Bündeln Registrierung, Abschlussprüfung, Gateway und Restore. Registrierung und Restoreziel liegen je Plan im Bündel; im Speicher entsteht daraus eine gemeinsame Sicht.
2. `server.json` umschreiben: verworfen. Ein Fehler darin sperrt die gesamte Weboberfläche aus.
3. Im laufenden Betrieb nachladen: verworfen für v1. Registrierung, Router und Wiederanlaufprüfung sind auf einen einmaligen Aufbau ausgelegt (`Router.Recover` in [router.go](../../internal/jobs/router.go)).

**Neustart**: Der Server beendet sich selbst mit einem festen Code; die Unit erhält dafür `RestartForceExitStatus`. Heute startet sie nur nach Fehlern neu (`Restart=on-failure`). Das braucht keine Root-Rechte. Übernommen wird nur, wenn kein Auftrag läuft: Die Vergabe hält die Berechtigung zur Schlüsselausgabe im Arbeitsspeicher ([agent_dispatch.go](../../internal/server/agent_dispatch.go)), und ein Neustart trennt laufende Übertragungen. Bis dahin zeigt die Seite „Wird übernommen, sobald kein Auftrag läuft“. Neue Aufträge starten in dieser Zeit nicht.

**Fehlerhaftes Bündel**: Die Weboberfläche muss trotzdem starten. Der betroffene Plan bleibt gesperrt und erscheint als Fehler; er wird weder übersprungen noch repariert. Bei beschädigten Restore-Nachweisen bleibt die bestehende globale Sperre für Aufträge erhalten.

### 2. Bucket, Quota, Benutzer, Repository

1. **Eigener Root-Helfer `urbackupos-pool-source`** (empfohlen): gleiches Muster wie der Pool-Helfer (privater Spool, `.path`-Unit, Statusdatei). Aufteilung:
   - *Server*: schreibt Plan, Quelle, Ziel, Sperrfrist, Quota und den öffentlichen Tresorschlüssel in die Anfrage.
   - *Helfer*: prüft alles erneut, leitet Bucket- und Policynamen selbst ab, legt Bucket mit Object Lock, harte Quota, Policy und Benutzer an und liest die Quota zurück. Die neuen S3-Schlüssel gibt er nur mit age verschlüsselt in den Spool. Er öffnet weder Zustand noch Tresor.
   - *Server*: übernimmt die Schlüssel in den Tresor, erzeugt das Repositorypasswort und führt `restic init` mit dem Schlüssel dieser Quelle aus. Deren Policy erlaubt Anlegen und Lesen im eigenen Bucket. Danach liest er das Konfigurationsobjekt zurück und berechnet `native_config_sha256` aus genau diesen Bytes.
2. Aktion in `urbackupos-pool` ergänzen: verworfen. Dieser Helfer formatiert Platten und läuft ohne Dateisystemschutz. Ein Netz- und Schlüsselweg gehört nicht in denselben Prozess.
3. Server liest den Wartungsschlüssel: verworfen. Ein übernommener Server könnte dann alle Buckets und Benutzer verwalten.

Dafür wird `rustfsiam.Provisioner` in Speicherteil und Tresorteil getrennt; das bestehende Kommando nutzt danach beide. Der Quota-Helfer gehört mit korrigierten Pfaden in die Nutzlast, damit sich das Limit später ändern lässt.

**Wiederaufnahme**: Jeder Schritt steht im Zustand der Einrichtung. Eine Wiederholung findet Vorhandenes und prüft es, statt es zu ersetzen. Ein Bucket wird nie gelöscht. Geht die Antwort mit den S3-Schlüsseln verloren, legt der Helfer einen neuen Schlüssel an und entfernt den alten Benutzer. Ein begonnenes `restic init` wird nur weiterverwendet, wenn sich das Repository mit dem gespeicherten Passwort öffnen lässt; das Passwort muss deshalb vor `init` im Tresor liegen.

### 3. Rechner

1. **Schlüssel entstehen auf dem Rechner** (empfohlen). Neuer Befehl `urbackupos-agent prepare`: erzeugt Transportschlüssel mit Zertifikatsanfrage und Empfängerschlüssel und gibt einen Textblock ohne Geheimnis aus. Das Formular nimmt Textblock, Quelle, Ziel, Plan und Quellpfad auf.
   - Der Server prüft die Anfrage wie bei der Verlängerung und stellt über die Zwischen-CA das erste Zertifikat aus. Name, Rolle und Rechte kommen nie aus der Anfrage.
   - Zurück kommt eine Datei: Zertifikatskette, Server- und Client-CA, Einladungstoken und Konfiguration ohne Platzhalter, mit `launcher.remote: true` und der Adresse des Agentenlisteners.
   - `urbackupos-agent install <Datei>` meldet den Rechner an, legt Quellprofil, leeres Repositoryverzeichnis und Laufzeitverzeichnis an und prüft den Digest des installierten Launchers selbst. Der Server kennt nur den Digest seiner eigenen Version; bei Abweichung bricht der Befehl ab.
2. Server erzeugt alle Schlüssel und liefert ein fertiges Paket: verworfen. Private Schlüssel lägen im Browser und im Downloadordner.
3. Nur Platzhalter füllen, Rest von Hand: verworfen. Für das erste Zertifikat fehlt damit weiterhin der Weg.

Ein Token gilt zehn Minuten. Deshalb laufen erst Bucket, Repository und Übernahme, danach entsteht die Datei. Der Quellpfad ist auf der Appliance nur eine Angabe; ob er existiert, prüft der Rechner.

Zertifikate gelten höchstens 24 Stunden. `certificate_renewal` wird eingeschaltet. Ein Rechner, der länger aus ist, braucht heute eine neue Einladung ([Erneuerung](2026-12-07-agent-certificate-renewal.md)); für Laptops und Büro-PCs ist das im Alltag ein Problem (Frage 3).

### 4. Tresor

1. **Bei der Ersteinrichtung, mit eigenem Schlüssel** (empfohlen): `appliance-init` legt `vault-key/` an und initialisiert den Tresor. Für schon eingerichtete Appliances holt der erste Einrichtungsauftrag das einmalig nach: Schlüsselbündel exklusiv anlegen, dann `InitializeVault`. Bricht das dazwischen ab, wird der vorhandene Schlüssel verwendet und nicht neu erzeugt.
2. `appliance-key/` mitverwenden: verworfen. Er schützt den Schlüssel der Zwischen-CA. Ein Tausch des einen erzwänge den des anderen.

Zwei Folgen:

- **Rettung**: Ohne Tresorschlüssel sind alle Sicherungen unlesbar. Er liegt heute nur im Dienstbereich, und dieser ist noch nicht verschlüsselt. Repositorypasswort und Tresorschlüssel gehören deshalb in ein Rettungsbündel an den Wiederherstellungsschlüssel. Die Seite meldet „Eingerichtet“ erst, wenn dieses Bündel heruntergeladen wurde (SEC-010).
- **Protokollgrenze**: Der Tresor nimmt höchstens 8192 Ereignisse auf und verweigert danach jede Aktion ([vault.go](../../internal/state/vault.go)). Jede Schlüsselausgabe zählt. Gekürzt wird nur nach Archivierung beim externen Zeugen ([audit.go](../../internal/state/audit.go)), den die Appliance nicht hat. Ohne Lösung bleiben Sicherungen und Restores irgendwann stehen. Das muss vor dem Dauerbetrieb gelöst sein und ist ein eigenes Arbeitspaket.

### 5. Wiederherstellung

1. **Eine Restore-Laufzeit je Plan** (empfohlen): Jedes Bündel enthält eine `restore_only`-Bindung, ein eigenes Ziel und ein eigenes Laufzeitverzeichnis. Der gemeinsame Router führt sie zusammen; es bleibt ein Runner mit einer Wiederanlaufprüfung. Ein neuer Plan ändert so kein bestehendes Manifest. `local_jobs` kennt heute genau eine lokale Laufzeit und muss eine Liste annehmen.
2. Eine gemeinsame Laufzeit neu anlegen, sobald ein Plan dazukommt: verworfen. Der neuen Laufzeit fehlen die Nachweise früherer Wiederherstellungen. Deren Zielordner gelten dann als verwaist und sperren den Start ([restore_recovery.go](../../internal/restic/restore_recovery.go)).

Grenzen:

- **Neustart nach einer Wiederherstellung**: Nach einem abgeschlossenen `restore_only`-Restore fragt der Start den Sicherungspunkt erneut ab, erhält ohne laufenden Auftrag aber kein Passwort ([restore_point.go](../../internal/restic/restore_point.go)); die Wiederanlaufprüfung scheitert und der Server startet nicht. PR #122 behebt das für lokale Repositorys und schließt Netzrepositorys ausdrücklich aus. Für den Pool muss die Korrektur S3 einschließen, bevor die Einrichtung den Server neu startet. Für S3 am 27. Dezember 2026 nachgestellt: `TestNativeAgentPointProductRestoreAusRustFS` endet beim zweiten Serverstart mit `local job inventory failed`. Die Korrektur folgt als eigener PR nach #122.
- Der Router nimmt höchstens acht Teile auf. Für v1 heißt das höchstens acht Pläne; mehr braucht eine eigene Prüfung der Grenze.
- Ein Manifest enthält die Digests von restic und Launcher. Ein [A/B-Update](2026-12-05-ab-update-rollback.md) mit anderer Version macht jede bestehende Restore-Laufzeit unbrauchbar. Ein geprüfter Übergang muss vor dem ersten solchen Update stehen.
- Der Dateibaum (`catalogs`) ist für `restore_only` gesperrt ([local_restores.go](../../internal/server/local_restores.go)). Ausgewählt wird zunächst alles oder per Texteingabe.
- Das Ziel liegt auf der Appliance. Der Dienstbereich ist klein und die acht Slots gehören RustFS, für große Wiederherstellungen fehlt also Platz (Frage 2).

## Ablauf im Web

1. Auf dem Rechner `urbackupos-agent prepare` ausführen.
2. „Rechner einrichten“: Textblock, Name, Quellpfad, Zeitplan, Sperrfrist, Speicherlimit.
3. Vorschau mit Bucket, Sperrfrist und Limit; Hinweis, dass die Sperrfrist für geschriebene Daten nicht verkürzbar ist. Bestätigen.
4. Fortschritt je Schritt: Speicher, Repository, Übernahme. Bei einem Fehler stehen Schritt und Ursache da, „Erneut versuchen“ setzt dort fort.
5. Rettungsbündel und Einrichtungsdatei herunterladen; auf dem Rechner `install` ausführen.
6. Die Seite zeigt „Verbunden“ nach der Anmeldung und „Erste Sicherung bestätigt“ erst nach der Prüfung des Punkts.

## Sicherheitsbewertung (vorläufig)

1. Schutzgüter: Sicherungspunkte, Repositorypasswort, S3-Schlüssel, Tresorschlüssel, Wartungszugang, Agentenidentitäten.
2. Vertrauensgrenzen: Browser → Server (Administrator mit TOTP, CSRF) → Spool → Root-Helfer → RustFS. Rechner → Server nur über mTLS; der Textblock ist eine unvertraute Eingabe.
3. Angreifer/Fehler: Ein übernommener Server kann beim Helfer nur neue Quellen mit festen Namen und Grenzen anfordern. Er kommt weiterhin an die Daten vorhandener Quellen, weil er deren Tresorschlüssel hat. Ein vertauschter Textblock bindet den falschen Rechner; die Seite zeigt deshalb den Fingerabdruck zum Vergleich. Abbruch, voller Speicher und doppelte Anfrage enden in einem sichtbaren Zwischenstand.
4. Rechte und Secrets: Der Wartungszugang bleibt bei root. Keine Schlüssel in URL, Protokoll, Status oder Einrichtungsdatei. Der Einladungstoken ist einmalig und kurz gültig. Tresoreinträge aus dem Web tragen den angemeldeten Administrator im Protokoll; `Provisioner` schreibt heute fest `local-admin`.
5. Datenerhalt: Es wird nichts gelöscht. Object Lock im Modus COMPLIANCE ist nicht verkürzbar. Das Limit verhindert, dass ein Rechner den Pool füllt; ist es erreicht, scheitern neue Sicherungen sichtbar. Automatisches Aufräumen alter Punkte gehört nicht zu diesem Schritt.
6. Wiederherstellung: Mit Rettungsbündel und Pool bleibt das Repository ohne Appliance mit restic lesbar. Dieser Weg muss praktisch geprobt werden.
7. Alternativen: siehe je Punkt.
8. Restrisiken: unverschlüsselter Dienstbereich, RustFS als root, Protokollgrenze des Tresors, kein Update-Übergang der Restore-Laufzeit. Keine Betriebsfreigabe.

## Fragen an Justus

Bis Justus anders entscheidet, wird mit den folgenden Annahmen gebaut. Sie sind Vorschläge und von Justus noch nicht bestätigt.

1. **Sperrfrist und Speicherlimit**: Wie lange sollen Sicherungen unlöschbar sein, und wie viel Platz bekommt ein Rechner? **Annahme:** Die Sperrfrist ist ein Formularfeld mit der Vorgabe 14 Tage; das Limit ist ein Pflichtfeld ohne Vorgabe.
2. **Restoreziel**: Wohin sollen Wiederherstellungen? **Annahme:** zunächst ein Ordner im Dienstbereich mit Platzprüfung vor dem Start, nur für kleinere Mengen. Zurück auf den Rechner oder auf einen USB-Datenträger wäre ein eigener Schritt.
3. **Rechner, die länger als 24 Stunden aus sind**: neue Einladung von Hand oder eine längere Frist zum Erneuern? **Annahme:** für diesen Schritt neue Einladung, die Frist danach getrennt entscheiden. Eine längere Frist macht gestohlene Zertifikate länger nutzbar.
4. **Rettungsbündel**: Darf die Einrichtung ohne Download als fertig gelten? **Annahme:** nein, sie ist erst nach dem Download fertig.

Technische Punkte (Neustart nur im Leerlauf, höchstens acht Pläne in v1, eigener Helfer) gelten ohne Einwand wie empfohlen.

## Reihenfolge und Nachweise

1. Vorab: Serverstart nach abgeschlossener Wiederherstellung aus S3, zuerst als fehlschlagender Test.
2. Tresor bei der Ersteinrichtung, Helfer und Trennung des Provisioners. Tests: Wiederholung nach jedem Schritt, verlorene Antwort, falsche Eingaben, keine Schlüssel in Status und Protokoll.
3. Planbündel, Start mit mehreren Plänen, Neustart im Leerlauf. Tests: beschädigtes Bündel, laufender Auftrag, zweiter Plan nach abgeschlossener Wiederherstellung.
4. `prepare`, `install` und die Webseite, Deutsch und Englisch. Tests: fremde Zertifikatsanfrage, abgelaufener Token, abweichender Launcher, echte Browserprobe.
5. Lauf im Image mit einem zweiten Rechner: einrichten, sichern, neu starten, wiederherstellen, Inhalt vergleichen, zwei Platten entfernen.

Bisher wurde nur Quelltext gelesen; keiner dieser Nachweise ist gelaufen.
