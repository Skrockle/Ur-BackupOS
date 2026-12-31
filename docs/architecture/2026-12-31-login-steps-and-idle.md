# Anmeldung in zwei Schritten und automatisches Abmelden

## Kontext und Status

- 31. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Refs #33, #54.
- Auslöser, Justus: Die Frage nach dem zweiten Faktor soll erst nach dem Passwort kommen, und das automatische Abmelden soll einstellbar oder abschaltbar sein.
- Ergänzt [Konsolenkonten](2026-12-06-console-accounts.md). Betroffen: `internal/access` (Sitzungen), `internal/state` (Anmeldung), `internal/server` (Anmeldeseiten, Benutzer).

## Optionen und Entscheidung

- **Anmeldung:** `/admin/login` fragt nur Benutzername und Passwort. Hat das Konto einen zweiten Faktor, folgt nach richtigem Passwort `/admin/login/code`. Erst der Code öffnet eine Sitzung, mit eigener neuer Kennung.
- **Zwischenschritt:** liegt nur im Arbeitsspeicher des Servers, gilt fünf Minuten und nur für den Browser mit dem zugehörigen `__Host-`Cookie. Er öffnet keine Seite. Nach dem richtigen Code oder fünf falschen ist er verbraucht. Er ist an das Konsolen-Credential gebunden und verfällt damit bei neuem Passwort, neuen Rechten oder Sperre.
- **Zähler:** Falsche Codes zählen in dieselbe Sperre wie falsche Passwörter. Ein richtiges Passwort ohne Code setzt den Zähler nicht zurück. Ist das Konto gesperrt, lautet die Antwort auch bei richtigem Passwort wie bei falschem.
- **Automatisches Abmelden:** System → Benutzer, nur Administratoren, für alle Konten: 5, 15, 30, 60 Minuten, eigene Zahl bis 1440 oder Aus. Vorgabe 30. Die Zeit zählt ab dem letzten Aufruf durch den Benutzer; das selbsttätige Nachladen zählt nicht. Eine Höchstdauer gibt es für Konten nicht mehr.
- **Sofort wirksam:** Die Grenze wird bei jeder Anfrage gegen die aktuelle Einstellung geprüft, auch für offene Sitzungen.
- **Aus:** Eine Sitzung endet dann durch Abmelden, neues Passwort, Änderung am zweiten Faktor, neue Rechte, Sperre oder Neustart des Dienstes. Das Credential in der Datenbank ist weiter auf 24 Stunden begrenzt und wird nur verlängert, solange der Server die Sitzung selbst für gültig hält; ein widerrufenes nie.
- **Viele Browser:** Weiter höchstens vier Sitzungen je Konto. Eine neue ersetzt die am längsten ruhende. Bei Ablehnung könnten vergessene Browser ohne Zeitgrenze das eigene Konto aussperren.
- **Rückweg:** Nach dem Ende einer Sitzung zeigt die Anmeldung „Sitzung beendet“ und führt danach zur vorherigen Seite. Erlaubt sind nur Pfade dieser Konsole unter `/admin/`.
- **Speicherort:** `/srv/ubos/server/session/settings.json`, damit Teil der Konfigurationssicherung. Fehlt die Datei oder ist sie unlesbar, gelten 30 Minuten.
- **Ersteinrichtung:** Der zweite Faktor ist kein Schritt des Assistenten mehr. Die Übersicht bietet ihn nach der Anmeldung an, mit „Später“.
- **Unverändert:** Anmeldung per Zertifikat und Recoverybetrieb behalten 5 Minuten ohne Aktivität und höchstens 30 Minuten. So steht es im [Browservertrag](../development/2026-10-27-access-control.md).

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Zugang zur Verwaltung.
2. Vertrauensgrenzen: Browser zu Web-Listener, unverändert.
3. Angreifer/Fehler: Wer ein Passwort errät, erfährt nun, dass es stimmt, sobald nach dem Code gefragt wird. Das ist bei zwei Schritten unvermeidlich; ohne Code bleibt das Konto zu, und die Sperre gilt über beide Schritte. Fremde Seiten scheitern an der Ursprungsprüfung in beiden Schritten. Ein fremder Rückweg (`//`, `\`, andere Adresse) wird verworfen.
4. Rechte: Die Einstellung verlangt das Verwaltungsrecht und steht als `session-limit` im Auditbuch, bevor sie gilt.
5. Datenerhalt: nicht betroffen.
6. Wiederherstellung: Eine zurückgespielte Konfiguration bringt die Einstellung mit.
7. Gegenmaßnahmen: höchstens 64 Zwischenschritte, in der Tabelle nur Hashwerte der Kennungen.
8. Restrisiken: Mit „Aus“ bleibt ein unbeaufsichtigter Browser angemeldet. Kritische Schritte verlangen weiterhin Code oder Passwort.

## Nachweis und Freigabe

- Tests: Zwischenschritt (Bindung, Ablauf, einmalig, Zähler über beide Schritte, Rückweg), Grenze sofort wirksam, Aus, verdrängte Sitzung, Zertifikat unverändert, Verlängerung nur ohne Widerruf, Rechte und Auditeintrag.
- Browserprobe `tools/browser-login-check.cjs`: Anmeldung, Einstellung, Ende von selbst und Rückweg; 360 und 1440 px, vier Farben, hell und dunkel, axe ohne Befund.
- Offen: Lauf in qemu am Ende des Stapels.
