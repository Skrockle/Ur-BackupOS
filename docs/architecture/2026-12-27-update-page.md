# Seite „Updates“ (#33, #54)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Schritt 5 der Updates über zwei Systemslots.
- REQ-OPS-002, REQ-SELF-001; SEC-018, SEC-019, SEC-023.
- Baut auf [Updatepaket](2026-12-27-update-package.md) und [Update-Helfer](2026-12-27-update-helper.md) auf.
- Solange das Image keine Vertrauenswurzel enthält, endet jede Prüfung mit „Dieses System kennt keinen Schlüssel für Updates“.

## Entscheidung

- **Ablauf:** Datei hochladen → der Helfer prüft → „Vorbereiten“ schreibt den anderen Slot → „Jetzt starten“. Vor dem Neustart werden laufende Aufträge zu Ende geführt, neue starten nicht. Bis dahin lässt sich der Start abbrechen.
- **Hochladen:** Eigener Weg für große Dateien, nur für diese eine Adresse. Das Formular schickt den Formularschutz zuerst; ohne gültige Sitzung wird nichts gespeichert. Es läuft höchstens ein Hochladen. Es endet nach 30 Sekunden Stillstand, nach 25 Minuten oder mit der Sitzung. 512 MiB im Dienstebereich bleiben frei. Die alten Fristen und Größen aller anderen Formulare gelten unverändert.
- **Warten auf Aufträge:** Ein Update benutzt denselben Ablauf wie Neustart und Ausschalten. Es kann also nur eines davon warten.
- **Zweiter Faktor:** „Jetzt starten“ verlangt einen neuen Code. Falsche Codes zählen wie bei der Anmeldung.
- **Während der Probe:** Oberfläche nur lesbar, schreibende Anfragen der Agenten bekommen 503 und werden wiederholt, an den Auditzeugen geht nichts. Alles davon ginge beim Rückfall verloren oder läge danach im Widerspruch zum zurückgespielten Stand. Abmelden und Neustart bleiben möglich; ein Neustart beendet die Probe mit der alten Version.
- **Audit:** Prüfen, vorbereiten, starten, abbrechen und jedes Ergebnis stehen im Auditbuch, mit Version.
- **Nach einem Stromausfall** berichtigt der Helfer beim Start einen stehengebliebenen Stand, damit die Seite nicht ewig wartet.
- **Aufräumen:** Nach Erfolg oder Rückfall löscht der Helfer das Paket.

- **Sichtbar ab dem Klick (Ergänzung 31. Dezember):** „Die Suche läuft“ steht schon in der Antwort auf „Jetzt suchen“; ein zweiter Klick startet nichts Zweites. Die Seite hält sich [selbst aktuell](2026-12-30-live-view-pool-progress.md): Suche, gefundene Version mit Größe und Art des Pakets oder „Keine neuere Version“, Laden mit Prozent und Menge, Prüfen, Vorbereiten, Neustart. Startet das Laden ohne Klick, steht das dabei.
- **Abbrechen:** beendet Suche oder Laden. Fertige Teile bleiben liegen. Das angehaltene Laden beginnt für diese Version erst nach „Weiter herunterladen“ wieder; eine neuere Version hebt das auf. Das Abbrechen steht im Auditbuch.
- **Nach dem Neustart** versucht die Seite weiter, die Appliance zu erreichen, und führt dann zur Anmeldung.

Nicht vorhanden, weil Funktion oder Daten fehlen: verfügbare Version aus dem Netz, Umfang und Änderungsliste, Kanal, automatisches oder zeitgesteuertes Einspielen, „Vorherige Version“ auf Knopfdruck.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Integrität des Systems, Zustandsdatenbank, Auditstand.
2. **Vertrauensgrenzen:** Browser → Server → Helfer. Der Server speichert nur; ob das Paket echt ist und passt, entscheidet allein der Helfer.
3. **Angreifer und Fehler:** Eine fremde Seite scheitert an Herkunft und Formularschutz, bevor ein Byte gespeichert wird. Eine gestohlene Sitzung kann hochladen und vorbereiten, aber ohne zweiten Faktor nicht starten. Ein übernommener Server kann nur echte, neuere Pakete starten. Eine volle Platte verhindern Platzprüfung und Reserve.
4. **Rechte und Secrets:** Der Server bekommt Schreibrecht auf `/srv/ubos/update` und `/var/lib/urbackupos-sysupdate`, sonst nichts. Keine Schlüssel in der Oberfläche.
5. **Datenerhalt:** Hochladen und Vorbereiten ändern nichts am laufenden System. Sicherungen und Repositorys werden nicht berührt.
6. **Wiederherstellung:** Rückfall wie beim Helfer beschrieben; das Ergebnis steht danach auf der Seite.
7. **Verworfen:** Hochladen in Teilen mit eigenem Browserprogramm (mehr Code, gelockerte Inhaltsrichtlinie); eigene Warteschlange neben dem Neustart.
8. **Restrisiken:** Wird eine zu große Datei trotz der Prüfung im Browser geschickt, bricht die Verbindung ab, statt eine Meldung zu zeigen. Ein Zustandswechsel eines Agenten während der Probe verzögert sich um höchstens deren Dauer.

## Nachweise

- Servertests: Reihenfolge der Schritte, fehlender und falscher Formularschutz, falsch aufgebautes und zu großes Hochladen, Warten auf einen laufenden Auftrag, Abbruch, Ablehnung durch den Helfer, zweiter Faktor falsch und doppelt, Sperren während der Probe.
- qemu mit dem Image aus diesem Stand, Testschlüsseln und Bedienung nur über die Oberfläche: Eine fremde und eine beschädigte Datei werden abgelehnt. Das echte Paket (578 MiB) ist nach 8 Sekunden hochgeladen und nach 3 Sekunden geprüft, der andere Slot nach 54 Sekunden geschrieben. Vom Start bis zum bestätigten Update vergehen 74 Sekunden. Eine Änderung während der Probe wird abgelehnt.
- Browserprobe: 360 bis 1440 px, vier Farben, hell und dunkel, WCAG A/AA ohne Befund.
- 31. Dezember: Browserprobe `tools/browser-update-check.cjs` mit künstlicher Quelle und künstlichem Helfer von der Suche bis zur Anmeldung nach dem Neustart, ohne Neuladen; begonnene Eingaben bleiben stehen. Der Lauf in qemu folgt am Ende des Stapels.
- Nicht geprüft: Hochladen über ein langsames Netz, Agenten während der Probe, echte Hardware.
