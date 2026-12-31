# AP19: Reproduzierbares versioniertes Appliance-Bündelmanifest

30. November 2026, Hermes; vorläufig entschieden, Gitea #22/#33. REQ-OPS-001; SEC-018/021. Diese Entscheidung präzisiert die Bündelstufe des Appliance-Images; die zuvor entschiedene [lesende Einzelmedium-Vorschau](2026-11-24-appliance-layout-preflight.md) bleibt unverändert und wird nicht um Installer- oder Schreibrechte erweitert.

Für #33 Kriterium 2 („versionierte Rocky-Pakete und Ur-BackupOS-Komponenten reproduzierbar bündeln“) fehlt eine gemeinsame, versionierte Entwicklungsoberfläche, die festlegt, aus welchen exakten Versionen sich der Slot-Inhalt zusammensetzt. Ohne diesen Vertrag wäre ein späteres Image nicht reproduzierbar erklärbar und ein Installationsowner müsste Versions-, Paket- und Komponentenwahl improvisieren. Die Entscheidung beschreibt bewusst nur das **Bündelmanifest** (lesende, deterministische Komposition), nicht das Herunterladen, Prüfen von Signaturen realer Fremdpakete, Erzeugen von Dateisystemen oder Partitionieren.

- Eingabe ist strenge CLI-JSON (unbekannte Felder abgewiesen, Größenlimit). Sie beschreibt ein Profil (usb/ssd), die Rocky-Release, die Schema-Spanne, das Slot-Nutzlastbudget sowie je Rocky-Paket und Ur-BackupOS-Komponente Name, Version, Architektur (nur Pakete), SHA-256-Digest und Bytegröße. Die Eingabe ist synthetisch; keine Netzwerk-, Repository- oder Gerätezugriffe.
- Jeder Eintrag wird fail-closed geprüft: nicht-leerer Name nach strengem Zeichensatz ohne Pfadbestandteile (kein `/`, kein `..`), Versionszeichen mit begrenztem Zeichensatz, exakt 64 Hexzeichen Digest, positive Bytegröße. Doppelte Namen innerhalb eines Abschnitts werden abgewiesen — ein Name hat genau eine gepinnte Version. Mindestens ein Rocky-Paket und mindestens eine Komponente sind erforderlich; die Schema-Spanne braucht positive Werte mit min ≤ max.
- Die Gesamtnutzlast muss im Slot-Budget (`slot_payload_bytes`) liegen; sie wird wie in der Layoutvorschau vom Nutzer angegeben, nicht aus Medien oder Geräten gelesen. Überschreitung, Nullbudget oder Überlauf werden ohne Ausgabe verweigert.
- Das Ausgabemanifest ist kanonisch: feste Feldreihenfolge, nach Name sortierte Einträge, keine Zeitstempel, Pfade oder Umgebungswerte. Wiederholte Aufrufe mit identischer oder nur umsortierter Eingabe liefern bytegleiche Ausgabe; das ist der Reproduzierbarkeitsnachweis dieser Stufe.
- Das Manifest ist keine Signatur, kein Herkunfts- oder Integritätsnachweis für reale Artefakte und keine Installations- oder Updatefreigabe. Digests in der Eingabe sind Vorgaben, keine Prüfung realer Dateien. Ein späterer Releaseowner braucht echte Signatur-/Digestprüfung der benannten Artefakte, echte Rocky-Paketquellen, Schema-/API-Abgleich und einen eigenen Nachweis; dieses Werkzeug ersetzt sie nicht.
- Keine Migration; der bestehende CLI-Befehlssatz bleibt kompatibel. Kein Schreiben auf Medien, keine Datenplatten-, Schlüssel-, Vault- oder Installationsberührung.

