# AP36: Neuaufbau des virtuellen Testsets

Stand: 19. November 2026 · Gitea #36 · REQ-STOR-001–004, REQ-RESTORE-001/002 · SEC-009/012/020/021.

## Ziel und Schutzgrenze

Auf `ur-backupos-dev` sind ausschließlich die acht 20-GiB-Testdatenträger `vdisk2`–`vdisk9` für den Neuaufbau freigegeben. Die vorhandenen Inhalte dieser Datenträger sind entbehrliche Labordaten. Systemplatte `vdisk1`, Entwicklungs-VM und Unraid-Host sind außerhalb des Formatierumfangs. Die früheren Nachweise bleiben erhalten und werden nicht als Wiederholung auf dem neuen Set gezählt. Keine Änderung eines Produktprofils oder Engine-Pins.

Die Gerätenamen hatten sich beim Neustart verschoben. Vor dem ersten Schreiben und erneut vor jedem Eingriff wurden stabile Virtio-Seriennummer, Kapazität, LUKS-Identität und fehlende Benutzung abgeglichen. Der Mapper wurde anhand seines einzigen Sysfs-Backing-Devices geprüft; kein Vertrauen in einen möglicherweise noch nicht aktualisierten `lsblk`-Elternwert. Neuformatierung bedeutet neue LUKS2-Container mit neuem Schlüsselmaterial und frische XFS-Dateisysteme; kein Nachweis einer vollständigen Bitüberschreibung der virtuellen Datenträger. Der verwendete Laborschlüssel bleibt außerhalb des Repositorys.

## Verifizierter Ausgangspunkt

- Acht unterschiedliche leere XFS-Mounts unter `/mnt/ubos-ap36-clean/s0` bis `s7`, auf acht neu angelegten LUKS2-Containern. Die UUIDs des vorherigen Layouts wurden nicht übernommen. Mounts und Mapper zeigen auf die erwarteten acht Datenträger.
- Fest gepinnte Binärdateien vor Ort per SHA-256 geprüft: RustFS 1.0.5 `316894c467167288384c0a8512deba4b7d5be0adc301670d29c79730c5029198`, restic `0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e`.
- Neues Set auf `127.0.0.1:9112` per TLS mit geprüfter Labor-CA; Admin-Status ein Set, acht von acht online, EC:2. Eigene Buckets `ap36clean-probe` und `ap36clean-restic` und frisches restic-Repository.
- S3 PUT/GET: neue 8-MiB-Probe bytegleich per SHA-256. `restic check --read-data` bestanden. Der frische Baseline-Snapshot `3c0e80ec` restaurierte neun reguläre Dateien byteidentisch in ein neues Ziel; Modus, mtime und Symlinkziel stimmten. Zugriff mit falschem restic-Passwort wurde verweigert.
- IAM-Format-Shard sowie `.metadata.bin` für beide Buckets waren im Ausgangszustand auf jeder der acht Positionen vorhanden. Set-Positionen zusätzlich über `xl.this` und die Übereinstimmung der Set-UUID-Liste geprüft. Damit hat ein später fehlender Shard eine positive Vergleichsbasis.

## Neuformatierung und Wiederherstellung: Paar 0/1

Nach dem Gast-Neustart waren Slot 0 und 1 nicht gemountet; der Start mit nur sechs Pfaden verweigerte den Dienst (`InconsistentDisk`, Exit 1, 0,218 s). Beide Testdatenträger danach anhand der Seriennummer identifiziert, neu als LUKS2/XFS formatiert und die neuen UUIDs geprüft. Auf beiden leeren Ersatzdateisystemen fehlten vor dem Start alle drei erwarteten System-Shards. Mit acht Pfaden war EC:2 nach rund 5,1 s wieder online; weitere rund 2,0 s bis zur beobachteten abgeschlossenen Recovery-Generation. Beide Bucket-Metadaten-Shards waren auf beiden Ersatzpositionen vorhanden. S3-Probe und vier restic-Dateien waren byteidentisch; Dateimodus, mtime und Symlinkziel stimmten. `restic check --read-data` bestand. [Paarbeleg](evidence/2026-11-19-ap36-clean-pair-0-1.json).

**Reproduzierte Abweichung im Pin:** Der IAM-Format-Shard war vor dem Ausfall auf 8/8 Positionen vorhanden, nach der automatischen Recovery fehlte er auf **beiden** Ersatzpositionen. Ein gezielter Admin-Heal des internen Buckets wurde mit HTTP 400 abgewiesen; der rekursive Root-Deep-Heal des Pins meldete `finished`, ließ aber beide Shards unverändert fehlen. Das ist kein vollständiger Metadaten-Heal.

