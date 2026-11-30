# RustFS-Release-Kandidaten in der Labor-VM prüfen

Der [Watcher](../../scripts/engine-pin-watch.py) vergleicht den neuen Hersteller-Tag mit [dem aktiven Entwicklungs-Pin](../../deploy/backends/rustfs-active.conf) und erstellt nur einen Vorschlags-PR. Er startet kein Binary und ändert keinen Pin. Die VM-Prüfung ist bewusst manuell gestartet: Sie braucht die acht vorgesehenen Laborplatten, den exklusiven AP36-Lock und ein geprüftes Binary. Die reguläre CI führt nur die portablen Auswahl- und Evidenztests aus.

## Vorbereitung

- Nutze `ur-backupos-dev` mit den vorhandenen virtuellen LUKS2/XFS-Laufwerken `ap36-lab-0..7`. Der Treiber akzeptiert nur diesen Host als root, einen separaten Mount-Namespace mit privater Mount-Propagation und die erwarteten Laufwerksseriennummern. Er formatiert nichts; er legt nur isolierte Testunterverzeichnisse und temporäre Mounts/Mapper an. Verwende keinen Lauf während eines anderen AP36-Tests. `restic-ubos.1` und der bereits qualifizierte VM-SigV4-Helfer unter `/opt/ubos-lab` sind Voraussetzungen.
- Übertrage [den Treiber](../../scripts/qualify-rustfs-ap36.py), [sein Pin-Modul](../../scripts/rustfs_pin.py), die beteiligten Manifeste und die lokal geprüften Binärdateien in **ein neues, root-eigenes** VM-Verzeichnis unter `/opt/ubos-lab`. Vergleiche die übertragenen Dateien mit den lokalen Prüfsummen und setze die Binary-Modi auf `0700`. Der Treiber prüft Größe und SHA-256 der RustFS-Binaries gegen ihre Manifeste sowie den gepinnten restic-Digest nochmals vor jeder Prüfung.
- Für einen künftigen Herstellerstand ist das `ubos.1`-Manifest die erste Eingabe. Nur wenn dieser Build die Tests nicht besteht, den Patch portieren und den tatsächlich gebauten und geprüften Kandidaten mit eigenem Manifest dokumentieren. Mache einen Testinfrastrukturfehler nicht zum Beleg für eine Engine-Regression.

## Ausführung

Beispiel auf der VM in dem neu angelegten Prüfverzeichnis; Dateinamen der geprüften Hersteller-, Kandidaten- und Vergleichsdateien bewusst getrennt halten:

```bash
DIR="$PWD"
UPSTREAM_MANIFEST="$DIR/rustfs-1.0.7-ubos.1.json"
CANDIDATE_MANIFEST="$DIR/rustfs-1.0.7-ubos.2.json"
BASELINE_MANIFEST="$DIR/rustfs-1.0.5-ubos.2.json"
lab() { unshare --mount --propagation private python3 -u "$DIR/qualify-rustfs-ap36.py" "$@"; }
lab pair --manifest "$UPSTREAM_MANIFEST" --binary "$DIR/rustfs-upstream" --pair 0 1
lab upgrade --manifest "$CANDIDATE_MANIFEST" --binary "$DIR/rustfs-candidate" --baseline-manifest "$BASELINE_MANIFEST" --baseline-binary "$DIR/rustfs-baseline"
lab copied-format --manifest "$CANDIDATE_MANIFEST" --binary "$DIR/rustfs-candidate"
lab full-pool --manifest "$CANDIDATE_MANIFEST" --binary "$DIR/rustfs-candidate"
lab matrix --manifest "$CANDIDATE_MANIFEST" --binary "$DIR/rustfs-candidate"
```

Beim nächsten Release Kandidaten-/Hersteller-Manifeste und Dateien entsprechend wählen und den heute aktiven Pin als Vergleichsbasis verwenden. Besteht der Herstellerbuild die Einzelprobe, verwende ihn auch für Versionswechsel, Matrix und Topologietests vor der Auswahl. `pair` und `matrix` liefern Exit 3, wenn die Heal-/Metadatenabnahme nicht erfüllt ist; ein anderer Fehler ist zunächst separat zu untersuchen. Die Matrix über einen zeitbegrenzten transienten VM-Dienst mit eindeutiger Unit und `RuntimeMaxSec` starten, wenn sie einen SSH-Abbruch überstehen soll. Das Tool legt je Lauf ein neues Verzeichnis `ap36-qualification.*` an und schreibt nach abgeschlossener Prüfung und Aufräumen `verified.json`. Ein Einzelbeleg steht nach jedem abgeschlossenen Paar im Fallverzeichnis. Fehlende Enddatei heißt: Lauf nicht vollständig bestanden. Pro Ersatzposition erfasst der Treiber das Vorhandensein einer nichtleeren regulären Datei am exakten IAM-/Bucket-Metadatenpfad. Er dekodiert oder validiert den Inhalt einzelner Erasure-Shards nicht; der unabhängige restic-Check und Restore bestätigen die Backup-Nutzdaten auf Repository-Ebene.

Die vollständige Matrix lässt sich ohne VM nachprüfen:

```bash
python3 scripts/qualify-rustfs-ap36.py validate-matrix \
  --manifest deploy/backends/rustfs-1.0.7-ubos.2.json \
  --evidence docs/development/evidence/2026-11-30-ap36-rustfs-1.0.7-matrix.json
```

### Wiederholung mit gehärtetem Treiber (2026-11-30)

Ein unabhängiges Review benannte drei Sperrgründe gegen die erste Treiberfassung: Mapper-Cleanup behandelte einen fehlenden `/dev/mapper`-Node als Beweis der Abwesenheit (udev kann dem Kernel nachstehen), SIGTERM während des Server-Teardowns übersprang Escalation und Reaping, und ein auf `release-binary` umetikettiertes Patch-Manifest passierte die Manifestprüfung. Der gehärtete Treiber (Commit `9e8db8a`) prüft den Kernel-Device-Mapper-Zustand, schiebt Unterbrechungen bis nach dem vollständigen Teardown auf und validiert verteilungsspezifische Manifestfelder vollständig. Alle Modi wurden nach der Härtung mit dem committeten Treiber wiederholt: Verweigerung geteilter Mount-Propagation (Exit 1, erwartete Meldung), unveränderter Herstellerbuild bleibt rot (IAM-Format fehlt auf beiden Ersatzpositionen, Exit 3), pair, upgrade (inklusive Rollback), copied-format (Verweigerung `InconsistentDisk`) und full-pool grün, Matrix 28/28 Paare. Belege: [Treiber](evidence/2026-11-30-ap36-rustfs-1.0.7-driver-fixed.json) · [Matrix](evidence/2026-11-30-ap36-rustfs-1.0.7-matrix-fixed.json). Die frühere [Matrix](evidence/2026-11-30-ap36-rustfs-1.0.7-matrix.json) bleibt Nachweis des damaligen Treiberstands.

Vor dem Pinwechsel neben den VM-Nachweisen die Schwachstellenprüfung wiederholen. Selektor, Manifest, README und Prüfbericht mit den Nachweisen im selben PR aktualisieren und CI am exakten Head prüfen. Das Entwicklerprofil und der VM-Nachweis ersetzen weder Kaltstart-/Hardwareabnahme noch den Nachweis für weitere Poolgeometrien. Die schrittweise Verbreiterung desselben Sets bleibt nach v1.
