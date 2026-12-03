# AP05 / #8: Metadatenrestore eines Linux-Agentenpunkts

Teilplan vom 1. Dezember 2026. Anforderungen: REQ-ARCH-002, REQ-CLIENT-001/002, SEC-006/011/017/018; A04/T04.

## Ziel und Grenzen

Die bestehende native Agentenprobe mit gepinntem Launcher und restic prueft einen tatsaechlich vom Agenten erzeugten Punkt. Restore ohne Quelle am Originalpfad in ein frisches privates Ziel. Zu vergleichen sind Dateiinventar und Inhalt, UID/GID im selben unprivilegierten Profil, POSIX-ACL, Benutzer-xattr, Modi und Zeitstempel regulaerer Dateien, Hardlinkidentitaet, Symlinktext und literale Ausschluesse. Ein hinauszeigender Symlink darf nur als Link und ohne Inhalt seines Ziels erscheinen.

## Umsetzung und Sicherheitspruefung

- Nur `internal/nativelab`: Den vorhandenen Agentenlauf und seine mTLS-/Vault-/Store-Fixture wiederverwenden. Vor Backup ein Sollinventar ueber ausschliesslich synthetische Dateien aufnehmen. Symlinks bei Inventur nicht verfolgen. Die synthetische Quelle anhand ihres festen Fixture-Namens unter der gehaltenen privaten Wurzel entfernen und ihre Abwesenheit vor und nach Restore bestaetigen.
- Exakte Snapshot-ID und `--verify --overwrite never` fuer den CLI-Restore verwenden. Negativkontrolle: Eine im Restoreziel absichtlich entfernte ACL muss der Vergleich erkennen. Ausgeschlossene Dateien und ein synthetisches externes Linkziel duerfen nicht im Restoreinventar vorkommen.
- Unveraenderte Rechte, Secrets, Profile, Betriebsdienste und Abschlusslogik. Ein Abbruch betrifft nur die neu angelegte Fixture. Unprivilegierte UID/GID pruefen keine Wiederherstellung fremder Eigentuemer. Kein Produkt-Restore, keine Aktivierung von `agent_completion` und keine Abnahmeaenderung.
- Auf der Linux/amd64-Labor-VM mit verifizierten Test- und Launcher-Binaerdateien und gepinnter Engine ausfuehren. Lokal Build, Vet, Format, Dokuaudit und Go-Gesamtsuite; Gitea-CI am exakten Head getrennt pruefen.
