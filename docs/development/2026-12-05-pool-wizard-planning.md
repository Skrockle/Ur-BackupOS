# Pool-Assistent im Web, Teil 1: Erkennen und Planen (nur lesend)

Bezug: #59 (AP14), Web-UI #54. Status: Entwurf, keine Betriebsfreigabe.

## Umfang
`/admin/storage/pool` (nur Administrator, nur mit `"storage_disk_observation": true` in der Serverkonfiguration):
- Liest den Blockgerätebaum mit genau einem festen Kommando (`/usr/bin/lsblk`, ohne Argumente von außen, kein Schreibzugriff).
- Zeigt jede ganze Platte mit Gerät, Seriennummer, Größe und Zustand: frei, alte LUKS-Daten, in Benutzung, Partitionen/Dateisystem (wird nie überschrieben), keine Seriennummer, schreibgeschützt/Wechseldatenträger.
- Auswahl nur frei oder alte-LUKS; genau acht Platten (EC 6+2). `POST /admin/storage/pool/plan` ruft `storageprov.BuildPlan` auf (dieselbe Prüflogik wie `urbackupos-storage plan`) und zeigt Slots s0–s7, Inhalt heute, höchste geschützte Nutzkapazität (6/8 der kleinsten Platte) und den Digest des Plans.
- Es gibt keine Ausführen-Schaltfläche. Der Plan formatiert nichts.

## Nicht enthalten (Teil 2)
Ausführen braucht den getrennten privilegierten Helfer (Entscheidung in `2026-12-04-storage-provisioning.md`): Apply mit Digest, erneuter Beobachtung vor jedem Schreibschritt und ausdrücklicher Bestätigung (bei alten LUKS-Daten mit deren UUID). Bis dahin kann der Browser keine Platte verändern.

## Sicherheit
Neue Lesefläche, keine neue Schreibfläche. Seriennummern und Gerätenamen sind Hostdaten für Administratoren; Form-Eingaben sind auf `serial` (höchstens 32 Werte) begrenzt und werden gegen die beobachtete Liste geprüft, nie als Pfad verwendet. CSRF/Session/Origin wie bei allen Konsolenformularen.
