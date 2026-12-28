# AP19: Ersteinrichtung der Appliance beim ersten Start (#33, Kriterium 3)

## Kontext und Status

- 20. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Justus hat am 20.12. entschieden, dass die Wurzel-CA beim Erststart entsteht (Entscheidungskarte im Projektthread, Option „Beim Erststart erzeugen“). Seit dem 28. Dezember legt der erste Aufruf im Browser den Administrator an; Einmalpasswort und Schlüssel auf der Konsole entfallen.
- Problem: Seit der [Produktnutzlast](2026-12-19-image-payload.md) enthält das Image Server und Helfer, aber der Server startet ohne `server.json` nicht. Root ist gesperrt und SSH aus; eine Einrichtung per Shell ist auf der Appliance nicht vorgesehen.
- Betroffen: `urbackupos-server appliance-init` (neu), `urbackupos-setup.service` (neu), Image-Firewall, [Zertifikats- und Anmeldeplan](2026-12-06-certificates-and-login.md) (Wurzel-CA), [Konsolenkonten](2026-12-06-console-accounts.md), [Zwischen-CA](2026-12-06-intermediate-ca.md).

## Optionen und Entscheidung

Wurzel-CA:

1. **Beim Erststart auf der Appliance** (gewählt): Der Wurzelschlüssel wird sofort mit einem Wiederherstellungsschlüssel (age X25519) verschlüsselt, der nur im RAM existiert, bis er im Browser aufbewahrt und bestätigt ist. Die Zwischen-CA wird im selben Lauf ausgestellt; danach kann die Appliance ohne den Papierschlüssel keine neue Zwischen-CA unterschreiben.
2. Offline auf einem Laptop: entspricht dem ursprünglichen Plan, braucht aber Laptop und USB-Stick für jede Einrichtung und jede neue Zwischen-CA. Bleibt als späterer Weg möglich.

Administrator (28. Dezember, entschieden von Justus: „im heimnetz ist das kein problem. es braucht keinen code“):

1. Langes Einmalpasswort auf der Konsole: bis zum 27. Dezember so gebaut, verworfen. Ein Gerät ohne Bildschirm lässt sich damit nicht einrichten, und das Abtippen ist mühsam.
2. Kurzer Code auf der Konsole: verworfen, gleiches Problem ohne Bildschirm.
3. **Assistent im Browser ohne Code** (gewählt): Wer ihn zuerst abschließt, ist Administrator. Danach ist er dauerhaft zu.

Ablauf (`urbackupos-setup.service`, als Dienstbenutzer `urbackupos`, solange `/srv/ubos/server/server.json` fehlt oder der Papierschlüssel nicht bestätigt ist):

1. Listen-Adresse: die eine private IPv4-Adresse der Appliance (DHCP). Keine oder mehrere: Abbruch mit Meldung, neuer Versuch nach 20 s; bei mehreren wählt ein Mensch am [Notfallmenü](2026-12-27-emergency-console.md).
2. Zustand `state/` (Schema aktuell), Appliance-Schlüssel `appliance-key/` (age), Tresorschlüssel `vault-key/`.
3. Wurzel-CA `root-ca/` (auditiert, Schlüssel verschlüsselt an den Wiederherstellungsschlüssel), Zwischen-CA-Anfrage `intermediate-request/` (Schlüssel verschlüsselt an den Appliance-Schlüssel), Zwischen-CA `intermediate/` (auditiert).
4. Ein Status-Client `status-client/` als Pflicht-Bootstrapclient der Konfiguration (24 h gültig, für eine spätere lokale Zustandsprobe).
5. Webzertifikat `web-tls/`: für die IP, zwei Jahre, seit dem 27. Dezember aus der eigenen [Server-CA](2026-12-27-server-ca.md) statt selbst signiert. Der Browser warnt; der SHA-256 steht im Menü am Gerät zum Vergleich. ACME (Stufe 5) ersetzt es später.
6. Der Zustand merkt sich in der Tabelle `appliance_setup`, dass der Assistent offen ist. Konten gibt es noch keine.
7. `server.json` zuletzt und atomar: nur Einträge dieses Geräts, die [festen](2026-12-27-appliance-settings.md) kommen aus dem Programm. API/Agenten `IP:9300` (mTLS), Weboberfläche `IP:9301`, `managed_identities`, `console_accounts`, `client_issuer`. Davor entsteht der Merker `recovery-unconfirmed`.
8. Der Wiederherstellungsschlüssel liegt danach nur in `/run/urbackupos-recovery/key.txt` (RAM, 0600). Er steht nicht auf der Konsole und nicht im Journal.

Assistent im Browser, in dieser Reihenfolge:

