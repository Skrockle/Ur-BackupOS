# Konfiguration zurückspielen (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden, umgesetzt. Schritt 2 von [Konfiguration sichern und zurückspielen](2026-12-27-config-backup.md); dort stehen Dateiformat und Grundsätze.
- REQ-SELF-001, REQ-SELF-002, REQ-CLIENT-001; SEC-003, SEC-008, SEC-010, SEC-016, SEC-019.
- Problem: Die heruntergeladene Datei ließ sich nur von Hand öffnen. Nach dem Verlust der Systemplatte führte kein Weg in der Oberfläche zu den Datenplatten zurück.

## Optionen und Entscheidung

1. Neustart in einen Wartungsmodus, der die Datei einspielt. Verworfen: ein zweiter Weg für den Systemstart, der selten läuft und deshalb selten geprüft ist.
2. Der Server ersetzt seinen eigenen Stand. Verworfen: Er müsste Plattenschlüssel und Speicherzugang lesen.
3. **Gewählt:** Der Root-Helfer `urbackupos-config` prüft und tauscht. Alles, was den Zustand betrifft, macht der Server als Dienstbenutzer (`urbackupos-server config-restore`).

### Ablauf

| Schritt | Wer | Was |
| --- | --- | --- |
| Hochladen | Server | Nimmt Schlüssel und Datei an, nur mit Sitzung und Formularschutz. Der Schlüssel liegt in `/run/urbackupos-config`, also nur im Arbeitsspeicher |
| Prüfen | Helfer | Liest den Schlüssel und löscht ihn sofort. Entpackt nach `/srv/ubos/restore/incoming`, prüft Manifest, Prüfsummen und feste Dateiliste |
| | Dienstbenutzer | Prüft Zustand, Schema, Zeugen und ob der Tresorschlüssel jede Version öffnet. Hebt ein älteres Schema an |
| Ansehen | Seite | Gerät, Zeitpunkt, Version, letztes Backup, Rechner, Konten, Pool, alte Adresse. Bis hier ändert sich nichts |
| Bestätigen | Administrator | Neuer Code aus der App. Nur ohne laufenden Auftrag und ohne offenen Neustart |
| Tauschen | Helfer | Hält den Server an, verschiebt den bisherigen Stand nach `/srv/ubos/replaced/<Zeit>` und setzt den neuen ein. Nur Umbenennen auf derselben Partition, mit Journal |
| Pläne | Dienstbenutzer | Legt je Plan die Restore-Ordner neu an, beendet offene Wiederherstellungen, schreibt den ersten Auditeintrag |
| Start | Helfer | Startet den Server und wartet, bis die Konsole antwortet. Erst dann gilt der Tausch. Danach öffnet die vorhandene Unit den Pool |

Scheitert etwas vor dem letzten Schritt, kommt der bisherige Stand zurück und der Server startet damit. Nach einem Stromausfall macht das `urbackupos-config-settle.service` beim Start, bevor irgendetwas `/srv/ubos` benutzt.

### Was ersetzt wird

- **Immer:** Zustand, Servereinstellungen, Zertifizierungsstellen, Tresorschlüssel, Pläne, Name und Zeit.
- **Nur ohne eigenen Pool:** Poolbeschreibung, Plattenschlüssel, Speicherzugang, Rettungsbündel. Hat das Gerät schon denselben Pool, bleiben seine Schlüssel; sie können neuer sein als die Datei. Denselben Pool erkennt der Helfer am Zugang des Speicherdienstes. Bei einem anderen Pool lehnt er ab.
- **Nur bei gleicher Adresse:** Firewall. Ihre Regeln nennen Netze, aus denen das Gerät sonst unerreichbar werden könnte.
- **Nie:** Netzwerkeinstellung, Vertrauensanker und Stand der Updates, Systemprotokoll, Datenplatten. Hat das Gerät eine andere Adresse, nennt die Seite die alte. Rechner finden es nur unter ihr wieder.

### Danach

