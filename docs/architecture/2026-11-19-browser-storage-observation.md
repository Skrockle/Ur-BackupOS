# Lesende Speicherbeobachtung im Browser

19. November 2026 · vorläufig entschieden · AP36/#36 · REQ-STOR-002, REQ-UI-001/002/003, SEC-005/008. Umsetzung: AP36-Entwicklung, Betriebsreview offen.

## Entscheidung

Der vorhandene Speicherplaner modelliert Kapazität, beobachtet aber keine laufenden Geräte oder Heal-Nachweise. Anstelle eines live privilegierten RustFS-Aufrufs oder einer zweiten Steuerung liest `/admin/storage` optional eine bereinigte lokale Momentaufnahme. Die vorhandene Browser-Sitzung, aktuelle mTLS-Identität und `storage.manage` bleiben maßgeblich. Keine neue Abhängigkeit, kein Hintergrunddienst und kein Netzwerk zum Backend. Der lesende Pfad ändert keine dauerhaften Daten; die bestehende Sitzungs- und Ablehnungsverbuchung bleibt unverändert.

## Datenvertrag für den lokalen Herausgeber

Optional in der privaten Server-JSON: `"storage_observation_file": "/ABS/private/storage-observation.json"`. Der Pfad muss kanonisch und absolut sein; der direkte Elternordner und die reguläre, nicht verlinkte Datei müssen privat sein und demselben Benutzer wie der Server gehören. Einen eigenen Beobachtungsordner außerhalb des State-, Backend-, Quell- und Workerbereichs verwenden. Die Datei darf bei Serverstart noch fehlen. In demselben privaten Ordner mit Modus 0600 vollständig schreiben (höchstens 8 KiB), dann atomar auf den konfigurierten Namen umbenennen. Ungültige oder nicht lesbare Daten blockieren nur diese Ansicht, nicht den Server. Ohne Konfiguration bleibt die Seite ausdrücklich ohne Beobachtung.

```json
{
  "version": 1,
  "observed_at": "2026-11-19T20:00:00Z",
  "capacity": {"total_bytes": 20000000000, "free_bytes": 12000000000},
  "devices": [
    {"slot": 1, "state": "online", "replacement": true},
    {"slot": 2, "state": "missing", "replacement": false}
  ],
  "heal": {"checked_at": "2026-11-19T19:59:00Z", "result": "incomplete"}
}
```

- UTC-Zeitpunkte als RFC 3339; keine Zukunft, Heal-Prüfzeit nicht nach dem Beobachtungszeitpunkt. Nur tatsächliche Beobachtungszeit verwenden, nicht Dateiänderungszeit oder Kopierzeit. Inventar/Kapazität und Heal altern getrennt nach 15 Minuten; abgelaufene Messwerte/Ergebnisse werden nicht als aktuell ausgegeben.
- `capacity` und `devices` sind optional. Kapazität meint tatsächlich beobachtete nutzbare Gesamt-/Freikapazität derselben Basis, nicht Brutto-Plattensummen oder Planmodell. Geräte sind ausschließlich numerische stabile Setpositionen 1–25, je einmal. `state`: `online`, `missing`, `unknown`. `replacement` ist eine ausdrücklich beobachtete Ersatzposition, unabhängig von Erreichbarkeit. Nicht beobachtete Positionen nicht als online oder fehlend ergänzen.
- `heal` ist optional. `result`: `verified` oder `incomplete`, nur aus einer unabhängigen Prüfung desselben betrachteten Sets und der betreffenden Ersatzpositionen, einschließlich Objekt- und nötiger Systemmetadaten-Shards. Bei geänderter Set-/Ersatz-Identität vorherigen Heal-Nachweis weglassen. Fehlende Prüfung, 8/8, Engine-„completed“ oder Restore allein sind kein positives Heal-Ergebnis. „Verifiziert“ beschreibt ausschließlich die genannte Prüfung zum Zeitstempel; kein Backup-/Restore-/Betriebsnachweis. Die Seite erhebt oder verifiziert keine Belege selbst.

## Sicherheitsprüfung und Rückfall