1. **Administrator:** Name (Vorschlag `admin`) und eigenes Passwort zweimal, 12 bis 256 Zeichen, keine Zeichenklassen. `Store.CompleteSetup` legt das Konto an und schließt den Assistenten im selben Schreibvorgang; von zwei gleichzeitigen Abschlüssen gewinnt genau einer. Der andere sieht „Bereits eingerichtet“ mit Zeitpunkt.
2. **Schlüssel aufbewahren:** Der neue Administrator sieht den Papierschlüssel, kann ihn speichern oder drucken und bestätigt das. Erst die Bestätigung löscht Datei und Merker. Vorher öffnet sich keine andere Seite. Gebraucht wird er zum Wiederherstellen und einmal im Jahr zum Erneuern der [Zwischen-CA](2026-12-27-certificates-page.md); die Übersicht erinnert 60 Tage vorher.
3. **Zweiter Faktor:** App-Code einrichten oder „Später“. Ohne Faktor steht auf der Übersicht ein Hinweis, der sich ausblenden lässt. Einrichten und Entfernen geht jederzeit im eigenen Konto ([Konsolenkonten](2026-12-06-console-accounts.md)).

Neustart vor der Bestätigung: Der alte Papierschlüssel ist weg. `appliance-init` legt Schlüssel, Wurzel-CA, Zwischen-CA und Status-Client neu an und tauscht sie als Letztes in die Konfiguration ein. Das geht nur, solange es weder Quelle noch Ziel gibt. Der Administrator behält sein Konto, meldet sich an und sieht den neuen Schlüssel.

Dauerhaft zu heißt:

- Offen ist der Assistent nur, wenn der Eintrag in `appliance_setup` besteht **und** kein Konto existiert. Den Eintrag schreibt nur `appliance-init` in einen Zustand, den es gerade selbst angelegt hat.
- Ein Zustand, der sich nicht lesen lässt, öffnet nichts. Der Server startet dann nicht oder antwortet mit einem Fehler.
- Fehlt `server.json`, obwohl es die root-eigene Kopie `/srv/ubos/rescue/recipient.txt` gibt, bleibt der Erststart aus. Das Menü am Gerät meldet, dass die Konfiguration fehlt.
- Eine zurückgespielte Konfiguration mit offenem Assistenten wird abgelehnt; eine wiederhergestellte Datenbank verliert den Eintrag.

Das Image öffnet zusätzlich TCP 9300 und 9301 in der nftables-Grundregel.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Wurzel- und Zwischen-CA-Schlüssel (Ausstellung von Agentenidentitäten), Konsolenzugang (Steuerzustand, Restore, Löschaufträge), Serverzustand.
2. Vertrauensgrenzen: Bis zum ersten Abschluss vertraut das Gerät jedem im eigenen Netz. Danach gelten Konto, Sitzung und Formularschutz; die API bleibt bei mTLS. Der Assistent antwortet nur Gegenstellen mit privater, Link-lokaler oder Loopback-Adresse und dem Subnetz der eigenen Schnittstellen.
3. Angreifer/Fehler:
   - Jemand im selben Netz ist schneller: siehe Restrisiken. Der Betreiber merkt es sofort, denn sein Assistent sagt „Bereits eingerichtet“ mit Zeitpunkt. Weg zurück: Neuinstallation, denn der Papierschlüssel gehört dem anderen.
   - Eine fremde Webseite im Browser des Betreibers: Der Server nimmt nur den eigenen Host an (DNS-Rebinding scheitert), der Abschluss verlangt genau einen `Origin` der eigenen Adresse, und der Server beantwortet keine CORS-Vorabfragen. Lesen kann eine fremde Seite nichts.
   - Verbindung zu einem falschen Gerät: Der Browser warnt vor dem Zertifikat. Der Fingerabdruck steht im Menü am Gerät; ohne Bildschirm fehlt dieser Vergleich.
   - Abbruch mitten in `appliance-init`: teilweise Dateien, kein `server.json`; der nächste Versuch verweigert ohne Aufräumen (keine Löschung von Schlüsselmaterial durch Automatik).
   - Abbruch im Browser: Vor dem Abschluss ist nichts gespeichert. Danach geht es nach der Anmeldung an derselben Stelle weiter.
   - Passwortraten: fünf Fehlversuche sperren ein Konto fünf Minuten; das gilt auch für die erneute Abfrage vor kritischen Schritten.
   - Mehrere oder keine private IPv4: keine Raterei.
