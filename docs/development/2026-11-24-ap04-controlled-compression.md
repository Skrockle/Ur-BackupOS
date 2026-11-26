# AP04: Kompression getrennt von Deduplizierung nachgewiesen

24. November 2026, Gitea #7; REQ-DATA-002, REQ-PERF-001, SEC-003, SEC-008 und SEC-009. Für jede Kombination aus Datensatz und Einstellung wurde ein frisches lokales Repository (Format 2) mit dem gepinnten restic 0.19.1 angelegt. Derselbe Datensatz wurde einmal mit `--compression off` und einmal mit `--compression auto` gesichert. Der komprimierbare Datensatz enthält eindeutige zufällige Bereiche zwischen Nullbytes; die native Rohgröße war bei beiden Einstellungen mindestens so groß wie die Datei. Der zweite Datensatz ist ein gültiger GZIP-Strom aus Zufallsdaten. Frische native Chunkerparameter können Blobgrenzen verändern; die genaue Blobzahl ist daher kein Abnahmekriterium.

## Linux-Labor-VM

Drei Läufe als UID 1000 auf `ur-backupos-dev`, Testbinary und Engine vor Ausführung per SHA-256 abgeglichen. Bytebereiche über die drei Läufe:

| Datensatz | Modus | Logische Quelldatei | Native Packbytes | Logischer Zuwachs der Repositorydateien |
| --- | --- | ---: | ---: | ---: |
| Komprimierbar | off | 8388608 | 8392967–8392971 | 8394658–8394663 |
| Komprimierbar | auto | 8388608 | 536977–537274 | 538722–539006 |
| Bereits GZIP-komprimiert | off | 8389273 | 8392350–8392674 | 8393565–8394029 |
| Bereits GZIP-komprimiert | auto | 8389273 | 8392725–8392731 | 8394022–8394035 |

Alle zwölf Punkte in neue Ziele ohne erreichbare Originalquelle restauriert; vollständiger Inhalts- und Metadatenvergleich für die jeweilige synthetische Datei. Eine Kontrollmutation mit `off` in beiden Zweigen lieferte weiterhin gültige Restores, scheiterte aber erwartungsgemäß am Kompressionsvergleich. Die native Summary enthält auch Baumdaten. Die Repositorygröße misst logische Dateibytes, keine reservierten Datenträgerblöcke.

```sh
export URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/privater/pfad/restic-ubos.1
export URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborparent
go test ./internal/nativelab -run '^TestNativeRepositoryCompressionIsolatesSavingsFromDedup$' -v -count=3 -timeout=3m
```

Die [getrennten Quellread-, TLS- und Speicherbeobachtungen](2026-11-24-ap04-rest-transfer-measurement.md) messen die unveränderte Wiederholung und die Teiländerung am privaten REST-Pfad; sie wurden nicht aus diesen lokalen Packbytes abgeleitet. Kein Rückschluss auf Datendurchsatz auf einer externen Strecke, RustFS/S3, Produktionsschlüssel oder Produktfreigabe.