Vertrauensgrenze dieser Stufe ist ausschließlich die JSON-Eingabe aus Operatorhand (SEC-011: untrusted, typ-/größen-/zeichengeprüft, begrenzt). Es gibt keine Secrets, keinen Zustand und keine Lösch- oder Schreibwirkung; Datenerhalt und Restore sind von dieser Stufe unberührt. Restrisiko: ein Bediener könnte das Manifest fälschlich als Artefaktprüfung deuten — die Ausgabe trägt deshalb keine Aussage über reale Dateien, und die Dokumentation trennt Vorgabe von Nachweis. Wesentliche offene Punkte (echte Signaturprüfung, A/B-Updatevertrag #34, physische Qualifikation) bleiben gesondert offen; die Betriebsfreigabe des Installationspfads bleibt gesperrt.

RED/GREEN: funktionaler CLI-Aufruf `appliance-bundle` auf synthetischer Eingabe; bytegleiche Ausgabe bei Wiederholung und bei umsortierter Eingabe. Budgetüberschreitung, fehlender/ungültiger Digest, Nullgröße, doppelter Name, leere Abschnitte, Pfad- oder Versionszeichenverstöße, unpassende Schema-Spanne, unbekanntes Format/Profil werden ohne Ausgabe verweigert. Kein Download, kein Image, kein Gerät Teil dieses Schritts.

## Zusatzstufe Dateiverifikation (30. November 2026, vorläufig entschieden)

Die Stufe `appliance-bundle-verify` erweitert das Manifest um echte Dateinachweise: Eingabe ist dieselbe strenge Komposition plus ein absoluter `files_root`. Das Werkzeug liest ausschließlich aus diesem Verzeichnis (read-only) und prüft, dass es **exakt** die aus validierten Namens-, Versions- und Architekturfeldern abgeleiteten Dateien enthält (`<name>-<version>.<arch>.rpm` für Pakete, `<name>-<version>` für Komponenten): keine fehlende, keine zusätzliche, keine symlinkbelegte und keine Verzeichnis-Einträge. Je Datei werden Größe und SHA-256 (Go-Stdlib, streaming) gegen die Manifestvorgabe geprüft; jede Abweichung wird ohne Ausgabe verweigert.

- `files_root` muss ein existierendes Verzeichnis sein; die Abgeleiteten Dateinamen sind durch die Zeichenprüfung der Manifeststufe traversalfrei. Kein Netzwerk-, Geräte-, Schreib- oder Prozeßzugriff; keine Ausführung von Dateien.
- Die Ausgabe ist das kanonische Manifest plus Verifikationsfelder (`files_root`, `files_verified`, `verified`) — weiterhin ohne Zeitstempel und deterministisch.
- **Keine Signaturprüfung in dieser Stufe:** SHA-256-Gleichheit beweist Integrität gegen die Vorgabe, nicht Herkunft oder Authentizität. Die GPG-Kette echter Rocky-Pakete (gepinnter Key, `repomd.xml.asc`, natives `rpmkeys`) ist ein separater, explizit zu qualifizierender Schritt und bleibt Voraussetzung für jede Releasefreigabe. Auch die verifizierte Stufe ist keine Installations-, Update- oder Produktfreigabe.

## Zusatzstufe Signaturprüfung (4. Dezember 2026, vorläufig entschieden)

Der Befehl `appliance-bundle-signatures` führt zuerst die vollständige Dateiverifikation aus und prüft danach jedes RPM gegen einen **gepinnten** OpenPGP-Schlüssel. Eingabe zusätzlich: `key_file` (absoluter Pfad, reguläre Datei bis 1 MiB) und `key_sha256` (64 Hex). Die Schlüsseldatei wird vor jeder Verwendung gegen diesen Digest geprüft; ein ausgetauschter Schlüssel wird ohne Import abgewiesen.

- Die Prüfung läuft mit dem nativen `/usr/bin/rpmkeys` in einer frischen, temporären RPM-Datenbank (`--dbpath`): Import des gepinnten Schlüssels, dann `--checksig` je Paket. Die System-RPM-Datenbank und das Dateiverzeichnis werden nicht verändert. Kein Netzwerk, keine Shell, leere Umgebung, 60 s Zeitlimit, begrenzte Ausgabe.
- Akzeptiert wird nur die exakte Zeile `<Datei>: digests signatures OK` für genau diese Datei (kein Teilstring, da der Pfad in der Ausgabe steht); `NOT OK`, `NOKEY`, `BAD`, unsignierte Pakete, Import- oder Startfehler führen fail-closed zu einer Ablehnung ohne Ausgabe.
- Komponenten (Ur-BackupOS-Binärdateien) sind keine RPMs und tragen hier keine Signatur; ihre Herkunft bleibt Aufgabe der Release-Signaturkette (#64).
- Die Ausgabe ergänzt `key_sha256`, `signatures_verified`, `signed_verified`.
- Grenzen: Der Pin der Schlüsseldatei ersetzt nicht die Beschaffung des Rocky-Release-Schlüssels über einen vertrauenswürdigen Weg; `repomd.xml.asc` und die Repository-Metadaten werden nicht geprüft. Der Go-Test verwendet eine Attrappe für rpmkeys; der Nachweis mit echtem `rpmkeys` und einem echt signierten Paket läuft getrennt auf dem Laborhost. Keine Installations- oder Updatefreigabe; Kriterium 2 von #72 bleibt offen, bis echte Rocky-Pakete so geprüft gebündelt sind.

## Zusatzstufe Repository-Beschaffung (4. Dezember 2026, vorläufig entschieden)

`scripts/rocky_bundle_fetch.py` beschafft Rocky-Pakete über eine geprüfte Kette: gepinnter OpenPGP-Schlüssel (SHA-256 der Schlüsseldatei) → `repomd.xml.asc` (gpg in frischem Wegwerf-Schlüsselbund; `GOODSIG` und `VALIDSIG` nötig) → `primary.xml.gz` (SHA-256 aus dem signierten repomd) → Pakete (SHA-256 und Größe aus primary). Ausgabe sind `<name>-<version>.<arch>.rpm` in ein leeres Verzeichnis sowie die Bundle-Einträge als JSON, die direkt in die Bündel-Eingabe passen. Erst danach prüft `appliance-bundle-signatures` die RPM-Signaturen selbst.

- Nur https (Loopback-http nur für Tests), Größenlimits, Ausgabe bei jedem Fehler entfernt. Es wird nichts installiert oder ausgeführt.
- Test: lokales Repository mit eigenem Schlüssel (Erfolg, falscher Pin, manipuliertes repomd, fremder Schlüssel, manipuliertes RPM, fehlendes Paket); zusätzlich Lauf gegen das echte Rocky-10-BaseOS-Repository.
- Grenze: Der Pin schützt nur, wenn der Rocky-Schlüssel selbst über einen vertrauenswürdigen Weg bestätigt wurde (Fingerabdruck von rockylinux.org abgleichen). Der Schlüssel `RPM-GPG-KEY-Rocky-10` hatte beim Test den Fingerabdruck FC22 6859 C086 0BF0 DDB9 5B08 5B10 6C73 6FED FC85; die Bestätigung durch Justus steht aus. Die Paketliste und die Rocky-Minor-Version (Repository „10“ liefert aktuell 10.3) legt der Image-Bau fest; Kriterium 2 von #72 bleibt bis zum ersten echten gebündelten Satz offen.

## Zusatzstufe Paketliste und Abhängigkeitsabschluss (5. Dezember 2026, vorläufig entschieden)

`deploy/appliance/packages.txt` legt die Wurzelpakete des Images fest (Systemkern, Bootkette, Verschlüsselung, XFS, SSH, Zeit, Firewall, Netzwerk). `scripts/rocky_bundle_fetch.py --closure` löst daraus die Abhängigkeiten aus dem signierten `primary.xml` auf. Regeln: Provides, Dateien und Paketnamen zählen als Anbieter; `rpmlib(...)` entfällt; `(A if B)` verlangt A, sobald ein Anbieter von B im Satz ist (Fixpunktschleife, B wird nicht erzwungen); `unless`, `else` und `and` sind Fehler; `(A or B)` nimmt einen schon gewählten Anbieter, sonst den ersten verfügbaren; andere Rich-Dependencies und nicht auflösbare Anforderungen sind Fehler (fail-closed). Bei mehreren Anbietern gewinnt der gleichnamige, sonst der nach Name erste; die Auswahl ist deterministisch.

- Rocky-Stand: Repository „10“ lieferte am 5. Dezember 2026 den Stand 10.3 (`el10_3`). Der aufgelöste Satz (188 RPMs, rund 208 MiB, nur BaseOS) liegt als `deploy/appliance/bundle-lock-rocky-10.3.json` im Repository und ist die reproduzierbare Pinliste (Name, Version, SHA-256, Größe). Seit dem 27. Dezember 2026 gehören `smartmontools` und `smartmontools-selinux` 7.4-9.el10 dazu ([Zustand der Platten](2026-12-27-disk-health.md)); die übrigen Fassungen sind unverändert.
- Schlüsselpin: SHA-256 der Datei `RPM-GPG-KEY-Rocky-10` beginnt mit `be8c4f07`; Fingerabdruck wurde am 4. Dezember gegen rockylinux.org abgeglichen.
- Grenzen: Nur BaseOS; Pakete aus AppStream/CRB fehlen noch (Anforderungen daraus wären ein Fehler, nicht still ergänzt). Die Auflösung ist eine Näherung an dnf (keine Modul-/Obsoletes-Logik); ob ein Slot damit tatsächlich bootet, ist nicht bewiesen (kein Image, kein UEFI-Start). Die RPM-Paketsignaturen prüft weiter `urbackupos-check appliance-bundle-signatures`.
- Abnahmeprüfung (Laborhost): Testtransaktion des ganzen Satzes auf leerer RPM-Datenbank, ohne Installation: `rpm --root <leeres Verzeichnis> -i --test --noscripts --notriggers *.rpm`. Sie fand, dass eine erste Fassung `(A if B)` zu Unrecht übersprang (dracut/tpm2-tools, rpm-libs/rpm-plugin-syslog). Bekannte Näherung: Die Versionswahl vergleicht Version-Release ohne Epoch und ohne `~`/`^`, und Versionsbedingungen der Anforderungen werden nicht geprüft; die Testtransaktion fängt solche Fälle bei künftigen Repository-Ständen ab.

Seit dem 31. Dezember 2026 enthält das Image nur noch 171 Pakete; drei Anforderungen bleiben bewusst offen ([Kleinerer Paketsatz](2026-12-31-image-package-set.md)).

## Aktualisierung des Paketsatzes (27. Dezember 2026)

28 der 196 Pakete wurden auf den Stand vom 27. Dezember 2026 gehoben, darunter Kernel 6.12.0-264.29.1, glibc 2.39-147.3, OpenSSL 3.5.10, systemd 257-33.4, sqlite 3.46.1-8 und expat, libxml2, libzstd, glib2, dbus. Laut Änderungslisten der Pakete schließen sie Sicherheitslücken in glibc, dbus, expat, glib2, libxml2, libzstd, sqlite und im Kernel. Name und Zahl der Pakete sind gleich geblieben.

- **Herkunft:** signiertes Paketverzeichnis von Rocky BaseOS mit gepinntem Schlüssel. Zusätzlich hat `appliance-bundle-signatures` die Signatur aller 196 Pakete einzeln bestätigt.
- **Behobener Fehler:** Der Befehl lehnte Großbuchstaben in Paketnamen ab und konnte den echten Satz deshalb wegen `NetworkManager` nie prüfen.
- **Laborprobe:** Testtransaktion des ganzen Satzes auf leerer RPM-Datenbank ohne Fehler.
- **Update in qemu**, nur Testschlüssel, SELinux erzwingend, Ausgang Version 1 mit Kernel -264.22.1, Paket Version 2 mit -264.29.1:

  | Fall | Ergebnis |
  | --- | --- |
  | Update | neuer Kernel im zweiten Slot, Update bestätigt, bleibt nach hartem Ausschalten; danach Backup und Wiederherstellung über einen Testrechner fertig |
  | Startdatei des neuen Kernels zerstört | Kernel-Panik, nach zehn Sekunden Neustart mit altem Kernel, Zustand zurückgespielt, Aufträge frei |
  | Strom weg, während der neue Stand geprüft wird | Neustart mit altem Kernel, Zustand zurückgespielt, Aufträge frei |

  Im Journal keine neuen SELinux-Ablehnungen und keine Kernelfehler.
- **Startprobe des frischen Images in qemu:** bestanden. SELinux erzwingend, Firewall aktiv, kein SSH; danach über die Weboberfläche Pool aus acht Platten, Rechner, Backup und Wiederherstellung mit restic 0.20.0.
- **Nicht geprüft:** echte Hardware, Secure Boot
