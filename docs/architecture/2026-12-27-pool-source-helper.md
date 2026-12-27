# Tresor bei der Ersteinrichtung und Helfer für Quellen im Pool (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden; unabhängige Sicherheitsabnahme offen.
- Problem: Der Server darf den Wartungszugang zu RustFS nicht lesen, braucht für jeden Rechner aber Bucket, Limit, Policy und eigene Schlüssel. Eine neue Appliance hatte außerdem keinen Tresor.
- Zweiter Schritt der Vorlage [Sicherungsweg im Web einrichten](2026-12-27-pool-web-setup.md). Webseite, `restic init` und Übernahme in den Betrieb folgen dort als eigene Schritte.
- Betroffen: REQ-UI-002, REQ-RET-001, SEC-007, SEC-008, SEC-010; `internal/poolsource`, `internal/rustfsiam`, `internal/state`, `cmd/urbackupos-pool-source`, Units und Nutzlast des Images.

## Entscheidung

### Tresor

`appliance-init` legt `/srv/ubos/server/vault-key/` an und initialisiert den Tresor (`Store.EnsureVault`). Für bestehende Appliances ruft der erste Einrichtungsauftrag dieselbe Funktion auf; der Aufruf kommt mit der Weboberfläche.

- Der Schlüssel entsteht daneben und wird erst fertig an seinen Platz umbenannt.
- Ein vorhandener Schlüssel wird verwendet und nie ersetzt.
- Fehlt der Schlüssel zu einem bestehenden Tresor oder gehört er nicht dazu, endet die Funktion mit einem Fehler. Ein neuer Schlüssel könnte die Einträge nicht lesen.

### Aufteilung

| Teil | Darf | Darf nicht |
| --- | --- | --- |
| Server (`poolsource.Client`) | Anfrage schreiben, Antwort entschlüsseln, Schlüssel in den Tresor legen | Wartungsschlüssel lesen |
| Helfer `urbackupos-pool-source` (root) | Bucket, Limit, Policy und Benutzer einer Quelle anlegen | Zustand, Tresor, LUKS-Schlüssel oder Datenslots öffnen (`InaccessiblePaths`) |

`rustfsiam.Provisioner` ist dafür getrennt: `EnsureStorage` ist der Speicherteil, `StoreSourceKeys` der Tresorteil. `s3-source-provision` nutzt beide Bausteine weiter in einem Prozess und verweigert wie bisher eine vorhandene Quelle.

### Ablauf im Helfer

1. Anfrage prüfen: feste Felder, gültige IDs, Sperrfrist 1 bis 365 Tage, Limit 1 GB bis 1 PB, gültiger age-Empfänger. Ein Bucketname in der Anfrage ist ein unbekanntes Feld und damit ein Fehler.
2. Policy und Benutzer der Quelle lesen. Eine abweichende Policy, ein vorhandener Benutzer ohne Freigabe zum Ersetzen und mehr als 32 Quellen brechen ab, bevor sich etwas ändert.
3. Bucket mit Object Lock anlegen oder prüfen. Ein vorhandener Bucket ohne passende Policy muss leer sein, auch ohne alte Versionen. Fehlt nach einem Abbruch nur die Sperrfristregel, wird sie im leeren Bucket ergänzt.
4. Hartes Limit setzen und zurücklesen, danach Policy und Benutzer. Kein Schlüssel gilt also je ohne Limit.
5. Schlüssel an den Tresor verschlüsselt als `answer.age` ablegen, dann `status.json` auf `done` setzen.

Bucketname: `ubos-s-<Quelle>`. Ist das kein gültiger Bucketname, etwa wegen eines Unterstrichs, heißt er `ubos-h-<Hash>`.

### Wiederaufnahme

`Client.Advance` macht jeweils den nächsten Schritt und darf beliebig wiederholt werden. Maßgeblich ist der Tresor: Der geheime Schlüssel wird zuletzt und nur einmal geschrieben. Liegt er dort, ist das Paar vollständig.

- Antwort verloren, beschädigt oder zu einer anderen Anfrage: neue Anfrage mit der Freigabe, den Benutzer zu ersetzen. Seine Schlüssel hat niemand mehr.
- Tresorschlüssel nicht lesbar: Fehler, keine neue Anfrage.
- Keine Antwort nach fünf Minuten: Anfrage wiederholen. Der Helfer selbst endet nach zwei Minuten.
- Fehlgeschlagen: bleibt stehen, bis jemand „Erneut versuchen“ wählt.

**Ein Ziel je Quelle**: Der Tresor speichert je Ziel nur ein Schlüsselpaar und ein Passwort. Zwei Rechner brauchen deshalb zwei Ziele vom Typ S3. Der Server lehnt eine zweite Quelle für dasselbe Ziel ab, bevor der Helfer etwas anlegt. Die Weboberfläche soll das Ziel je Rechner selbst anlegen.

