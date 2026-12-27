# Dienste ansehen und neu starten

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/hostpower`, `cmd/urbackupos-power`, `internal/server`. Issues #33 und #54.
- Die Appliance hat keine Shell. Hängt ein einzelner Dienst, half bisher nur der Neustart des ganzen Geräts.

## Optionen und Entscheidung

1. *Eigener Root-Helfer für Dienste:* braucht eigenen Übergabeordner, eigene Units und eine zweite Logik zum Auslaufen der Aufträge. Er könnte außerdem gleichzeitig mit dem Neustart-Helfer arbeiten. Verworfen.
2. *D-Bus-Recht (polkit) für den Server:* Das Recht gilt für jeden Weg in den Server, ohne zweite Prüfung. Verworfen.
3. *Den Helfer `urbackupos-power` um drei feste Anfragen erweitern (gewählt):* gleiche Prüfung, gleiche Warteschlange, immer nur ein Neustart zur selben Zeit.

Umfang:

| Dienst auf der Seite | Unit | Neustart |
| --- | --- | --- |
| Verwaltung und Aufträge | `urbackupos-server.service` | ja, nach laufenden Aufträgen |
| Speicher | `rustfs.service` | ja, nach laufenden Aufträgen |
| Platten öffnen | `urbackupos-pool-open.service` | nein, öffnet verschlüsselte Platten und versucht es selbst erneut |
| Uhrzeit | `chronyd.service` | ja, sofort |
| Netzwerk | `NetworkManager.service` | nein, die Netzwerkseite hat dafür eine Probezeit |
| Firewall | `nftables.service` | nein, die Firewallseite lädt die Regeln selbst |

- Den Zustand liest der Server mit `systemctl show`, festen Argumenten und fester Liste. Das braucht kein besonderes Recht.
- Die Anfrage nennt nur `restart-server`, `restart-storage` oder `restart-time`, nie einen Unitnamen. Der Helfer ordnet die Unit selbst zu.
- Der Helfer meldet Erfolg erst, wenn der Dienst danach läuft. Startet er nicht, steht das auf der Seite und im Auditbuch.
- Startet der Server selbst neu, trägt der neue Server das Ergebnis ein. Fehlt nach fünf Minuten eine Antwort, gilt der Neustart als fehlgeschlagen.
- Stoppen und Abschalten gibt es nicht.

## Sicherheitsbewertung

1. **Schutzgüter:** Verfügbarkeit, laufende Sicherungen und Wiederherstellungen.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF und Administratorrecht; Server zu Root-Helfer über das vorhandene private Verzeichnis.
3. **Angreifer und Fehler:** Ein übernommener Server kann drei Dienste neu starten. Das Gerät neu starten konnte er schon vorher. Fremde Units, alte Anfragen und Anfragen aus einem früheren Systemstart lehnt der Helfer ab.
4. **Rechte und Secrets:** Der Helfer bekommt keine neuen Rechte. Die Seite zeigt keine Pfade und keine Meldungen der Dienste.
5. **Datenerhalt:** Vor dem Neustart von Server oder Speicher enden laufende Aufträge. Arbeitet ein anderer Root-Helfer, zum Beispiel am Datenpool, lehnt der Helfer ab.
6. **Wiederherstellung:** Es gelten dieselben Abläufe wie nach einem Absturz des Dienstes.
7. **Gegenmaßnahmen:** Rückfrage, Eintrag vor der Wirkung, erneute Prüfung, Zeitgrenzen, Abbrechen bis zur Übergabe.
8. **Restrisiken:** Kommt der Speicher nach dem Neustart nicht wieder, warten Aufträge, bis er läuft. Kommt der Server nicht wieder, ist die Oberfläche weg; dann bleibt das Notfallmenü am Gerät.

## Nachweis

- Tests: jede der drei Anfragen mit fester Unit, fremde Unit, Dienst startet nicht, Warten auf Aufträge, Abbruch, zweite Anfrage, Neustart des Servers selbst, fehlende Antwort, fremde Rolle, unlesbarer Zustand.
- Browserprobe mit künstlichen Zuständen: 360 bis 1440 px, vier Farben, hell und dunkel.
- qemu: Neustart von Uhrzeit und Speicher nach je 3 s bestätigt, der Verwaltung nach 5 s. Neustart der Verwaltung während eines laufenden Backups von 1,5 GB: Die Seite nannte den Auftrag, er lief zwei Minuten bis zum Ende, danach startete die Verwaltung neu. Backup und Wiederherstellung gingen anschließend. Nicht in qemu geprüft: ein Dienst, der nicht wieder startet.
