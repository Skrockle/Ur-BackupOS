# Konsolenkonten mit Passwort und zweitem Faktor (#105, Stufe 2)

## Kontext und Status

- 6. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Unabhängige Sicherheitsabnahme bleibt Folgegate.
- Status: vorläufig entschieden. Stufe 2 des [Zertifikats- und Anmeldeplans](2026-12-06-certificates-and-login.md). Betroffen: `internal/state` (Schema 21), `internal/access` (Sitzungen), `internal/server` (Web-Listener), `urbackupos-server`.
- Problem: Die Konsole verlangte bisher ein Clientzertifikat im Browser oder die Labor-Passwortanmeldung (`test_password_login`), die nie auf einer echten Appliance laufen darf. Seit Stufe 1 hat die Konsole einen eigenen Listener ohne Clientzertifikat; dort fehlte eine produktfähige Anmeldung.
- Bisher: Jede Browsersitzung war an einen verifizierten Zertifikatsfingerabdruck gebunden. Das bleibt für den mTLS-Weg unverändert.
- Seit dem 28. Dezember lässt sich ein vergessenes Passwort auf Wunsch [per Mail](2026-12-28-recovery-mail.md) ersetzen, der zweite Faktor nicht.

## Optionen und Entscheidung

1. Labor-Passwortanmeldung behalten: verworfen, ein gemeinsames Passwort ohne Identität, Widerruf und zweiten Faktor.
2. Nur Passkeys/WebAuthn: sicherer, braucht aber eine eigene CBOR-/COSE-Prüfung oder neue Abhängigkeiten und eine Wiederherstellung bei Geräteverlust. Für später vorgesehen.
3. **Gewählt:** Konten mit argon2id-Passwort und TOTP (RFC 6238) als Pflichtfaktor, gebunden an die vorhandenen verwalteten Identitäten.

Ergänzung 28. Dezember 2026 (entschieden von Justus, Schema 26): **Der zweite Faktor ist freiwillig.**

- Ein Passwort, das jemand anderes gesetzt hat, steht in `console_onetime`. Es öffnet nur das Formular für ein eigenes Passwort. Der Faktor wird danach angeboten und lässt sich überspringen.
- Wer einen Faktor hat, braucht ihn bei jeder Anmeldung. Entfernen geht nur mit einem Code oder über das [Notfallmenü](2026-12-27-emergency-console.md).
- Kritische Schritte prüfen alle über `Store.ConfirmConsoleProof`: mit Faktor ein neuer App-Code, ohne Faktor das Passwort. Fehlversuche zählen wie bei der Anmeldung.
- Faktor einrichten verlangt das Passwort und beendet die Sitzungen des Kontos. Eine gestohlene Sitzung kann also keinen fremden Faktor setzen.
- Migration aus 25: Konten ohne bestätigten Faktor hatten noch ihr Startpasswort und gelten als Einmalpasswort. Konten mit Faktor bleiben unverändert.

Ablauf bis zum 27. Dezember:

