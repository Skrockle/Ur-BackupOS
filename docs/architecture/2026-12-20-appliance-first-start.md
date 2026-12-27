# AP19: Ersteinrichtung der Appliance beim ersten Start (#33, Kriterium 3)

## Kontext und Status

- 20. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Justus hat am 20.12. entschieden, dass die Wurzel-CA beim Erststart entsteht (Entscheidungskarte im Projektthread, Option „Beim Erststart erzeugen“).
- Problem: Seit der [Produktnutzlast](2026-12-19-image-payload.md) enthält das Image Server und Helfer, aber der Server startet ohne `server.json` nicht. Root ist gesperrt und SSH aus; eine Einrichtung per Shell ist auf der Appliance nicht vorgesehen.
- Betroffen: `urbackupos-server appliance-init` (neu), `urbackupos-setup.service` (neu), Image-Firewall, [Zertifikats- und Anmeldeplan](2026-12-06-certificates-and-login.md) (Wurzel-CA), [Konsolenkonten](2026-12-06-console-accounts.md), [Zwischen-CA](2026-12-06-intermediate-ca.md).

## Optionen und Entscheidung

Wurzel-CA:

1. **Beim Erststart auf der Appliance** (gewählt): Der Wurzelschlüssel wird sofort mit einem Wiederherstellungsschlüssel (age X25519) verschlüsselt, der nur im RAM und auf der Konsolenanzeige existiert. Die Zwischen-CA wird im selben Lauf ausgestellt; danach kann die Appliance ohne den Papierschlüssel keine neue Zwischen-CA unterschreiben.
2. Offline auf einem Laptop: entspricht dem ursprünglichen Plan, braucht aber Laptop und USB-Stick für jede Einrichtung und jede neue Zwischen-CA. Bleibt als späterer Weg möglich.

Ablauf (`urbackupos-setup.service`, als Dienstbenutzer `urbackupos`, nur solange `/srv/ubos/server/server.json` fehlt):

1. Listen-Adresse: die eine private IPv4-Adresse der Appliance (DHCP). Keine oder mehrere: Abbruch mit Meldung, neuer Versuch nach 20 s.
2. Zustand `state/` (Schema aktuell), Appliance-Schlüssel `appliance-key/` (age).
3. Wurzel-CA `root-ca/` (auditiert, Schlüssel verschlüsselt an den Wiederherstellungsschlüssel), Zwischen-CA-Anfrage `intermediate-request/` (Schlüssel verschlüsselt an den Appliance-Schlüssel), Zwischen-CA `intermediate/` (auditiert). Der Wiederherstellungsschlüssel liegt nur im RAM-Arbeitsbereich `/run/urbackupos-setup` und wird nach der Ausstellung gelöscht.
4. Ein Status-Client `status-client/` als Pflicht-Bootstrapclient der Konfiguration (24 h gültig, für eine spätere lokale Zustandsprobe).
5. Webzertifikat `web-tls/`: für die IP, zwei Jahre, seit dem 27. Dezember aus der eigenen [Server-CA](2026-12-27-server-ca.md) statt selbst signiert. Der Browser warnt; der SHA-256 steht auf der Anzeige zum Vergleich. ACME (Stufe 5) ersetzt es später.
6. Konsolenkonto `admin` (Administrator) mit Einmalpasswort (20 Zeichen, rund 100 Bit). Der zweite Faktor (TOTP) wird bei der ersten Anmeldung eingerichtet.
7. `server.json` zuletzt und atomar: nur Einträge dieses Geräts, die [festen](2026-12-27-appliance-settings.md) kommen aus dem Programm. API/Agenten `IP:9300` (mTLS), Weboberfläche `IP:9301`, `managed_identities`, `console_accounts`, `client_issuer`.
8. Anzeige: Adresse, Zertifikats-SHA-256, Konto, Einmalpasswort, Wiederherstellungsschlüssel. Sie geht auf `tty1` und `/dev/console` und vor die Anmeldeaufforderung (`/run/issue.d`, verschwindet beim Neustart), nicht ins Journal. Die JSON-Ausgabe ins Journal enthält keine Geheimnisse.