4. Rechte und Secrets: Alles läuft als `urbackupos`, Dateien 0600/0700 in privaten Bündeln. Der Wurzelschlüssel liegt nur verschlüsselt auf der Platte. Der Wiederherstellungsschlüssel liegt nur im RAM, geht einmal über die angemeldete Verbindung an den Administrator (`Cache-Control: no-store`) und wird mit der Bestätigung gelöscht. Er steht nicht in Journal, Diagnosepaket oder Konfigurationskopie. Den öffentlichen Teil kopiert der Erststart nach `/srv/ubos/rescue`; sobald es einen Pool gibt, ersetzt er diese Kopie nicht mehr. Der Zwischen-CA-Schlüssel ist an den Appliance-Schlüssel verschlüsselt, der daneben liegt (Schutz durch den verschlüsselten Dienstbereich, der im Image noch fehlt).
5. Datenerhalt: keine Backupdaten betroffen.
6. Wiederherstellung: Verlust des Papierschlüssels: Agentenzertifikate laufen weiter, bis die Zwischen-CA nach einem Jahr abläuft; danach neue Wurzel und neue Einladung aller Agenten. Verlust von Passwort oder Faktor: Notfallmenü mit Papierschlüssel.
7. Gegenmaßnahmen und Alternativen: siehe Optionen. Verworfen: Wurzelschlüssel unverschlüsselt oder an den Appliance-Schlüssel verschlüsselt (dann wäre er nicht offline im Sinne des Plans).
8. Restrisiken:
   - **Wer im selben Netz schneller ist, kann ein frisches Gerät übernehmen.** Von Justus am 28. Dezember angenommen.
   - Ein Konto ohne zweiten Faktor hängt allein am Passwort. Von Justus als freiwillig entschieden; die Übersicht weist darauf hin.
   - Wer den Schlüssel im Browser speichert, hat ihn als Datei auf dem Computer.
   - Dienstbereich noch unverschlüsselt (LUKS folgt). Eigenes Webzertifikat bis ACME. Ändert sich die DHCP-Adresse, zieht der Server sie beim nächsten Start mit ([Server-CA](2026-12-27-server-ca.md)); DHCP-Reservierung weiter empfohlen. Keine Betriebsfreigabe.

## Nachweis und Freigabe

- `cmd/urbackupos-server/applianceinit_test.go`: Adresswahl (genau eine private IPv4); vollständiger Lauf erzeugt eine Konfiguration, die `server.New` annimmt; der Papierschlüssel steht nur in der RAM-Datei, nicht in der JSON-Ausgabe und nicht im Dienstbereich; nur er öffnet den Wurzelschlüssel; neuer Schlüssel nach Neustart vor der Bestätigung, verweigert bei bestätigtem Schlüssel und bei vorhandenen Quellen oder Zielen; teilweise Einrichtung wird verweigert, ohne etwas zu ändern oder zu löschen.
- `internal/state/first_run_test.go`: zwei gleichzeitige Abschlüsse, geschlossen nach erneutem Öffnen, Migration bestehender Konten, Nachweis mit Code oder Passwort samt Sperre, Entfernen des Faktors nur mit Code.
- `internal/server/browser_setup_test.go`: fremder Host, fremder und fehlender `Origin`, öffentliche Gegenstelle, Reihenfolge der Schritte, Schlüssel nur für den Administrator und nur bis zur Bestätigung.
- Browser gegen den echten Server: 360 bis 1440 px, vier Farben, hell und dunkel, zwei Browser gleichzeitig, keine Meldung der Barrierefreiheitsprüfung.
- qemu: frisches Image, SELinux erzwingend, bedient mit dem Browser. Zwei Browser schließen gleichzeitig ab: genau einer gewinnt, der andere sieht „Bereits eingerichtet“ mit Zeitpunkt. Neustart vor der Bestätigung: neuer Schlüssel, altes Konto. Fremder Host und fremde Herkunft abgelehnt. Nach Bestätigung standen weder beide Schlüssel noch das Passwort irgendwo auf der Systemplatte oder in der Konsolenausgabe. Danach ohne zweiten Faktor: Pool mit acht Platten, Rechner, Backup, Wiederherstellung, Sicherung der Konfiguration mit dem Passwort als Nachweis (falsches abgelehnt). Auf einer neuen Systemplatte Konfiguration zurückgespielt: altes Konto gilt, Assistent bleibt zu. `server.json` entfernt: Der Assistent geht nicht wieder auf, das Menü meldet „Konfiguration fehlt“. Ausschalten dauert zwei Sekunden. Bestehendes Gerät mit eingerichtetem zweiten Faktor: Update von 0.9.2 auf diese Version über die Oberfläche, der Assistent bleibt zu, der Faktor gilt weiter (Passwort allein und falscher Code abgelehnt), Backup und Wiederherstellung laufen danach.
- [Gerätename im Netz](2026-12-28-local-name.md). Offen: LUKS für den Dienstbereich, echte Hardware. RustFS-Dienst und Pool: [eigene Entscheidung](2026-12-20-pool-create-rustfs.md).
