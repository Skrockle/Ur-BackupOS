# AP19/AP20: A/B-Update und Rollback mit Verwaltungszustand (#73)

5. Dezember 2026, Teilplan. Baut auf Layout-Vorschau (EFI, Slot A, Slot B, Dienste), TUF-Prüfung (`internal/updates`) und Online-Sicherung (`state.Store.Backup`) auf.

## Umfang dieses Schritts

Eine **Slot-Wechsel-Zustandsmaschine** (`internal/slotswitch`) mit festen Schnittstellen. Sie schreibt selbst nichts auf Geräte; Bootloader, Slot-Sync, Auftragsannahme, Zustandssicherung und Abgleich der nativen Punkte sind Schnittstellen. Die echte Bootloader- und Image-Anbindung folgt mit #72 (Image) und ist hier ausdrücklich nicht bewiesen.

## Ablauf

1. `Begin(version, digest)` nimmt eine Dateisperre (flock, Begin und Resume sind gegenseitig ausgeschlossen). Erlaubt nur, wenn Journal leer/fertig ist, **der laufende Slot der bestätigte Standard-Slot ist** und kein Einmal-Start armiert ist. So wird nie der einzige gute Slot überschrieben.
2. Journal `preparing`, Auftragsannahme sperren (`Gate.Close`), laufende Aufträge abwarten (`Drained`).
3. Verwaltungszustand sichern und die Sicherung prüfen, **bevor** ein Schema geändert wird.
4. Inaktiven Slot synchronisieren und gegen den signierten Digest lesen. Journal `synced`.
5. Journal `trying` mit der Boot-ID **vor** `Boot.TryOnce(neu)`, damit ein Absturz dazwischen nicht als „synced“ gelesen wird. Schlägt TryOnce fehl: `ClearTry` und Prüfung, dass nichts armiert ist; dann Abbruch, Abgleich, Öffnen. Bleibt der Zustand unklar (ClearTry oder Pending schlägt fehl), bleibt die Annahme zu und das Journal auf `trying`; Begin meldet den Fehler, das Update kann beim nächsten Neustart trotzdem bestätigt werden, wenn der neue Slot gesund ist. Neustart macht der Aufrufer.
6. `Resume()` bei jedem Dienststart und nach dem Neustart: Bei unveränderter Boot-ID wird nichts entschieden (ist der Einmal-Start nicht armiert, Abbruch mit `ClearTry`). Bei geänderter Boot-ID: läuft der neue Slot und ist gesund (bis zu 3 Versuche im Abstand von 5 s; bei abgebrochenem Kontext wird nichts entschieden), `SetDefault(neu)`, bestätigt. Läuft der neue Slot krank: `ClearTry`, `SetDefault(alt)`, Zustand `rollback`, **Annahme bleibt zu**, bis der alte Slot tatsächlich läuft. Fiel der Start auf den alten Slot zurück, geht es sofort weiter. In beiden Fällen folgt der Zustand `restore`: `StateBackup.Restore` spielt die vor dem Update geprüfte Sicherung zurück (der neue Slot kann das Schema migriert haben), erst danach Abgleich. Schlägt das fehl, bleibt die Annahme zu und `Resume` wiederholt es.
7. In jedem Ende: native Punkte abgleichen, erst danach `Gate.Open`. Schlägt der Abgleich fehl, bleibt die Annahme gesperrt.

Bekannte Grenzen: Vor dem Abgleich nach einem Absturz wird die Annahme geschlossen, aber nicht erneut auf laufende Aufträge gewartet. Ein kranker Slot braucht mit dem Standard mindestens 10 s bis zur Entscheidung; ein Aufrufer mit kürzerer Frist bekommt keinen Rollback, die Annahme bleibt dann sicher zu.

## Wiederaufnahme

Das Journal (0600, atomar ersetzt, fsync, strenge Prüfung inkl. Schritt/Ergebnis-Passung und ohne Nachlauftext) ist die einzige Wahrheit; `Resume()` ist idempotent. Unbekannte oder widersprüchliche Zustände halten die Annahme gesperrt (fail-closed).

## Sicherheitsbewertung