**Getrennter A/B-Labortest:** Ein lokaler Debug-Kandidat auf demselben RustFS-Quellstand ergänzt die Traversierung interner Bucket- und IAM-Objekte beim manuell ausgelösten rekursiven Root-Deep-Heal. Vor und nach Kandidatenstart fehlten dieselben zwei IAM-Shards; erst der zusätzliche Heal stellte beide auf den Ersatzpositionen her. Nach Rückwechsel auf das unveränderte gepinnte Binary waren alle acht Shards weiterhin nachweisbar und `restic check --read-data` war grün. Die API meldete, dass für 29 ältere Objekte kein unabhängiger Payload-Identitätsbeleg verfügbar war. Das Ergebnis belegt die beobachteten Shards und das geprüfte restic-Repository, keine vollständige Zertifizierung interner Objekte. Kein Fix für den automatischen Ersatzpfad, keine Änderung des Engine-Pins und keine Produktfreigabe. [Kandidatenbeleg](evidence/2026-11-19-ap36-candidate-pair-0-1.json).

**Wiederanlaufgrenze:** Der zunächst angestoßene Gast-Reboot um 10:28 Uhr brachte SSH nicht zurück. Nach einem weiteren Start um 11:02 Uhr lauschte `sshd` innerhalb weniger Sekunden; die erhaltenen Logs belegen nicht die Ursache des zuvor ausgebliebenen Wiederanlaufs. Paar 0/1 wurde erst nach bestätigtem Wechsel der Boot-ID fortgesetzt. Weitere RustFS-Kaltstarts ohne Gastneustart werden als eigene Nachweisart erfasst.

## Ergebnis aller 28 virtuellen Plattenpaare

Die [geprüfte Ergebnisliste](evidence/2026-11-19-ap36-clean-28-pairs.jsonl) enthält jedes ungeordnete Paar genau einmal samt Startfehler, Zeitmessungen, neuem LUKS-/XFS-Identitätenpaar je Ersatzslot, Snapshot und Recovery-Task. Paar 0/1 umfasst einen bestätigten Gast-Neustart. Die übrigen 27 Paare umfassen einen RustFS-Kaltstart mit sechs gemounteten Datenträgern, **keinen** weiteren VM-Neustart und **keinen** durch den Hypervisor simulierten Geräteentzug.

- **28/28 Startverweigerungen mit sechs Pfaden:** 27-mal `InconsistentDisk`, für Paar 6/7 `pool topology mismatch`. Kein degradierter Dienst über diese Startvariante.
- **56 Neuformatierungen auf den 28 Paaren:** pro Zyklus zwei neue LUKS2- und XFS-UUIDs, die sechs übrigen Platten blieben unverändert. RustFS 1.0.5 meldete danach 28 abgeschlossene automatische Ersatz-Recoveries. Die beobachtete Zeit ab 8/8-Bereitschaft bis zur Bestätigung lag zwischen 2,018 und 5,088 s (inklusive Abfrageintervall).
- **28/28 erfolgreiche Datenprüfungen:** S3-Probe pro Paar bytegleich, `restic check --read-data` bestanden und alle 112 Snapshot-Dateien byteidentisch restauriert. Dateimodus, mtime und Symlinkziel stimmten in jedem Paar. Beide Bucket-Metadaten-Shards lagen nach dem automatischen Ersatz auf beiden Ersatzpositionen vor.
- **0/28 vollständige IAM-Heals im gepinnten automatischen Pfad:** in jedem Paar fehlte der zuvor überall vorhandene IAM-Format-Shard auf jeweils beiden Ersatzpositionen. **28/28 manuelle Kandidaten-Heals** stellten ihn auf beiden Ersatzpositionen wieder her. Nach jedem Rückwechsel auf den Pin waren die Shards wieder auf 8/8 Positionen vorhanden, und `restic check --read-data` bestand erneut. Die Hinweise des Heals auf nicht unabhängig zertifizierte Objekte gelten weiter.

Der letzte Laufzustand wurde auf der Labor-VM verifiziert: alle acht XFS-Mounts vorhanden, der Loopback-Dienst läuft wieder mit dem unveränderten RustFS-Pin. Die virtuelle Matrix mit manuellem Kandidaten-Heal ist belegt. Eine vollständige automatische Wiederherstellung mit dem Pin, eine 28-Paar-Matrix mit Gast-Neustarts, der physische Test und der separate Stromunterbrechungsnachweis am nativen Jobcommit bleiben offen.