Das Image öffnet zusätzlich TCP 9300 und 9301 in der nftables-Grundregel.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Wurzel- und Zwischen-CA-Schlüssel (Ausstellung von Agentenidentitäten), Konsolenzugang (Steuerzustand, Restore, Löschaufträge), Serverzustand.
2. Vertrauensgrenzen: Wer die lokale Konsole sieht, bekommt Einmalpasswort und Wiederherstellungsschlüssel. Das ist bei der Einrichtung gewollt (physischer Besitz). Netz: Weboberfläche nur mit Konto und TOTP, API nur mit mTLS.
3. Angreifer/Fehler: Jemand liest die Anzeige vor dem Betreiber → er kennt das Startpasswort; der Betreiber merkt es daran, dass der Faktor schon eingerichtet ist, und setzt die Appliance neu auf. Abbruch mitten im Lauf → teilweise Dateien, kein `server.json`; der nächste Versuch verweigert ohne Aufräumen (keine Löschung von Schlüsselmaterial durch Automatik). Zweiter Lauf bei bestehender Konfiguration → verweigert, nichts geändert. Mehrere oder keine private IPv4 → keine Raterei.
4. Rechte und Secrets: Alles läuft als `urbackupos`, Dateien 0600/0700 in privaten Bündeln. Der Wurzelschlüssel liegt nur verschlüsselt auf der Platte; der Wiederherstellungsschlüssel nur im RAM und auf Papier. Der Zwischen-CA-Schlüssel ist an den Appliance-Schlüssel verschlüsselt, der daneben liegt (wie bisher geplant: Schutz durch den verschlüsselten Dienstbereich, der im Image noch fehlt).
5. Datenerhalt: keine Backupdaten betroffen.
6. Wiederherstellung: Verlust des Papierschlüssels: Agentenzertifikate laufen weiter, bis die Zwischen-CA nach einem Jahr abläuft; danach neue Wurzel und neue Einladung aller Agenten. Verlust des Konsolenfaktors: `console-account-reset` braucht Shellzugang (im Image noch nicht vorgesehen, offener Punkt).
7. Gegenmaßnahmen und Alternativen: siehe Optionen. Verworfen: Wurzelschlüssel unverschlüsselt oder an den Appliance-Schlüssel verschlüsselt (dann wäre er nicht offline im Sinne des Plans).
8. Restrisiken: Anzeige bleibt bis zum Neustart vor der Anmeldeaufforderung sichtbar. Dienstbereich noch unverschlüsselt (LUKS folgt). Selbst signiertes Webzertifikat bis ACME. Feste IP aus dem ersten DHCP-Lease: ändert sich die Adresse, zieht der Server sie seit dem 27. Dezember beim nächsten Start mit ([Server-CA](2026-12-27-server-ca.md)); Netzwerkseite offen, DHCP-Reservierung weiter empfohlen. Kein Shellzugang für Rücksetzen. Keine Betriebsfreigabe.

## Nachweis und Freigabe

- `cmd/urbackupos-server/applianceinit_test.go`: Adresswahl (genau eine private IPv4); vollständiger Lauf erzeugt eine Konfiguration, die `server.New` annimmt; Anzeige enthält Passwort und Wiederherstellungsschlüssel, die JSON-Ausgabe nicht; Arbeitsbereich danach leer; nur der Wiederherstellungsschlüssel öffnet den Wurzelschlüssel, der Appliance-Schlüssel nicht; zweiter Lauf und teilweise Einrichtung werden verweigert, ohne etwas zu ändern oder zu löschen; ungültige Argumente.
- Laborlauf (qemu auf der .68 mit Netz und Portweiterleitung, Anmeldeseite per HTTPS): in #33.
- Offen: Neustart/Persistenz, Browseranmeldung mit TOTP im Image, IP-Wechsel, Rücksetzweg ohne Shell, LUKS für den Dienstbereich. RustFS-Dienst und Pool: [eigene Entscheidung](2026-12-20-pool-create-rustfs.md).
