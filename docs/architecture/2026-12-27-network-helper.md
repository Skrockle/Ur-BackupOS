# Netzwerkhelfer mit Probezeit

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt. Es ist der Baustein „Netzwerk“ der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-NET-001; SEC-004, SEC-005, SEC-006, SEC-011, SEC-019; `internal/networkprov`, `cmd/urbackupos-network`, `internal/server` (Seite, Adresswächter), Units und Nutzlast des Images. Issues #33 und #54.
- Bisher galt nur DHCP. Eine feste Adresse brauchte eine Shell, die es auf der Appliance nicht gibt.

## Optionen und Entscheidung

1. *Eigene Rückfalluhr im Helfer:* Stirbt der Helfer, bleibt die falsche Adresse. Verworfen.
2. *Server ändert das Netz über D-Bus:* bräuchte eine polkit-Regel und gäbe dem Webdienst Netzrechte. Verworfen.
3. *Kleiner Root-Helfer mit Sicherungspunkt von NetworkManager (gewählt):* NetworkManager nimmt die Änderung selbst zurück, auch ohne Helfer.

Ablauf:

1. Die Seite prüft die Eingaben und legt `request.json` im privaten Spool ab. Laufende Aufträge oder ein laufender Test verhindern das.
2. `urbackupos-network handle` prüft alles erneut: eine physische Schnittstelle, private IPv4-Adresse, Gateway im selben Netz, höchstens drei DNS-Server, Prüfsumme der Angaben.
3. Der Helfer legt den Sicherungspunkt an, schreibt ein neues Profil nach `/run/NetworkManager/system-connections` und aktiviert es. Danach laufen 120 Sekunden.
4. Der Server merkt, dass seine Adresse weg ist, beendet sich und startet mit neuer Adresse und neuem Zertifikat der [Server-CA](2026-12-27-server-ca.md).
5. Bestätigen geht nur, wenn der Server unter der erprobten Adresse läuft. Erst dann schreibt der Helfer `/srv/ubos/system/network.json`.
6. Beim Start legt `urbackupos-network restore` daraus vor NetworkManager das Profil an. Fehlt die Datei oder ist sie beschädigt, gilt DHCP.

Das Profil setzt `may-fail=false`. In qemu meldete NetworkManager die Verbindung sonst als aktiv, bevor die IPv4-Adresse gesetzt war. `autoconnect-retries=0` fragt weiter, wenn DHCP erst nach der Appliance da ist.

## Sicherheitsbewertung

1. **Schutzgüter:** Erreichbarkeit der Appliance und ihrer Agenten. Der Helfer sieht weder Zustand noch Tresor oder Schlüssel (`InaccessiblePaths`).
2. **Vertrauensgrenzen:** Browser, unprivilegierter Server, Root-Helfer, NetworkManager. Der Spool gehört dem Server. Der Helfer folgt dort keinen Links und vertraut nur seinem eigenen Probeneintrag in `/run/urbackupos-network`.
3. **Angreifer und Fehler:** Ein übernommener Server kann ein anderes privates Netz erproben und bestätigen, mehr nicht. Öffentliche Adressen, Zeilenumbrüche und fremde Schnittstellen werden abgelehnt.
4. **Rechte und Secrets:** Der Helfer startet nur `busctl` und `nmcli` mit festen Pfaden. Er verarbeitet keine Secrets.
5. **Datenerhalt:** Er löscht nur eigene, abgelöste Profile in `/run`. Laufende Aufträge verhindern die Änderung.
6. **Wiederherstellung:** Ohne Bestätigung kehrt die alte Einstellung zurück, nach einem Stromausfall gilt die zuletzt bestätigte.
7. **Gegenmaßnahmen:** Probe mit Rückfall, Bestätigung nur über die neue Adresse, gleichbleibende CA mit angezeigtem Fingerabdruck.
8. **Restrisiken:**
   - Wer eine Adresse bestätigt, die sein Browser erreicht, die Agenten aber nicht, trennt die Agenten. Die Seite weist darauf hin.
   - Wer Aktion und Konto nachlesen will, findet sie bisher nur im Journal des Helfers. Ein Eintrag im Auditprotokoll braucht eine Schemaänderung und folgt gemeinsam für alle Systemhelfer.
   - Zurücksetzen ohne Netz geht erst mit dem Notfallmenü.

## Nachweis

Ausgeführt am 2026-12-27 in qemu mit einem Image aus dem gesperrten Paketsatz, NetworkManager und SELinux `Enforcing`. Das Netz von qemu lag in einem eigenen Namensraum; am Netz des Rechners wurde nichts geändert.

| Fall | Ergebnis |
|---|---|
| Start ohne gespeicherte Einstellung | DHCP, Web und Agentenport mit Zertifikat der Server-CA |
| Öffentliche Adresse | abgelehnt, keine Änderung |
| Feste Adresse | nach 16 bis 17 Sekunden an der neuen Adresse, dieselbe CA auf 9300 und 9301 |
| Keine Bestätigung | alte Adresse nach 138 Sekunden wieder da, einschließlich Serverneustart |
| Bestätigung an der neuen Adresse | bleibt nach mehr als 130 Sekunden bestehen |
| Stromausfall nach der Bestätigung | startet mit der festen Adresse |
| Stromausfall in der Probe | startet mit der zuletzt bestätigten Adresse |
| Zurücknehmen | alte Adresse nach 17 Sekunden |
| Zurück auf DHCP, bestätigt | aktiv und gespeichert |
| SELinux | keine Ablehnungen |

Offen:

- Ein echter Agent, der den Wechsel in qemu ohne Eingriff mitmacht. Bisher belegen das die Tests des Agenten mit mehreren Adressen und die geprüfte TLS-Verbindung auf Port 9300.
- Verlust der DHCP-Adresse im Betrieb und ein Lauf auf echter Hardware.

Migration: keine. Ohne `network_spool_dir` in `server.json` erklärt die Seite, dass die Einstellung nicht eingerichtet ist. Backupformat und Datenbankschema ändern sich nicht.