## Nachtrag: weiterer Gast-Kaltstart und erster automatischer Kandidaten-Heal

Paar 0/2 konnte nach manuellem Neustart der Labor-VM und bestätigtem Wechsel der Boot-ID fortgesetzt werden. Der gepinnte RustFS-Stand verweigerte erneut den Sechs-Pfad-Start (`InconsistentDisk`); beide Ersatzplatten wurden neu formatiert und die Daten mit `restic check --read-data`, S3-Prüfsumme und vier byteidentischen Dateien bestätigt. Der alte automatische Pfad ließ beide IAM-Shards fehlen. Der manuelle Test-Build heilte sie. Damit liegen **zwei** verschiedene Paare mit bestätigtem Gast-Neustart vor.

Ein **separater** Versuch für Paar 0/2 auf demselben Testset startete RustFS mit dem automatischen IAM-Test-Build `c82800da1a02c137010ecfe28bcaa2e06b2f4cf4`, ohne die VM erneut zu starten. Beide IAM-Shards fehlten auf den leeren Ersatzplatten und lagen nach der automatischen Recovery auf beiden Positionen vor. Es wurde kein manueller Heal ausgelöst. Die automatische Recovery wurde rund 10,2 s nach 8/8-Bereitschaft bestätigt. S3-Probe, `restic check --read-data` und Restore mit vier byteidentischen Dateien, Modus, Zeitstempel und Symlinkziel bestanden. [Getrennte Rohbelege](evidence/2026-11-19-ap36-pair-0-2-reboot-and-automatic.json). Kein Produkt-Pinwechsel.

## Automatische IAM-Recovery mit dem RustFS-Kandidaten: 28/28

Der separate Debug-Build aus RustFS-Commit `c82800da1a02c137010ecfe28bcaa2e06b2f4cf4` (Binary SHA-256 `b0d323df3ba6593cf25d03b5a232c0ab35ba6799384f044f7b343421da2e1eab`) war auf dem isolierten virtuellen Set in **allen 28 Paaren** erfolgreich. Die [Rohbelege](evidence/2026-11-19-ap36-automatic-iam-28-pairs.jsonl) wurden auf exakte Paarabdeckung, eindeutige Recovery-Tasks und Snapshots, beide neuen LUKS2-/XFS-Identitäten je Paar und unveränderten Kandidaten-Digest geprüft.

- **28/28 automatische Heals, 56/56 überprüfte IAM-Ersatzpositionen.** Auf beiden frisch formatierten Ersatz-Dateisystemen fehlten zunächst die erwarteten System-Shards. Nach Abschluss der automatischen Recovery waren die IAM- und beide Bucket-Metadaten-Shards auf beiden Positionen vorhanden; es wurde kein manueller Heal ausgelöst. 10,165 bis 25,585 s von bestätigter 8/8-Bereitschaft bis zur bestätigten Recovery inklusive Statusabfrage.
- **28/28 Datenprüfungen und 112/112 byteidentisch restaurierte Dateien.** S3-Probe pro Paar per SHA-256 bestätigt; `restic check --read-data`, Restore sowie Modus-, Zeitstempel- und Symlink-Prüfung bestanden. Die Sechs-Pfad-Starts verweigerten den Dienst 27-mal per `InconsistentDisk`, bei Paar 6/7 per `pool topology mismatch`.
- **Abgrenzung:** 28 RustFS-Kaltstarts nach Verfügbarkeit von sechs Pfaden, keine zusätzlichen VM-Neustarts in dieser Kampagne. Automatischer IAM-Heal ist für den Kandidaten bei einem Pool mit einem Erasure-Set belegt, nicht für andere Topologien oder den unveränderten Release-Pin. Der offizielle Pin wurde nicht auf den Kandidaten umgestellt.

Der Matrixdienst beendete sich erfolgreich. Der zunächst von ihm gestartete Rückfallprozess wurde beim Abbau der systemd-Servicegruppe mit beendet; der Pin wurde anschließend außerhalb der Matrix-Servicegruppe gestartet und anhand Binary-Pfad, SHA-256 und Listener geprüft. Diese Korrektur änderte keinen Paarbeleg. Die VM-Neustart-Matrix, der Stromunterbrechungsnachweis am nativen Jobcommit und der physische Test bleiben offen.

## Temporärer Pin `ubos.2`: erster bestätigter Gast-Kaltstart