- Nur ein Update gleichzeitig: flock plus Journalzustand.
- Der Digest kommt aus der TUF-geprüften Quelle; kein Slot-Inhalt wird ohne Lesen gegen diesen Digest vertraut.
- Der bestätigte Standard-Slot wird nie überschrieben; Rollback ist nur Bootloader-Umschalten.
- Zurückspielen (`state.RestoreSnapshot`): nimmt die exklusive Zustandssperre (ein laufender Controller verweigert es), prüft die Sicherung schreibgeschützt gegen das erwartete Schema, legt sie als `state.db.restore` ab und tauscht sie per Umbenennen ein. Die ersetzte Datenbank samt WAL/SHM bleibt als `state.db.replaced-<n>` zur Diagnose liegen; ein altes WAL wird nie auf die ältere Datei angewendet. Ein Abbruch zwischen den Umbenennungen wird beim nächsten Aufruf vollendet, dabei werden übrig gebliebene WAL/SHM-Dateien vorher beiseitegelegt und eine bereitgelegte Datei nur übernommen, wenn sie byteweise der übergebenen Sicherung entspricht. `Resume` beendet `restore` und den Abgleich nur auf dem Slot, der zum Ergebnis gehört (alter Slot bei Rollback/Abbruch, neuer bei Bestätigung); sonst bleibt die Annahme zu. Liefert die Sicherung keinen Verweis, wird das Update abgebrochen. Die Annahme ist die ganze Zeit zu, es gehen also nur Änderungen der gescheiterten Versuchsphase verloren.
- Grenzen: kein Beweis mit echtem Bootloader oder Stromausfall (kein VM-Neustart erlaubt). Der Aufrufer muss den Zustandsbesitzer (Server) vor `Restore` gestoppt haben. Nicht bewiesen: das Zurückspielen nach einer echten Schema-Migration des Servers im Labor und die Verdrahtung von `StateBackup` mit `state.Store.Backup`/`RestoreSnapshot` im Update-Helfer.

## Tests

Fake-Schnittstellen mit Fehlerinjektion: Sync-/Verify-/Sicherungs-/TryOnce-Fehler, Startfehler, kranker Slot (Rollback wartet auf Neustart, zweites Begin verweigert), Resume vor dem Neustart, Absturz vor/nach TryOnce, Abgleichfehler, parallele Begin (20 Läufe), strenge Journalprüfung.

## Verdrahtung mit dem Verwaltungszustand (Teil 1, 5. Dezember 2026)

- **Auftragssperre**: `state.CloseIntake/OpenIntake/IntakeClosed` verwalten die private Markerdatei `intake.closed` im Zustandsverzeichnis. Sie braucht die Zustandssperre nicht, kann also von außen gesetzt werden, während der Controller läuft. `ClaimNext*` prüft die Marke **innerhalb der Transaktion** (nach dem Freigeben abgelaufener Leases, damit ein gestorbener Lauf das Abwarten nicht ewig blockiert) und gibt bei geschlossener Marke keinen neuen Lauf aus (`ErrNoJob`), bei unlesbarer Marke ebenfalls `ErrNoJob`, aber mit der Ursache im Fehlertext (ein verirrtes `touch intake.closed` darf Server und Oberfläche nicht beenden); bereits begonnene Läufe laufen weiter. Weil `ActiveExecutions` dieselbe Datenbankverbindung nutzt, zählt es einen Lauf mit, der vor dem Schließen noch beansprucht wurde. Eine Marke, die kein privates reguläres File ist, gilt als geschlossen (fail-closed).
- **Abwarten**: `Store.ActiveExecutions` zählt laufende Ausführungen; `stateglue.Gate.Drained` wartet, bis eine vom Aufrufer gelieferte Zählfunktion 0 meldet oder der Kontext endet.
- **Sicherung**: `stateglue.Snapshots` sichert über `state.Store.Backup` (Controller gestoppt, weil `state.Open` die Sperre braucht), prüft über `state.VerifySnapshot` (schreibgeschützt, liefert die Schemaversion der Sicherung) und spielt über `state.RestoreSnapshot` mit genau dieser Schemaversion zurück. Der Verweis ist ein fester Name `snap-<n>` unterhalb eines festen Verzeichnisses; Pfade aus dem Journal können es nicht verlassen.
- Noch offen: Anbindung des Controllers (Zählfunktion `Active`, Stoppen/Starten des Servers um Backup/Restore), echter Bootloader, Reconciler der nativen Punkte, Laborbeweis.

