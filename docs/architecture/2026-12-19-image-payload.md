# AP19: Produktnutzlast im Appliance-Image (#33, Kriterium 3)

## Kontext und Status

- 19. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus, „mach hier mal weiter“ Richtung Beta). Status: vorläufig entschieden.
- Problem: Das [Testimage](2026-12-05-image-build-test.md) bootet per UEFI, ist gehärtet und hat zwei Slots, enthält aber kein Ur-BackupOS. Es gibt weder eine Server-Unit noch einen Dienstbenutzer; der Server lief bisher nur von Hand auf der Labor-VM .173. Die Beta-Schwelle (Roadmap #30) verlangt ein installierbares Appliance-Image.
- Betroffen: AP19 (#22, #33), REQ-Update-/Installationspfad, SEC-Rechtetrennung (Server unprivilegiert, Root-Helfer getrennt).

## Optionen und Entscheidung

1. **RPM-Pakete je Komponente** (wie `packages.txt` es mit `urbackupos-*` andeutet): sauber für spätere Updates über dnf, braucht aber Spec-Dateien, Paketsignatur und ein eigenes Repository. Für A/B-Slot-Updates (siehe [A/B-Update](2026-12-05-ab-update-rollback.md)) bringt dnf nichts, weil ein Slot als Ganzes ersetzt wird.
2. **Nutzlastverzeichnis mit Manifest** (gewählt): `scripts/appliance_payload.py build` übersetzt die Appliance-Komponenten aus einem sauberen Checkout (linux/amd64, CGO aus, `-trimpath`, VCS-Stempel) und übernimmt die Engines restic und RustFS nur bei exakter Gleichheit mit dem Pin (`deploy/backends/profiles.json`, aktiver RustFS-Pin). `payload.json` ist kanonisch und nennt Quellcommit, Name, Art, SHA-256 und Größe. `build-image.sh` prüft das Verzeichnis mit `appliance_payload.py verify` vor dem Bau und baut es mit `UBOS_IMAGE_PAYLOAD=<verzeichnis>` ein.
3. Fortführung ohne Produkt im Image: blockiert die Beta.

Die Wahl hält die Paketkette für Rocky (Lockdatei, Signaturen) unverändert und ergänzt sie um eine zweite, ebenso digestgebundene Kette für eigene Programme. Ein späterer Wechsel auf RPMs bleibt möglich; das Manifest ist dann die Vorlage.

Im Image:

- Programme unter `/usr/libexec/urbackupos/` (dort erwarten Server und Agentenvorlage Launcher und Engine), Manifest unter `/usr/share/urbackupos/payload.json`.
- Komponenten: `urbackupos-check`, `-firewall`, `-pool`, `-server`, `-source-exec`, `-storage`, `-update`. Zeuge und Release-Werkzeug laufen auf anderen Rechnern und bleiben draußen. Seit dem 28. Dezember 2026 liegt auch `urbackupos-agent` bei: Er läuft nicht auf der Appliance, die Weboberfläche [gibt ihn an die Rechner aus](2026-12-28-agent-download.md).
- Dienstbenutzer `urbackupos` (sysusers.d), private Verzeichnisse per tmpfiles.d: Serverzustand `/srv/ubos/server` (Dienstebereich, überlebt einen Slotwechsel), Spools der Root-Helfer `/var/lib/urbackupos-firewall` und `-pool` (0700, Serverbenutzer, wie `server.go` verlangt).
- `urbackupos-server.service`: läuft als `urbackupos`, `ProtectSystem=strict` mit genau diesen Schreibpfaden, `NoNewPrivileges`, `UMask=0077`. Aktiviert, startet aber nur mit `/srv/ubos/server/server.json` (`ConditionPathExists`), sonst still übersprungen.
- Helfer-Units für Firewall und Pool liegen bei, ihre Pfad-Units bleiben aus (bewusste Aktivierung). Ihr Programmpfad ist jetzt `/usr/libexec/urbackupos/` statt `/usr/local/libexec/urbackupos/`; vorhandene Laborkopien auf der .173 sind davon nicht betroffen.
- Dienstname der Speicher-Engine: Der Pool-Helfer erwartet `rustfs.service`; auf der .173 heißt der Labordienst `ubos-lab-rustfs.service`. Festlegung: Im Produkt heißt die Unit `rustfs.service` (folgt mit dem RustFS-Dienst im Image); das Labor setzt den Namen per Drop-in für `urbackupos-pool.service`, wie es die Unit vorsieht.
- Das Zustandsverzeichnis `/srv/ubos/server` legt der Imagebau direkt auf dem Dienste-Dateisystem an. Zur Bootzeit läuft `systemd-tmpfiles-setup` schon vor dem Einhängen von `/srv/ubos` (der Mount ist `nofail`, darauf wartet `local-fs.target` nicht) und würde das Verzeichnis nur unter dem Mountpunkt anlegen.
- Dritte Bootmarke `UBOS-IMAGE-PAYLOAD` auf der seriellen Konsole: läuft als Dienstbenutzer und meldet Benutzer, SELinux-Typ, Anzahl Programme, `urbackupos-server --version`, Besitz/Modus des Zustandsverzeichnisses, Aktivierung und Bedingungsergebnis der Server-Unit sowie den Zustand der Pfad-Units.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Programme der Appliance (Integrität), künftiger Serverzustand und Schlüssel im Dienstebereich.
2. Vertrauensgrenzen: Bauhost und Checkout (Quelle der Programme), Engine-Dateien von außerhalb des Repos, Image als Ergebnis. Der Server läuft unprivilegiert; Firewall und Pool bleiben getrennte Root-Helfer, die nur über ihre Spools Aufträge bekommen.
3. Angreifer/Fehler: verfälschte oder vertauschte Engine-Datei → Größe/SHA-256 gegen den Pin, sonst Abbruch und keine Datei im Ausgabeverzeichnis. Nachträglich geänderte, fehlende, zusätzliche oder verlinkte Nutzlastdatei → `verify` lehnt ab, bevor das Image entsteht. Uncommittete oder unversionierte Dateien im Checkout → `build` lehnt ab, damit Quellcommit und Programme zusammenpassen. Kompromittierter Bauhost: nicht abgedeckt (gleiche Grenze wie bisher, keine reproduzierbaren Builds belegt).
4. Rechte und Secrets: Die Nutzlast enthält keine Secrets. Der Server bekommt keine Capabilities, kein Root, Schreibrecht nur auf Zustand und die zwei Spools. Konfiguration und Schlüssel entstehen erst bei der Einrichtung im Dienstebereich (folgt).
5. Datenerhalt: Kein Format- oder Schemawechsel. Zustand im Dienstebereich bleibt bei Slotwechsel erhalten.
6. Wiederherstellung: Unverändert; Rettungsbündel und Restore hängen nicht am Image.
7. Gegenmaßnahmen und Alternativen: Digestbindung in beiden Ketten (Rocky-Lockdatei, Nutzlastmanifest). Verworfen: Engines ungeprüft mitkopieren; Server als root laufen lassen.
8. Restrisiken: Die Komponenten werden auf dem Bauhost gebaut, ohne Signatur der Nutzlast; Herkunft hängt am Checkout und an Go-Modulprüfsummen. RustFS-Pin ist ein Debug-Build (rund 530 MB) und laut Pin kein Produktpin. Keine Betriebsfreigabe.

## Nachweis und Freigabe

- `scripts/test_appliance_payload.py` (in `make ci-local`): Bau nur Komponenten und mit Engines, kanonisches und wiederholbares Manifest, Ablehnung bei falschem Engine-Digest, falscher Größe, Symlink, schmutzigem Checkout, vorhandenem Ausgabeverzeichnis; `verify` lehnt zusätzliche, fehlende, geänderte und verlinkte Dateien, nicht kanonisches Manifest, fehlende Komponente, unbekannte Namen und relative Pfade ab.
- Laborlauf auf der .68 (Image mit Nutzlast, qemu/OVMF): siehe unten; der Lauf am finalen Stand steht in #33.
- Offen für Kriterium 3 und die Beta: **Ersteinrichtung** (Serverkonfiguration, Zustand, TLS, Client-CA/Zwischen-CA, erstes Konsolenkonto, Listen-Adresse bei DHCP), RustFS-Dienst und Datenpool im Image, Neustart/Persistenz, SSD-Profil, echte Hardware, Referenzstick.

## Laborlauf

19. Dezember 2026, Bauhost .68 (Rocky 10, Go aus ~/sdk/go), Stand cb38aab:

- `make ci-local` grün (frischer Klon, 6 min 24 s).
- Nutzlast mit beiden Engines (restic `restic-0.19.1-ubos.1`, RustFS `rustfs-1.0.7-ubos.2`, Größe und SHA-256 gleich dem Pin), 9 Dateien, 636 MB, Bau 20 s. `verify` bestätigt; nach Änderung eines Bytes in `urbackupos-check` lehnt `verify` mit „SHA-256 passt nicht“ ab.
- Image aus dem gesperrten Rocky-10.3-Satz (194 Pakete) mit Nutzlast: Bau 37 s, 1,7 GB belegt, Kernel 6.12.0-264.22.1.el10_3.
- qemu/OVMF (q35, ohne Netz, ohne Secure Boot, 90 s): `UBOS-IMAGE-BOOT-OK`, `UBOS-IMAGE-HARDENING selinux=Enforcing rootpw=L nft_input_drop=1 sshd=inactive …` und `UBOS-IMAGE-PAYLOAD user=urbackupos … files=9 server={"component":"urbackupos-server","commit":"cb38aab…","modified":false} … server_unit=enabled/no paths=disabled,disabled`. Kein `[FAILED]`, keine `avc: denied`.
- Befund: `statedir=` war leer, weil `/srv/ubos/server` nur unter dem Mountpunkt entstand (siehe oben). Behoben durch Anlage beim Imagebau; die Marke meldet jetzt zusätzlich den Mountpunkt des Verzeichnisses.
- `ctx=initrc_t` gilt für die Marke selbst (Shell-Skript); der Server-Prozess läuft erst nach der Ersteinrichtung und ist dann gesondert zu prüfen.
- `server_unit=enabled/no` ist gewollt: Ohne `server.json` startet der Server nicht.
