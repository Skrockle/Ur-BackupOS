# Benutzer in der Weboberfläche verwalten

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002; SEC-001, SEC-005, SEC-011, SEC-019; `internal/state`, `internal/server`. Issues #33 und #54.
- Bisher ließen sich Konten nur bei angehaltenem Server auf der Kommandozeile anlegen und zurücksetzen. Die Appliance hat keine.

## Optionen und Entscheidung

1. *Root-Helfer wie bei Netz und Neustart:* bringt keinen Schutz, denn der Server besitzt die Konten bereits. Verworfen.
2. *Vorhandene lokale Funktionen aus der Webseite aufrufen:* im Auditbuch stünde `local-admin`, und die Rechteprüfung läge außerhalb des Schreibvorgangs. Verworfen.
3. *Eigener Weg im Zustandsspeicher (gewählt):* `ChangeConsoleAccount` prüft Konto, Rolle und zweiten Faktor im selben Schreibvorgang wie die Änderung.

Regeln:

- Anlegen, Rechte ändern, Zugang zurücksetzen, sperren, entsperren und entfernen verlangen jedes Mal einen neuen Code aus der App, bei einem Konto [ohne zweiten Faktor](2026-12-06-console-accounts.md) das Passwort. Falsche Angaben zählen wie falsche Anmeldungen und sperren nach fünf Versuchen für fünf Minuten.
- Das eigene Konto lässt sich dort nicht ändern. Der handelnde Administrator bleibt also immer übrig. Damit gibt es stets einen letzten Administrator, ohne dass jemand zählen muss.
- Anlegen und Zurücksetzen zeigen ein Einmalpasswort genau einmal. Bei der ersten Anmeldung ersetzt das Konto es durch ein eigenes; den zweiten Faktor bietet die Seite danach an.
- Zurücksetzen, sperren und entfernen beenden offene Sitzungen sofort. Dafür bekommt das Konto eine neue Sitzungskennung. Sonst könnte eine gestohlene Sitzung nach dem Zurücksetzen den neuen zweiten Faktor einrichten.
- Sperren ist umkehrbar, entfernen nicht. Ein entfernter Name bleibt belegt, damit alte Nachweise eindeutig sind.
- Das eigene Passwort ändert jede Rolle selbst, mit bisherigem Passwort und, wenn eingerichtet, Code.
- Zertifikatsidentitäten bleiben unter „Identitäten“. Konten lassen sich dort nicht mehr widerrufen, weil dieser Weg keinen zweiten Faktor verlangt.

Kein neues Schema: „Gesperrt“ nutzt das vorhandene Feld der Anmeldesperre mit einem festen Endwert.

## Sicherheitsbewertung

1. **Schutzgüter:** Zugang zur Verwaltung, Passwörter, zweiter Faktor, Nachweise.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF, Rolle und Code. Kein Root-Helfer beteiligt.
3. **Angreifer und Fehler:** Eine gestohlene Administratorsitzung reicht nicht für Kontoänderungen. Zwei Administratoren können sich nicht gleichzeitig gegenseitig sperren, weil jede Änderung den Handelnden erneut prüft.
4. **Rechte und Secrets:** Gespeichert wird nur der Argon2id-Wert. Das Einmalpasswort steht in genau einer Antwort, nicht im Protokoll und nicht im Auditbuch. Ein Neuladen wiederholt einen benutzten Code und zeigt nichts.
5. **Datenerhalt:** Sicherungen und Aufträge sind nicht betroffen.
6. **Wiederherstellung:** `console-account-reset` bleibt der Weg bei angehaltenem Server und hebt auch eine Sperre auf. Für die Appliance folgt das Notfallmenü mit Papierschlüssel.
7. **Gegenmaßnahmen:** siehe Regeln; Auditeintrag im selben Schreibvorgang.
8. **Restrisiken:** Ein Einmalpasswort läuft nicht von selbst ab, solange sich niemand damit anmeldet. Es gibt nur sechsstellige Codes, keinen Hardwareschlüssel.

## Nachweis

- Tests im Zustandsspeicher: fremde Rolle, benutzter, leerer und falscher Code, Aufrufer ohne Konto, eigenes Konto, gegenseitige Herabstufung, alte Sitzungen nach Zurücksetzen und Sperren, belegter Name, Agentenrolle, unbekannte Quelle, Sperre nach Fehlversuchen, erneutes Öffnen des Zustands.
- Test über die Weboberfläche: anlegen, Einmalpasswort nur einmal, erste Anmeldung, sperren mit sofortigem Sitzungsende, Nachweise ohne Passwort, eigenes Passwort ändern.
- qemu mit dem gebauten Image, im Browser bedient: Bediener angelegt, mit Einmalpasswort angemeldet, zurückgesetzt und gesperrt. Die offene Sitzung endete sofort, die Anmeldung wurde danach abgelehnt, alle drei Änderungen stehen mit dem Handelnden im Auditbuch. Keine SELinux-Ablehnung.
