# Passwort vergessen: Code per Mail (#33, #54)

## Kontext und Status

- 28. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: angenommen. Justus wollte die Wiederherstellungs-Mail freiwillig („mach bitte TFA und recocery email erstmal optional“).
- Problem: Ein vergessenes Passwort lässt sich nur durch einen anderen Administrator oder am [Notfallmenü](2026-12-27-emergency-console.md) mit dem Papierschlüssel ersetzen. Ein Gerät ohne Bildschirm und mit nur einem Administrator braucht einen weiteren Weg.
- Betroffen: REQ-OPS-002; SEC-001, SEC-005, SEC-008. Ergänzt [Konsolenkonten](2026-12-06-console-accounts.md) und [Benachrichtigungen](2026-12-27-notifications.md). Zustandsschema 27 (`console_recovery`).

## Optionen und Entscheidung

1. Weiter nur Notfallmenü und zweiter Administrator: kein neuer Angriffsweg, hilft aber ohne Bildschirm nicht. Bleibt daneben bestehen.
2. Link in der Mail: bequemer, gewöhnt aber an Links in Mails, und Mailfilter rufen Links von selbst auf. Verworfen.
3. **Achtstelliger Code in der Mail** (gewählt). Er ersetzt das Passwort, nie den zweiten Faktor.

Ablauf:

- Im eigenen Konto trägt man eine Adresse ein, mit App-Code oder Passwort als Nachweis. Sie gilt erst, wenn der dorthin geschickte Code eingegeben ist. Bis dahin bleibt die alte Adresse in Kraft.
- Die Anmeldeseite zeigt „Passwort vergessen?“, sobald unter Benachrichtigungen ein Mailserver eingetragen ist. Benutzername eingeben, Code aus der Mail, neues Passwort, bei eingerichtetem zweiten Faktor zusätzlich der App-Code.
- Danach sind alle Sitzungen des Kontos beendet, eine Sperre nach Fehlversuchen ist aufgehoben. Ein von einem Administrator gesperrtes Konto bleibt gesperrt.
- Setzt ein Administrator oder das Notfallmenü ein Konto zurück, verschwindet auch dessen Mailadresse.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Verwaltungszugang und damit alle Sicherungen. Die Mailadressen selbst sind persönliche Daten; sie liegen im Zustand und in dessen Sicherungen.
2. **Vertrauensgrenzen:** Mailserver und Postfach lesen den Code mit. Der Weg ist ohne Anmeldung erreichbar, aber nur aus privaten Netzen und dem eigenen Subnetz.
3. **Angreifer und Fehler:**
   - Raten: fünf Versuche je Code, 15 Minuten gültig, höchstens drei Codes je Konto und Stunde. Das sind höchstens 15 Versuche je Stunde auf 100 Millionen Möglichkeiten.
   - Konten ausforschen: gleiche Antwort für bekannte und unbekannte Namen, Versand im Hintergrund. Eine Oberfläche, die nie sagt, ob etwas gesendet wurde, ist der Preis dafür.
   - Fremde Seite im Browser: gleicher `Origin` und eigener Host sind Pflicht, wie bei der Anmeldung.
   - Offene Sitzung: Adresse ändern oder entfernen verlangt den Nachweis erneut.
   - Übernommenes Konto: Eine hinterlassene Adresse überlebt das Zurücksetzen durch einen Administrator nicht.
   - Während eines Updates auf Probe ist der Weg zu, weil der Zustand zurückgespielt werden könnte.
4. **Rechte und Secrets:** Der Zustand hält nur einen Hash des Codes. Bei acht Ziffern schützt der Hash nicht gegen jemanden, der den Zustand liest; der braucht den Code aber auch nicht mehr. Der Code steht nicht in Audit oder Journal. Audit: Adresse bestätigt, entfernt, Code angefordert, Passwort zurückgesetzt.
5. **Datenerhalt:** keine Backupdaten betroffen.
6. **Wiederherstellung:** Fällt der Mailserver aus, bleiben Notfallmenü und zweiter Administrator.
7. **Alternativen:** siehe oben. Sicherheitsfragen und SMS verworfen.
8. **Restrisiken:**
   - **Ohne zweiten Faktor genügen Zugriff auf das Postfach und auf das Heimnetz für die Verwaltung.** Der Weg ist deshalb freiwillig.
   - Jemand im Heimnetz kann bis zu drei unerwünschte Mails je Stunde und Konto auslösen und damit auch einen gerade verschickten Code entwerten.

## Nachweis und Freigabe

- `internal/state/account_recovery_test.go`: Nachweis für die Adresse, unbestätigte Adresse, vertauschte Codes, zweiter Faktor, Ablauf, Zahl der Versuche und Codes, Sperren, Zurücksetzen durch einen Administrator, Ende der Sitzungen.
- `internal/server/browser_recovery_mail_test.go`: kein Angebot ohne Mailserver, gleiche Antwort für bekannte und unbekannte Namen, kein Link in der Mail, ganzer Ablauf mit örtlichem Mailempfänger.
- Migration von Schema 26 und allen älteren Ständen, ältere Rettungsbündel.
- Browser gegen den echten Server mit örtlichem Mailempfänger: Adresse eintragen, Code anfordern, Passwort setzen, neu anmelden. 360, 768 und 1440 px, vier Farben, hell und dunkel, keine Meldung der Barrierefreiheitsprüfung.
- qemu mit SELinux und Testempfänger, 28. Dezember: Zustand per Update auf Schema 27 angehoben. Ohne Mailserver kein Angebot. Adresse bestätigt, ohne App-Code abgelehnt, mit App-Code geändert, alte Sitzung beendet, Schritte im Audit.
