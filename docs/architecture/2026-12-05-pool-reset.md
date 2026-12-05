# Pool neu aufsetzen über die Konsole (AP14, Teil 2)

Die Seite `/admin/storage/pool` bietet das Neu-Aufsetzen des laufenden Pools an, wenn genau acht bereitgestellte Slots `s0` bis `s7` beobachtet werden (offene LUKS-Platte, Mapper `ubos-sN`, Einhängung unter `pool_mount_root/sN`).

- **Eingabe:** nur Digest und die Bestätigung `POOL LOESCHEN` (Tippen). Der Digest bindet Slot, Seriennummer und LUKS-UUID jedes Mitglieds. Die Seite berechnet ihn aus ihrer eigenen Beobachtung; ändert sich der Pool, wird abgelehnt.
- **Übergabe:** wie bei der Firewall über ein privates Spool-Verzeichnis (`pool_spool_dir`, 0700, Besitzer Serverbenutzer) und eine systemd-Pfadeinheit (`deploy/appliance/systemd/urbackupos-pool.*`). Der Webserver führt keine Plattenbefehle aus.
- **Helfer `urbackupos-pool`:** liest ohne Symlinks, prüft Aktion und Phrase erneut, beobachtet selbst, vergleicht den Digest und ruft `storageprov.Reset`: Dienst anhalten, alle Slots lösen (`Release`), planen (`BuildPlan`, alte LUKS-UUIDs müssen den freigegebenen entsprechen), anlegen (`Apply`), Boot-Dateien (`PersistBoot`), Dienst starten. Bei jedem Fehler Abbruch ohne Neustart des Dienstes; der Status nennt den letzten abgeschlossenen Schritt (`service-stopped`, `released`, `provisioned`, `persisted`, `done`).
- **Nicht enthalten:** neues Rettungsbündel (Status `bundle_required`), Wiederherstellung nach Teilfehlern (neuer Plan nötig), Anlegen auf bisher freien Platten (Plan-Seite, noch ohne Ausführung).
- **Tests:** zustandsbehaftete Attrappe (acht Platten, Befehle ändern den Zustand): Reihenfolge, Systemplatte unberührt, veralteter Digest, fehlendes Mitglied, Abbruch ohne Neustart; Helfer: Phrase, unbekannte Felder, Symlinks; Web: Phrase, Digest, CSRF, unvollständiger Pool.