**Neue Quelle nur mit allen Platten**: Fehlt eine Platte, lehnt RustFS 1.0.7 jeden neuen Bucket mit 503 ab, auch bei nur einer fehlenden Platte. Ein Rest des Versuchs bleibt aber in seinen Systemdaten und wird bei der Rückkehr der Platte sogar nachgezogen. Danach meldet jede Anlage unter diesem Namen dauerhaft „NoSuchBucket“. Im Labor beobachtet am 27. Dezember 2026, bei einer im Betrieb gezogenen Platte und nach einem Start mit fehlenden Platten. Der Helfer fragt deshalb vor der ersten Anlage einer Quelle den Zustand der Platten ab und legt nichts an, wenn eine fehlt. Vorhandene Quellen sind nicht betroffen. Ein bereits verbrannter Name lässt sich damit nicht retten; der Rechner braucht dann einen anderen Namen.

### Quota-Helfer

`urbackupos-quota` ist jetzt Teil der Nutzlast und zeigt auf die Pfade der Appliance statt auf Laborpfade. Neue Appliances erhalten `quota_spool_dir` in `server.json`. Bestehende Appliances behalten ihre Datei; dort fehlt das Feld „Speicherlimit“ weiterhin. Installationen mit anderen Pfaden brauchen ein Drop-in für `ExecStart`.

## Sicherheitsbewertung

1. Schutzgüter: Wartungszugang, S3-Schlüssel, Repositorypasswörter, Tresorschlüssel, Sicherungspunkte.
2. Vertrauensgrenzen: Server (unprivilegiert) → Spool → Helfer (root) → RustFS auf Loopback. Endpunkt, CA und Schlüsseldatei stehen in der Unit und nie in der Anfrage.
3. Angreifer/Fehler: Ein übernommener Server kann höchstens 32 Quellen mit festen Namen, begrenztem Limit und höchstens 365 Tagen Sperrfrist anlegen und den Benutzer einer Quelle ersetzen. Letzteres stört nur die Sicherung dieser Quelle, deren Schlüssel er ohnehin lesen kann. Daten löschen oder fremde Buckets übernehmen kann er über den Helfer nicht. Links, FIFOs, zu große und fehlerhafte Anfragen werden abgelehnt.
4. Rechte und Secrets: Der Helfer behält von root nur `CAP_DAC_OVERRIDE` und erreicht nur 127.0.0.1. Status und Journal enthalten feste Texte oder einen HTTP-Status, nie den Antworttext von RustFS, weil dieser Schlüssel zitieren kann. Tresoreinträge tragen den übergebenen Aufrufer im Protokoll.
5. Datenerhalt: Weder Bucket noch Policy, Limit oder Sperrfrist werden ersetzt oder gelöscht. Entfernt wird nur ein Benutzer, dessen Schlüssel nicht vollständig im Tresor liegen.
6. Wiederherstellung: Ohne Tresorschlüssel sind die Schlüssel im Tresor verloren. Das Rettungsbündel dafür fehlt noch und muss vor „Eingerichtet“ stehen.
7. Alternativen: Aktion im Pool-Helfer und Wartungsschlüssel im Server, beide in der Vorlage verworfen. Den Schlüssel im Klartext in den privaten Spool zu legen wurde ebenfalls verworfen; er bliebe nach einem Abbruch liegen.
8. Restrisiken: Der Helfer läuft als root. Die Summe der Limits kann größer sein als der Pool. Die Grenzen 365 Tage und 32 Quellen sind technische Annahmen. Der Dienstbereich mit dem Tresorschlüssel ist noch nicht verschlüsselt. Keine Betriebsfreigabe.

## Nachweise

- `internal/poolsource`: Abbruch an jedem einzelnen Aufruf an RustFS, jeweils vor und nach der Wirkung sowie mit dauerhaft fehlendem RustFS; danach genau ein Benutzer, dessen Schlüssel zum Tresor passen. Dazu Abbruch zwischen beiden Tresoreinträgen, verlorene und fremde Antwort, falsche Anfragen und Pläne. Die Test-Engine zitiert in jeder Fehlermeldung alle Schlüssel; Status, Protokoll und Spool dürfen keinen enthalten.
- `TestNewSourceWaitsForAllDisks`: Bei fehlender Platte wird nichts angelegt, nach der Rückkehr gelingt es; eine vorhandene Quelle bleibt bedienbar.
- `internal/state`: `TestEnsureVaultResumesAndNeverReplacesAKey`.
- `internal/nativelab`: `TestPoolSourceHelferGegenRustFS` startet das echte Helferprogramm gegen RustFS 1.0.7-ubos.2 auf Loopback. Zwei Quellen, abgebrochener Bucket, verlorene Antwort, `restic init` mit den eigenen Schlüsseln, HTTP 403 im fremden Bucket, Limit zurückgelesen, fremder Bucket mit Daten abgelehnt. Nur synthetische Daten.
- Offen: Lauf der Units im Image unter SELinux, volles Limit während einer Sicherung, unabhängige Sicherheitsabnahme.
- Rückfall: Ein älterer Stand ignoriert `vault-key/`. `quota_spool_dir` kennt er bereits. Angelegte Buckets, Benutzer und Tresoreinträge bleiben bestehen.