- Rechner bekommen `503` mit `Retry-After`, bis ein Administrator sie freigibt. Einzelne können gesperrt bleiben und werden dabei widerrufen. Kein Auftrag startet vorher. Die Übersicht nennt das als offenen Punkt. Der Vermerk liegt in `/srv/ubos/server/restored.json`; ist er unlesbar, bleibt die Sperre bestehen. Eine Schemaänderung ist nicht nötig.
- Wartende Wiederherstellungen vom alten Gerät erscheinen als „Wird nicht mehr gestartet“.
- Fertige Wiederherstellungen bleiben im Verlauf; der Auftrag sagt, dass die Dateien nicht auf diesem Gerät liegen.
- Ein Plan, der sich nicht übernehmen lässt, bleibt gesperrt und steht auf der Seite. Die anderen laufen.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** alle Schlüssel des Geräts, der bisherige Stand, die Datenplatten.
2. **Vertrauensgrenzen:** Browser → Server → Root-Helfer → Server als Dienstbenutzer. Der Helfer übernimmt keinen Pfad aus Anfrage, Datei oder Journal; er kennt nur eine feste Liste. Bestätigt wird genau die geprüfte Datei (Prüfsumme in einer root-eigenen Datei), höchstens 30 Minuten lang und nur einmal.
3. **Angreifer und Fehler:** age belegt nicht, wer eine Datei erstellt hat. Wer den öffentlichen Teil des Papierschlüssels kennt, kann eine bauen; einspielen kann sie nur ein Administrator mit Papierschlüssel und neuem Code, der Gerät, Zeitpunkt und Konten vorher sieht. Ein übernommener Server könnte die Anfrage fälschen. Er hat Konten und Tresor ohnehin in der Hand, kommt so aber nicht an die Plattenschlüssel.
4. **Rechte und Secrets:** Der Helfer hat fünf zusätzliche Rechte: Eigentümer und Modus setzen, zum Dienstbenutzer wechseln, dessen Programm beenden. Kein Schlüssel in Argumenten, Protokoll, Antwortdatei oder Audit. Nicht bestätigte entpackte Dateien verschwinden beim Verwerfen, bei der nächsten Prüfung und bei jedem Start.
5. **Datenerhalt:** Kein Schritt formatiert, öffnet oder schließt eine Platte. Der bisherige Stand wird verschoben, nicht gelöscht. Automatische Löschläufe gibt es nicht; ein von Hand gestarteter bewertet die Punkte im Repository selbst und kennt deshalb auch solche, die nach der Datei entstanden.
6. **Wiederherstellung:** neue Systemplatte, Datei, Papierschlüssel und Datenplatten genügen.
7. **Rückrollschutz:** Geräte mit externem Zeugen lehnen ab. Ohne Zeugen zeigt der erste Auditeintrag Zeitpunkt und Prüfsumme des Standes. Die Freigabe der Rechner macht den Verlust späterer Sperren sichtbar, sie ersetzt keinen Zeugen.
8. **Restrisiken:**
   - Sicherungen nach dem Erstellen der Datei liegen weiter im Repository, stehen aber nicht in der Liste und lassen sich in der Oberfläche nicht auswählen. Eine neuere [Kopie aus dem Pool](2026-12-27-config-backup.md#automatische-kopien) verkleinert die Lücke.
   - Passwörter, Konten und Sperren gelten wie in der Datei, auch später gelöschte Konten.
   - Zwei Geräte mit demselben Stand dürfen nicht gleichzeitig laufen. Das erkennt das neue Gerät nicht; die Seite sagt es vor dem Bestätigen.
   - Der Papierschlüssel läuft einmal durch Browser und Server.
   - Der bisherige Stand unter `/srv/ubos/replaced` enthält Schlüssel und wird nicht von selbst entfernt.

## Nachweis und Freigabe

- `internal/configbackup/replace_test.go`: Rückweg nach Abbruch an jeder Stelle, auch mit unterbrochenem Rückweg; fremde Pfade im Journal.
- `cmd/urbackupos-config/restore_test.go`: Prüfen, Anwenden, falscher Schlüssel, beschädigte Datei, Link, neuere Version, fremder und gleicher Pool, laufende Aufgabe, Server startet nicht, Stromausfall, Verwerfen.
- `internal/server/config_restored_test.go`: Pläne, Sperre bis zur Freigabe, beschädigter Vermerk, Seite mit Formularschutz, Rollen, laufendem Auftrag und Fehlern.
- Browserproben: `tools/browser-accept.cjs` ohne Befund auf 560 Ansichten; `tools/browser-check.cjs` mit Hochladen, Ansicht, Bestätigen, Verwerfen und Freigabe.
- qemu am 27. Dezember 2026 mit Images aus diesem Stand, acht Datenplatten und einem echten Rechner:
  - Datei eines Geräts aus Hauptstand 40c7049 mit Schema 23, zurückgespielt auf eine nie benutzte Systemplatte mit Schema 24. Vom Bestätigen bis zur Anmeldung mit dem alten Konto unter einer Minute.
  - Falscher Papierschlüssel und falscher Code abgelehnt. Der Rechner blieb bis zur Freigabe gesperrt, sein Zertifikat gilt weiter.
  - Danach ein neues Backup und die Wiederherstellung eines Backups vom alten Gerät, beide abgeschlossen. Die wiederhergestellten Dateien wurden nur vom Server geprüft, nicht zusätzlich von Hand verglichen.
  - LUKS-Kennungen und Kopfbereiche aller acht Platten vorher und nachher gleich.
  - Strom weg eine und drei Sekunden nach dem Bestätigen: Beide Male gilt nach dem Start der Stand davor, die Seite sagt es. Ein neuer Versuch danach gelingt.
  - Keine SELinux-Ablehnung durch die neuen Dienste.
- Nicht geprüft: echte Hardware, sehr große Konfigurationsdateien, Stromausfall in den letzten Sekunden des Vorgangs (nur im Test mit nachgestelltem Abbruch).
