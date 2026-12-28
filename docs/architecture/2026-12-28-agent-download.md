# Agent für Linux aus der Weboberfläche

## Kontext und Status

- 28. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden; unabhängige Sicherheitsabnahme bleibt Folgegate. Refs #33, #54. REQ-NET-001, SEC-005, SEC-006.
- Problem: „Rechner einrichten“ verlangt `urbackupos-agent prepare` auf dem Rechner, sagt aber nicht, woher das Programm kommt. Der Agent lag weder im [Image](2026-12-19-image-payload.md) noch auf einer Seite der Appliance.

## Optionen und Entscheidung

1. Paket getrennt bei Gitea ablegen: Stand von Agent und Appliance kann auseinanderlaufen. `install` lehnt einen fremden Launcher oder ein fremdes restic dann ab.
2. Fertiges Archiv im Image: belegt restic und Launcher doppelt.
3. **Gewählt:** `urbackupos-agent` kommt in die Nutzlast. Der Server setzt das Archiv beim Herunterladen aus den Programmen in `/usr/libexec/urbackupos` zusammen.

- **Inhalt:** `restic`, `urbackupos-agent`, `urbackupos-source-exec` (0755), Dienstdatei und restic-Lizenz (0644), alles im Besitz von root. Gleiche Programme ergeben immer dieselben Bytes. Unkomprimiert rund 99 MB; dafür muss der Server nichts packen.
- **Seite:** Prozessorart, Größe, SHA-256, Knopf und die Befehle für den Rechner. Fehlt ein Programm, gibt es keinen Knopf.
- **Aktualisieren:** Dasselbe Archiv ersetzt die Programme, danach startet der Dienst neu. `install` hat restic und Launcher geprüft in das Agentenverzeichnis kopiert; der Plan bindet diese Kopien über die Prüfsumme. Sie bleiben unberührt, deshalb ist keine neue Einladung nötig. Getauscht wird so nur der Agent. Neue Kopien von restic und Launcher kommen erst mit einer neuen Einrichtungsdatei.
- **Älterer Agent:** Der Agent nennt im `User-Agent` die Zeit seines Commits. Der Server vergleicht sie mit seiner eigenen und hält sie nur im Speicher. Ein Agent ohne Angabe gilt als älter. Ein nie gesehener Rechner bekommt keine Aussage.
- **Updates:** Ein Update der Appliance bringt die ganze Nutzlast und damit den passenden Agenten mit. Die Rechner aktualisieren sich nicht selbst.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Programme, die auf den Rechnern Daten lesen, und die Schlüssel der Rechner.
2. Vertrauensgrenzen: Browser zu Server mit Sitzung und Administratorrechten wie die Einrichtungsseite. Der Rechner vertraut der Datei, weil der Administrator sie von seiner Appliance holt.
3. Angreifer und Fehler: Wer den Server übernimmt, kann Seite und Prüfsumme gemeinsam fälschen; die Prüfsumme erkennt nur Schäden und Verwechslung auf dem Weg. Bricht der Download ab, ist er kürzer als angekündigt. Links und andere Dateiarten im Programmverzeichnis werden verweigert.
4. Rechte und Secrets: Das Archiv enthält keine Adresse, keinen Namen und keinen Schlüssel dieser Appliance. Die Einrichtungsdatei bleibt getrennt, einmalig und zehn Minuten gültig. Der Server liest nur feste Dateinamen.
5. Datenerhalt: Keine Änderung an Sicherungen, Sperren oder Schema.
6. Wiederherstellung: Unverändert; sie braucht den Agenten nicht.
7. Alternativen: siehe oben. Selbsttätige Aktualisierung der Rechner verworfen: Der Server bekäme damit Programmausführung auf jedem Rechner.
8. Restrisiken: Keine eigene Signatur für das Archiv. Die gemeldete Zeit ist eine Selbstauskunft des angemeldeten Agenten; sie dient nur der Anzeige und entscheidet nichts.

## Nachweis und Freigabe

- `internal/server/agent_package_test.go`: Inhalt, Rechte, Besitz, Prüfsumme gleich Download, getauschtes, fehlendes und verlinktes Programm, älterer Agent. `internal/agentwire/version_test.go`: fremde und beschädigte Angaben.
- Mit den Programmen des Images 9baf49f gebaut und ausgepackt: Dateien bytegleich, `prepare` liefert eine Anfrage.
- In qemu mit dem Image 9baf49f: Ein mit df093e3 eingerichteter Rechner sichert nach dem Tausch nur des Agenten ohne neue Einladung weiter.
- In qemu am 28. Dezember 2026, SELinux an, Testschlüssel in eigenen Testimages. Ausgangspunkt war je ein Gerät mit dem Stand 9baf49f, Pool aus acht Platten und einem Rechner (Rocky 10 in eigener VM, Dienstdatei als Systemdienst):
  - Kleines (172 MB) und volles Update (632 MB) auf 0.9.1 liefen durch. Danach war der Rechner als „Älterer Agent“ markiert und sicherte weiter.
  - Archiv heruntergeladen: SHA-256 gleich der Seite. Mit den angezeigten Befehlen getauscht: Markierung weg, nächste Sicherung abgeschlossen, keine neue Einladung.
  - Neuer Rechner nur mit Archiv, Befehlen und Einrichtungsdatei von der Seite: angebunden, gesichert, wiederhergestellt. Der Dienst startet nach einem Neustart des Rechners von selbst.
- Offen: echte Hardware, andere Distributionen als Rocky 10. Nur Linux auf x86-64. Keine Betriebsfreigabe.