Der bereits geprüfte Debug-Build wird gemäß [Patchentscheidung](../architecture/2026-11-19-rustfs-ap36-temporary-pin.md) vorübergehend als `rustfs-1.0.5-ubos.2` im isolierten AP36-Labor verwendet. Der unveränderte Upstream-Pin bleibt expliziter Rückfall/Referenz. Der laufende Prozess wurde anhand seines Executable-Digests und des Loopback-Listeners gebunden; vor der neuen Kampagne waren 8/8 Platten online, alle drei geprüften Metadatentypen vollständig, und `restic check --read-data` war erfolgreich.

[Paar 0/3](evidence/2026-11-19-ap36-ubos2-cold-pair-0-3.json): geänderte Gast-Boot-ID, Sechs-Pfad-Start in 0,769 s verweigert (`InconsistentDisk`, Exit 1), zwei neue LUKS2-/XFS-Identitäten. Auf beiden leeren Ersatzpositionen fehlten initial die erwarteten Shards. Automatische Recovery 19,305 s nach bestätigter 8/8-Bereitschaft; IAM- und beide Bucket-Shards anschließend auf allen acht Positionen nachgewiesen. S3-Probe und `restic check --read-data` bestanden, vier Dateien byteidentisch restauriert, Modus, mtime und Symlink-Ziel bestätigt. Kein manueller Heal. Dieser Lauf ist ein Gast-Kaltstart mit `ubos.2`, kein abrupter Stromausfall.

Der lokale opt-in Go-Test `TestNativeSourceOwnerRunnerReceiptCommitRestoreAndRestart` bestand separat mit gepinntem restic (264 Manifesteinträge). Er nutzt einen kontrollierten Runner-Neustart und ein lokales Repository. Er ersetzt keinen Unterbrechungstest vor/nach nativem Jobcommit auf dem EC-Set.

## Vollständige Gast-Kaltstartmatrix mit `ubos.2`

[28 geprüfte Paarbelege](evidence/2026-11-19-ap36-ubos2-cold-28-pairs.jsonl) binden je zwei verschiedene Gast-Boot-IDs, Task, Snapshot, Engine-Digest und die LUKS2-/XFS-Identitäten der Ersatzdatenträger. Die Boot-IDs ergaben in Laufrichtung eine lückenlose Kette bis zur zuletzt beobachteten Gast-Boot-ID. Der erste Steuerlauf brach beim Revalidieren des historischen Einzelbelegs 0/3 ab, weil er dessen damalige Boot-ID mit der aktuellen verglich. Der korrigierte Lauf übernahm die drei vollständigen Belege ohne erneute Formatierung und setzte mit 0/4 fort.

- **28/28 verweigerte Starts mit sechs Pfaden:** 27-mal `InconsistentDisk`, bei 6/7 `pool topology mismatch`.
- **56/56 Ersatzpositionen** mit neuer LUKS2- und neuer XFS-UUID; IAM- und beide Bucket-Shards automatisch auf allen Ersatzpositionen nachgewiesen. 18,284 bis 25,647 s von bestätigter 8/8-Bereitschaft bis zum bestätigten Abschluss der automatischen Recovery. Kein manueller Heal.
- **28/28 S3-Proben und `restic check --read-data` bestanden**, 112/112 reguläre Dateien byteidentisch restauriert; Modi, mtime und Symlink-Ziele bestätigt. Nach Ende des Laufs erneut 8/8 auf EC:2, verifizierte Binärdatei `ubos.2`, vollständige geprüfte Shards und bestandener `restic check --read-data`.

Diese Kampagne deckt alle 28 Paarungen mit geordnetem VM-Neustart ab. Sie ist getrennt von der 28-Paar-Matrix mit ausschließlichen RustFS-Neustarts und ersetzt weder einen abrupten Stromausfall am nativen Jobcommit noch einen physischen Plattenausfall.

## Abnahmegrenzen

Die bisherigen [virtuellen Nachweise](2026-11-17-restore-8disk-matrix.md) behalten ihren eigenen Umfang. Ein vollständiger Heal wird nur mit getrennten Prüfwerten für beide Ersatzpositionen erfasst. `completed`, 8/8 online und ein lesbarer Snapshot allein reichen nicht. Ein VM-Neustart und physisches Abziehen oder Ausfallen einer Platte sind getrennte Ereignisse; erneutes LUKS2-/XFS-Formatieren einer virtuellen Platte ist kein physischer Ausfall. Die Snapshot-Commit-Probe aus dem [älteren Laborlauf](2026-11-14-rustfs-8disk-set.md) ist kein Beleg für den separaten nativen Jobcommit. Die physische Abnahme und die Ende-zu-Ende-Gates #33/#34 werden nicht durch diesen Laboraufbau geschlossen.
