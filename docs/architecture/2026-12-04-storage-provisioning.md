# AP14: Einrichtung und Ersatz der Datenplatten (privilegierte Operationen), Teilplan

4. Dezember 2026, #59 (AP14). REQ-STOR-001–004, REQ-DATA-001; SEC-006/009/011/020/021. Status: Entwurf, vorläufig; keine Betriebs- oder Produktfreigabe. Ergänzt die lesende [Slot-Vorschau](../development/2026-11-24-rustfs-inventory-preview.md) und die manuell belegten Laborabläufe aus [AP36](../development/2026-11-19-ap36-clean-rebuild.md) um einen **im Produkt enthaltenen**, eng begrenzten Schreibweg.

## Ziel

Aus acht ausdrücklich bestimmten Datenplatten (JBOD) ein RustFS-EC:2-Set (6+2) machen: je Platte LUKS2, darauf XFS, eingehängt an festen Pfaden; dazu der geordnete Ersatz einer ausgefallenen Platte mit nachvollziehbarem Heal. Bisher existiert das nur als Laborskripte und manuelle Schritte; das Produkt kann Platten nur lesend beschreiben.

## Entscheidung

- **Eigener schmaler Helfer statt Root im Server.** Der Server bleibt unprivilegiert. Ein getrenntes Programm `urbackupos-storage` (root, per systemd/Socket-Aktivierung, keine Shell, kein Netz) führt ausschließlich die Operationen `observe`, `provision-slot`, `replace-slot` und `mount-pool` aus. Keine frei wählbaren Befehle oder Pfade; Eingabe strikt typisiert (strictjson), Größen- und Zeichenprüfung.
- **Zwei Phasen.** `plan` ist rein lesend und liefert einen Plan samt Digest des beobachteten Zustands (Seriennummer, WWN, Kapazität, Partitions-/Dateisystem-/LUKS-Signaturen, Holder, Mounts). `apply` nimmt nur diesen Digest plus eine ausdrückliche Bestätigung des Bedieners an, beobachtet **vor jedem Schreibschritt erneut** (TOCTOU) und bricht bei jeder Abweichung ab.
- **Löschschutz.** Schreiben nur auf Geräte, die per stabiler Kennung (Seriennummer/WWN, nie `vdX`) benannt sind und die Systemplatte, gemountete, von Holdern benutzte oder partitionierte Geräte nie sein können. Ein Gerät mit vorhandener Signatur (z. B. altes LUKS-Label) wird nur mit einer Bestätigung überschrieben, die dessen beobachtete Signatur (LUKS-UUID) nennt. Kein Wildcard, kein „alle freien Platten“.
- **Schlüssel.** Je Platte ein zufälliger LUKS2-Schlüssel, erzeugt im Helfer, über eine Dateikennung (nie argv/Umgebung/Log) an cryptsetup übergeben und im geschützten Schlüsselpfad (privatefs, Modus 0600) bzw. Vault abgelegt; Weitergabe an die Schlüsselrettung (#65) ist Voraussetzung für jede Freigabe. Header-Backup je Platte.
- **Ablauf je Platte:** LUKS2 formatieren → öffnen (Mapper `ubos-sN`) → `mkfs.xfs` mit Label → Einhängen unter festem Pfad per UUID (nofail-frei: ein fehlender Pfad lässt RustFS **nicht** mit weniger Laufwerken starten) → Sentinel prüfen.
- **Pool.** RustFS startet nur, wenn alle acht Pfade eingehängt und unterschiedlich sind (die Engine-Prüfung auf verschiedene physische Platten bleibt aktiv). Ergebnis wird mit Admin-Status (ein Set, acht von acht online, EC:2) bestätigt; Kapazität zählt nur geschützte Nutzmenge (6/8).
- **Ersatz.** `replace-slot` nimmt den Slot und das neue, leere Gerät, formatiert es wie oben, hängt es ein, löst die Recovery aus und wartet auf Abschluss. Wegen des dokumentierten Pin-Mangels (IAM-Format-Shards werden nicht automatisch geheilt, siehe AP36) prüft der Ablauf Format-/Metadaten-Shards je Slot und meldet fehlende als Befund, statt „geheilt“ zu behaupten. Abschluss gilt erst nach `restic check --read-data` und einem Restore einer Probe, nie nach einem grünen Status allein.
- **Keine Verkleinerung, kein Reshape, kein In-place-Erweitern** (nach v1).

## Sicherheitsbewertung

1. **Schutzgüter:** Nutzdaten (restic-verschlüsselt, EC:2-geschützt), LUKS-Schlüssel, Systemplatte, Steuerzustand.
2. **Vertrauensgrenzen:** Browser/API → Server (unprivilegiert) → Helfer (root, schmal). Der Server kann nur typisierte Operationen anfragen; der Helfer vertraut keiner Eingabe, sondern beobachtet selbst.
3. **Fehler/Angreifer:** Vertauschte Gerätenamen (vdX-Verschiebung nach Neustart, im Labor aufgetreten) → Kennung nur über Seriennummer/WWN. Race zwischen Plan und Apply → erneute Beobachtung. Manipulierter Plan → Digest. Versehentliches Überschreiben echter Daten → Signatur muss mit Bestätigung übereinstimmen. Abbruch mitten im Format → Slot bleibt als „unvollständig“ markiert, Wiederaufnahme nur über neuen Plan; kein halber Slot wird eingehängt. Stromausfall → Journal im Zustand, kein falscher Erfolg (SEC-012).
4. **Rechte/Secrets:** Root nur im Helfer, systemd-Härtung (Capabilities nur `SYS_ADMIN`/`SYS_RAWIO` soweit nötig, ReadWritePaths, kein Netzwerk). Schlüssel nie in argv/Log/Audit-Inhalt.
5. **Datenerhalt:** Ersatz geschieht nur auf Slot und Gerät, die der Bediener benannt hat; gesunde Slots werden nie beschrieben. Vor Ersatz wird der Poolstatus festgehalten (≥6 von 8 online, sonst Abbruch).
6. **Wiederherstellung:** Mit Schlüsselkopie und Header-Backup lässt sich jede Platte außerhalb der Appliance öffnen; Restore aus dem Pool wird nach Ersatz nachgewiesen.
7. **Restrisiken:** virtuelle Platten belegen die Logik, nicht physische Besonderheiten (Alignment realer Platten, SMART, Hot-Plug); die physische Zwei-Platten-Matrix bleibt bis nach vollständiger Software-/VM-Prüfung zurückgestellt. Der Helfer ist ein neuer privilegierter Pfad und braucht eine eigene Sicherheitsprüfung vor jeder Freigabe.

## Nachweisplan (Labor-VM `ur-backupos-dev`, nur Platten `vdisk2`–`vdisk9`, per Seriennummer)

1. Go-Tests mit Attrappe für Beobachtung und Befehle: Abweisung von Systemplatte, gemountetem/benutztem/partitioniertem Gerät, vertauschten Kennungen, abweichendem Digest, falscher Signaturbestätigung; Zustandsmaschine bei Abbruch.
2. Native Läufe auf der VM: Einrichtung aller acht Slots durch das Produkt, Pool online 8/8, Backup + Restore; danach Ersatz eines Slots mit Heal und Restore-Nachweis; Negativfälle (falsches Gerät, Digest-Abweichung).
3. Doku der Nachweise und Grenzen im Issue #59; Kriterium 4 (physische Ausfälle) bleibt offen.

## Erweiterung: Rettungsbündel für die Datenplatten (AP20/#65, erste Stufe)

Die Schlüssel der Datenplatten liegen im Betrieb im Schlüsselordner der Appliance; ohne Rettungsweg wären die Platten beim Verlust der Systemplatte unlesbar. `urbackupos-storage bundle` erzeugt deshalb ein verschlüsseltes Bündel (age X25519, tar, ohne gzip, weil die Header praktisch nicht komprimierbar sind; Datei für Datei gestreamt): je Slot das LUKS-Header-Backup (`cryptsetup luksHeaderBackup`) und die Schlüsseldatei, dazu ein Manifest mit Serien, LUKS-UUIDs, SHA-256 und der cryptsetup-Version. `bundle-verify` entschlüsselt und prüft Dateimenge und Digests; `bundle-extract` schreibt Header und Schlüssel in ein neues 0700-Verzeichnis für den Ersatzhost (`cryptsetup open --header … --key-file …`).

- Der Empfängerschlüssel (age) bleibt offline beim Betreiber; die Appliance kennt nur den öffentlichen Teil. Ohne Identität ist das Bündel wertlos; Header und Schlüssel liegen nie unverschlüsselt außerhalb des privaten Temp-Verzeichnisses (0700, wird entfernt).
- Ausgabe nur in eine neue Datei (0600, exklusiv angelegt); kein Überschreiben. Größen sind begrenzt (Header je Slot ≤ 20 MiB, Gesamtbündel ≤ 256 MiB; ein LUKS2-Header-Backup ist 16 MiB und praktisch nicht komprimierbar, acht Slots ergeben rund 128 MiB).
- Grenzen dieser Stufe: keine Schlüsselrotation/Widerruf und keine Altschlüssel im Bündel (Kriterium 2 von #65), keine Repositoryschlüssel/Identitäten/Konfiguration (diese deckt der vorhandene Vault-Export), keine unabhängige Aufbewahrung des Update-Rootkeys; kein Nachweis auf einem echten Ersatzhost.

## Erweiterung: Schlüsselrotation der Datenplatten (AP20/#65, zweite Stufe)

`urbackupos-storage rotate` ersetzt den Passwort-Keyslot der benannten, offenen und eingehängten Slots im laufenden Betrieb. Ablauf je Slot: aktuellen Schlüssel prüfen und seinen Keyslot ermitteln (`--test-passphrase -v`) → neuen Zufallsschlüssel als `ubos-sN.key.new` (0600, exklusiv) anlegen → `luksAddKey` mit dem alten Schlüssel → neuen Schlüssel testen → alten Schlüssel als `ubos-sN.key.old-<unix>` archivieren (Hardlink; ältere Bündel brauchen ihn) und die neue Datei auf `ubos-sN.key` umbenennen → erst danach `luksKillSlot` für den alten Keyslot. Neue Schlüsseldatei, Archiv und Umbenennung werden samt Ordner per fsync dauerhaft geschrieben, bevor der alte Keyslot entfernt wird (Stromausfall-Fenster geschlossen, Stromausfalltest steht aus). Jeder Fehler stoppt vor dem nächsten zerstörenden Schritt; die Schlüsseldatei enthält immer einen Schlüssel, der die Platte öffnet. Der Pfad der Schlüsseldatei bleibt gleich, crypttab bleibt gültig. Danach muss ein neues Rettungsbündel erzeugt werden (die Ausgabe sagt `bundle_required`).

- **Grenze (wichtig):** Ein LUKS-Container behält seinen Volume-Schlüssel. Ein älteres Bündel (Header-Kopie plus alter Schlüssel) öffnet die Platte nach der Rotation weiterhin, solange diese Kopie existiert. Rotation schützt also vor dem alten Schlüssel am aktuellen Header, nicht vor einem bereits ausgelesenen alten Bündel. Ein echter Widerruf braucht `cryptsetup reencrypt` (neuer Volume-Schlüssel, Laufzeit proportional zur Plattengröße) und bleibt ein eigener Schritt. Alte Bündel sind nach einer Rotation sicher zu vernichten.
- Keine Rotation des Repositoryschlüssels (restic) und der Vault-Identität; diese liegen im bestehenden Vault-Export.
