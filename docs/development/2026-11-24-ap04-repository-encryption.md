# AP04: Verschlüsselung ohne Kompression am nativen Repository geprüft

24. November 2026, Gitea #7. Ergänzt die [REST-Transfermessung](2026-11-24-ap04-rest-transfer-measurement.md) um eine separat wiederholbare Prüfung der gespeicherten Bytes. Kein Produkt-Schlüsselmanagement- oder S3-Nachweis.

Drei vollständige Durchläufe auf `ur-backupos-dev` als UID 1000. Gepinnter Engine-Build und Go-Testbinary vor Ausführung am Ziel geprüft. Ein privates Repository v2 pro Lauf speicherte 520.960 synthetische Quellbytes bei ausdrücklich ausgeschalteter Kompression. Der unkomprimierte Quellmarker war im Original 64-mal vorhanden, in keinem Repositoryfile auffindbar. Die zwei Packs belegten logisch 523.401, 523.405 bzw. 523.402 Byte: keine Compression-Ratio-Messung und kein Beweis über physisch belegte Blöcke.

Mit verborgener Originalquelle verweigerte ein falsches Kennwort den Restore mit Exit 12, ohne ein Ziel anzulegen. Das richtige Kennwort ermöglichte anschließend den nativen `--verify`-Restore; der gelesene Inhalt entsprach bytegenau der Quelle. Keine Rohdaten, Marker, Kennwörter oder Repositorydateien sind Teil des Belegs. Die Prüfung ist keine kryptographische Analyse des Engineformats.

```bash
export URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/privater/pfad/restic-ubos.1
export URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborparent
go test ./internal/nativelab -run '^TestNativeUncompressedRepositoryKeepsPlaintextOutOfPacks$' -v -count=3 -timeout=90s
```