Die einzige neue Eingabe steht dem vertrauenswürdigen lokalen Herausgeber offen, nie dem Browser, Agenten oder Backendtransport. PrivateFS begrenzt Dateigröße, prüft Eigentümer, Rechte und Link-/Dateityp; die Schemaprüfung begrenzt Werte und weist fremde Felder zurück. Keine Rohtexte, Gerätepfade, Serialnummern, Zugangsdaten oder Rohfehler anzeigen. Ein kompromittierter Serverbenutzer oder Herausgeber kann Beobachtungen fälschen; die Anzeige hat darum keinerlei Entscheidungsautorität. Fehler, Abbruch, Platzmangel oder unterbrochene Veröffentlichung ergeben höchstens den letzten zeitlich begrenzten Stand oder „nicht verfügbar“. Keine Heal-, Mount-, Formatier-, Lösch-, Restore-, Job- oder Hostaktionen, kein Einfluss auf Sperren/Retention/Schlüssel. Keine Schema-/Backupformatmigration; optionales Feld beim Rückfall weglassen. Native Betriebsbelege und Veröffentlichung bleiben separat.

## Nachweisplan

Synthetisches lokales mTLS: Admin-GET mit und ohne Datei, direkte Rollen-/Sitzungsgrenzen, POST-Abweisung, manipulierte/abgelaufene und nicht private Daten, Geräte online bei unabhängig unvollständigem Heal. Bestehende Playwright-Probe für Sprach-/Themewechsel und responsive Darstellung. Kein Zugriff auf den Labordienst oder reale Geräte.

## Version 3: Pool-Block (RustFS-Dashboard)

Version 3 erlaubt zusätzlich `pool`: `engine`, `version` (Beschriftungen wie `model`), `ready`, `read_quorum`, `write_quorum`, `missing_drives`, `unavailable_drives` und `sets` (höchstens 4; je Set mindestens 2 beobachtete Slots, jeder Slot in genau einem Set, optional `parity` 1 bis halbe Setgröße). Die Werte stammen aus dem, was der Speicher ohne Zugangsdaten meldet (Gesundheits-Endpunkte, `format.json` der Mounts). Die Oberfläche hält keine Zugangsdaten des Speichersystems. Fehlende Werte erscheinen als „Unbekannt“. Parität gilt nur als bestätigt, wenn `parity` gesetzt ist; ohne sie wird keine nutzbare Kapazität berechnet. Objekt-/Bucketzahlen, Durchsatz und Heal brauchen die Admin-API und sind nicht Teil dieser Version.

## Plattenzustand des Pools (27. Dezember 2026)

Die Speicherseite und die Übersicht zeigen, wie viele der acht Poolplatten in Benutzung sind (#33, #54). Quelle ist `storageprov.ObservePoolHealth`: ein lesender `lsblk`-Aufruf und die öffentliche Platzliste. Eingeschaltet ist die Anzeige nur mit `storage_disk_observation` und `pool_mount_root`.

- Zustände: vollständig, eine Platte fehlt, keine Reserve, gestoppt, nicht bekannt. Nicht bekannt ist neutral und gilt nie als in Ordnung.
- Die Platzliste liegt unter `/run/urbackupos-pool/slots.json`. Der Pfad steht einmal in `browser_pool_health.go`. Solange niemand die Liste schreibt, zählt der Server nur eingehängte Plätze und nennt keine Platte. Ist kein Platz eingehängt, bleibt der Zustand nicht bekannt.
- Eine hängende Platte kann `lsblk` dauerhaft blockieren, auch nach dem Abbruch des Prozesses. Deshalb läuft höchstens eine Abfrage im Hintergrund, eine Seite wartet höchstens zwei Sekunden. Eine Antwort wird zehn Sekunden wiederverwendet und gilt längstens zwei Minuten, danach ist der Zustand nicht bekannt.

Sicherheitsprüfung: Die Abfrage braucht keine Rootrechte, nimmt nichts aus dem Browser an und ändert nichts. Seriennummern sieht nur, wer die Speicherseite öffnen darf. Eine von Gruppe oder anderen beschreibbare oder fehlerhafte Platzliste ergibt „nicht bekannt“. Die Anzeige gibt keinen Start, kein Heal und keine Wiederherstellung frei. Rückweg: `storage_disk_observation` weglassen. Offen: Erprobung mit echtem Pool, sobald der Poolstart die Liste schreibt.
