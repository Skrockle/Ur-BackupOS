# Pool neu aufsetzen über die Konsole (AP14, Teil 2)

Die Seite `/admin/storage/pool` bietet das Neu-Aufsetzen des laufenden Pools an, wenn genau acht bereitgestellte Slots `s0` bis `s7` beobachtet werden (offene LUKS-Platte, Mapper `ubos-sN`, Einhängung unter `pool_mount_root/sN`).

- **Eingabe:** nur Digest und die Bestätigung `POOL LOESCHEN` (Tippen). Der Digest bindet Slot, Seriennummer und LUKS-UUID jedes Mitglieds. Die Seite berechnet ihn aus ihrer eigenen Beobachtung; ändert sich der Pool, wird abgelehnt.
- **Übergabe:** wie bei der Firewall über ein privates Spool-Verzeichnis (`pool_spool_dir`, 0700, Besitzer Serverbenutzer) und eine systemd-Pfadeinheit (`deploy/appliance/systemd/urbackupos-pool.*`). Der Webserver führt keine Plattenbefehle aus.
- **Helfer `urbackupos-pool`:** liest ohne Symlinks, prüft Aktion und Phrase erneut, beobachtet selbst, vergleicht den Digest und ruft `storageprov.Reset`: Dienst anhalten, alle Slots lösen (`Release`), planen (`BuildPlan`, alte LUKS-UUIDs müssen den freigegebenen entsprechen), anlegen (`Apply`), Boot-Dateien (`PersistBoot`), Dienst starten. Bei jedem Fehler Abbruch ohne Neustart des Dienstes; der Status nennt den letzten abgeschlossenen Schritt (`service-stopped`, `released`, `provisioned`, `persisted`, `done`).
- **Nicht enthalten:** neues Rettungsbündel (Status `bundle_required`), Wiederherstellung nach Teilfehlern (neuer Plan nötig), Anlegen auf bisher freien Platten (Plan-Seite, noch ohne Ausführung).
- **Tests:** zustandsbehaftete Attrappe (acht Platten, Befehle ändern den Zustand): Reihenfolge, Systemplatte unberührt, veralteter Digest, fehlendes Mitglied, Abbruch ohne Neustart; Helfer: Phrase, unbekannte Felder, Symlinks; Web: Phrase, Digest, CSRF, unvollständiger Pool.

Hinweis zur Unit: Der Helfer hängt Datenplatten für das ganze System ein und aus. Optionen mit eigenem Mount-Namensraum (`PrivateTmp`, `ProtectHome`, `ProtectSystem`, `ProtectKernelModules`, `ProtectControlGroups`) dürfen in `urbackupos-pool.service` nicht gesetzt werden; auf der Testinstanz kam sonst das Ein- und Aushängen nicht beim System an. Die Pfadeinheit wird nur bewusst aktiviert, weil sonst jeder mit Konsolenzugang per Formular den Pool löschen könnte.

## Rettungsbündel automatisch

Mit den zwei optionalen Zusatzargumenten `recipient-file bundle-dir` (Datei mit dem öffentlichen age-Schlüssel, Zielordner) schreibt der Helfer nach erfolgreichem Aufbau ein Rettungsbündel `ubos-pool-bundle-<zeit>.age` (`CreateBundle`) und meldet `bundle_required: false`. Schlägt das Bündel fehl, ist der Pool trotzdem bereit; der Status nennt den Schritt `done-without-bundle`, der Hinweis „Neues Rettungsbündel erforderlich“ bleibt. Ohne die Argumente bleibt es beim Hinweis. Das Bündel liegt auf derselben Maschine wie die Schlüssel und gehört für den Ernstfall auf ein anderes Gerät.

Geändert am 30. Dezember 2026: Zahl der Plätze und Aufteilung folgen der [gespeicherten Aufteilung](2026-12-30-pool-geometry.md); die Zahlen hier gelten für den Achterpool.