## Bootloader-Adapter (grubboot)

`internal/slotswitch/grubboot` setzt `slotswitch.Boot` auf GRUB um. Der Adapter ruft nur den festen Befehl `/usr/bin/grub2-editenv <EnvFile> list|set|unset` auf, ohne Shell, mit geprüften Werten (nur `A` oder `B`, `EnvFile` absolut und bereinigt).

- `ubos_default`: Slot, der ohne Einmalstart bootet.
- `ubos_next`: Einmalstart. GRUB verbraucht ihn selbst (`save_env`/`unset` vor dem Kernelstart). Startet der neue Slot nicht, greift beim nächsten Boot wieder `ubos_default`.
- Laufender Slot: genau ein `ubos.slot=A|B` aus `/proc/cmdline`; sonst Fehler.
- Boot-ID aus `/proc/sys/kernel/random/boot_id`.
- `TryOnce`, `ClearTry`, `SetDefault` lesen nach dem Schreiben zurück; ein nicht bestätigter Schreibvorgang ist ein Fehler.

Grenzen: Die grub.cfg mit `load_env`/`save_env` und je einem Menüeintrag pro Slot ist noch nicht im Image. Getestet ist bisher nur mit einer Attrappe für `grub2-editenv`; ein echter qemu-Lauf steht aus.

Härtung nach Prüfung: Fehlt die grubenv, ist das ein Fehler (grub2-editenv würde sie sonst still neu anlegen und eine Datei beschreiben, die GRUB nie liest). Doppelte Schlüssel in der Umgebung und ein `ubos.slot=` in einem Anführungszeichen-Wert der Kommandozeile werden abgelehnt. Für die grub.cfg gilt: Der Einmalstart darf nur booten, wenn `save_env` gelungen ist, sonst droht eine Schleife auf dem kranken Slot. Der echte Runner (mit Zeitgrenze, Ursache des Befehlsfehlers im Log) fehlt noch.

Das Image muss die `grubenv` mitbringen (`grub2-editenv … create`). Restrisiko, nur von root schreibbar: Ein mehrzeiliger Wert kann ein `ubos_next` vortäuschen, wenn kein echtes existiert.

## grub.cfg mit zwei Slots (Image-Skript)

`scripts/image/build-image.sh` schreibt jetzt eine grub.cfg mit zwei Einträgen (`slotA`, `slotB`, je mit `ubos.slot=` auf der Kommandozeile) und legt `EFI/rocky/grubenv` mit `ubos_default=A` an. Beim Start lädt GRUB `ubos_default` und `ubos_next`. Ist ein Einmalstart gesetzt, leert GRUB `ubos_next` per `save_env` und bootet ihn nur, wenn das gelang; sonst startet der Standard-Slot. Unbekannte Werte führen zu Slot A. GRUB schreibt den geleerten Einmalstart als leere Zuweisung; der Adapter liest das als „nichts scharf“. Slot B hat beim Bau ein leeres Dateisystem. Dessen Inhalt und die passende `fstab` kommen erst vom Aktualisierungshelfer. Der Bootnachweis in qemu steht aus.

Nachbesserung nach Prüfung: Ein ungültiger Einmalstart (weder A noch B) ändert den Standard nicht. `set fallback=` führt auf den Standard-Slot, falls der gewählte Eintrag nicht startet. Die Kernelkommandozeile hat `panic=10 rd.emergency=reboot`, damit ein kranker Slot neu startet und GRUB den Standard nimmt. Die Bootmarke gibt den echten `ubos.slot=` aus. Offen für den Aktualisierungshelfer: Die grub.cfg hängt an der Slot-B-UUID des Baus (Helfer darf das Dateisystem nicht neu anlegen oder bitgleich kopieren), und bei unlesbarer grubenv startet immer A.