- `urbackupos-server console-account-create --config C --id I --role R [--sources …] [--repos …]` liest das Passwort von der Standardeingabe (nie aus Argumenten, nie in der Ausgabe). Es legt eine aktive Identität mit Rolle Administrator, Backupoperator oder Auditor an und ein Konsolen-Credential, das wie ein Zertifikatsfingerabdruck in `identity_credentials` steht. Agentenrollen sind ausgeschlossen. Ereignis `identity.enrolled`.
- `console-account-reset` setzt ein neues Passwort, entfernt den Faktor und hebt eine Sperre auf (`credential.rotated`).
- Konfiguration: `console_accounts: true` verlangt `web_listen` und `managed_identities` und schließt `test_password_login` aus.
- Erste Anmeldung: Passwort ohne Code öffnet eine Sitzung, die nur `/admin/factor` und Abmelden erreicht. Die Seite zeigt den Schlüssel als Text (die CSP erlaubt keine Bilder). Bestätigt wird mit einem gültigen Code und einem neuen Passwort (zweimal, 12–256 Zeichen, nicht gleich dem bisherigen); beides wird in einem Schritt gespeichert. Das Startpasswort aus Ersteinrichtung oder `console-account-reset` öffnet die Konsole danach nicht mehr (Ergänzung 20.12.2026, Laborbefund: es blieb vorher gültig). Danach endet die Sitzung; es gilt nur das neue Passwort mit Code.
- Jede Anfrage liest das Sitzungs-Credential und prüft es frisch mit `AuthenticateIdentity` (Widerruf, Gültigkeit, genau ein aktives Credential). Ein widerrufenes Konto verliert den Zugang mit der nächsten Anfrage.
- Seit 31. Dezember: Passwort und Code in zwei Schritten, Dauer einstellbar, siehe [Anmeldung und Abmelden](2026-12-31-login-steps-and-idle.md).
- Sitzungen, CSRF, 30 Minuten Laufzeit und 5 Minuten Leerlauf kommen aus dem gemeinsamen `access.Sessions`; neu ist nur die Bindung an eine Verbindung ohne Zertifikat auf dem konfigurierten Host.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Steuerzustand und Rechte der Konsole; über sie Restore- und Löschaufträge. Keine Backupschlüssel werden ausgegeben.
2. Vertrauensgrenzen: Browser zu Web-Listener (Server-TLS, HSTS). Der Web-Listener bedient nur `/` und `/admin/`; API und Agenten bleiben auf dem mTLS-Listener.
3. Angreifer/Fehler: Passwortraten (fünf Fehlversuche sperren das Konto fünf Minuten, unbekannte Konten kosten dieselbe argon2id-Arbeit, eine einzige Fehlermeldung für alle Ablehnungen); Codewiederholung (verwendeter Zeitschritt wird gespeichert und nie wieder angenommen); gestohlener Sitzungscookie (`__Host-`, HttpOnly, SameSite=Strict, kurze Laufzeit, frische Identitätsprüfung); CSRF (gemeinsamer Origin-/Token-Schutz); Widerruf (sofort wirksam).
4. Rechte und Secrets: argon2id m=64 MiB, t=3, p=2; nur genau diese Parameter werden akzeptiert. Das TOTP-Geheimnis liegt im Klartext in der Zustandsdatenbank, weil der Server es zur Prüfung braucht; die Datenbank liegt im verschlüsselten Dienstbereich und ist root-/dienstexklusiv. Passwörter nie in Argumenten, Logs oder Ausgaben.
5. Datenerhalt: Keine Auswirkung auf Backups, Sperren oder Jobzustand. Schema 21 ergänzt nur `console_accounts`; Migration aus 20 verifiziert.
6. Wiederherstellung: Bei Faktorverlust setzt ein Operator mit Shellzugang `console-account-reset`. Der mTLS-Weg mit Zertifikat bleibt als zweiter Zugang.
7. Gegenmaßnahmen und Alternativen: siehe 3. WebAuthn ist sicherer gegen Phishing und folgt später auf denselben Konten.
8. Restrisiken:
   - Ein Konto ohne Faktor hängt allein am Passwort (seit 28. Dezember). Die Drosselung bremst Raten, ein mitgelesenes Passwort nicht.
   - Erstanmeldung vertraut dem Passwortinhaber (wer das Startpasswort kennt, richtet den Faktor ein). Startpasswort deshalb über einen sicheren Kanal übergeben und sofort anmelden. Nach der Einrichtung ist es wertlos, weil die Einrichtung ein neues Passwort verlangt.
   - TOTP ist nicht phishingresistent.
   - Ein Angreifer mit Lesezugriff auf die Zustandsdatenbank kann TOTP-Codes erzeugen; er bräuchte zusätzlich das Passwort.
   - Die Sperre gilt pro Konto, nicht pro Quelladresse: Ein Angreifer kann ein bekanntes Konto wiederholt für fünf Minuten sperren. Der mTLS-Weg bleibt davon unberührt. Eine Drosselung pro Quelladresse ist ein Folgepunkt.
   - Das TOTP-Geheimnis liegt auch in jeder Sicherung des Zustandsverzeichnisses.
   - Ein Code des nächsten Zeitschritts sperrt den aktuellen Code bis zu 30 Sekunden (Wiederholungsschutz), nur ein Komfortnachteil.

Nachbesserungen aus dem Review auf der .68: Das Anmeldeformular verlangt den eigenen `Origin`, damit fremde Seiten kein Fehlversuchsbudget verbrauchen. Der Web-Listener hat ein eigenes Limit von 4 gleichzeitigen Anfragen, damit argon2id-Prüfungen nie die Plätze von Agenten und API belegen.

## Nachweis und Freigabe

- `internal/state`: `TestConsoleAccountPasswordFactorLockoutAndRevocation` (Passwort, Faktor, neues Passwort bei Einrichtung, Startpasswort danach abgelehnt, Sperre, Wiederholung, Widerruf).
- `internal/server`: `TestConsoleAccountLoginNeedsOwnOrigin`, `TestConsoleAccountLoginNeedsFactorAndFreshIdentity` (echter TLS-Web-Listener: ohne Sitzung zur Anmeldung, falsches Passwort und unbekanntes Konto 401, erst Faktor, neue Passwörter müssen übereinstimmen und sich vom Startpasswort unterscheiden, Startpasswort danach 401, CSRF-Schutz, Sitzungsende nach Einrichtung, Code nötig, Codewiederholung abgelehnt, Widerruf wirkt sofort); `TestConsoleAccountsConfigurationIsStrict`.
- `urbackupos-server`: `TestConsoleAccountCommandsKeepPasswordOutOfOutput`.
- Offen: Lauf auf der .68 (`make ci-local`), Browserprobe der neuen Seiten in Deutsch/Englisch und Dark/Light, Laborlauf auf der .173. Keine Produktfreigabe aus diesen Tests.
