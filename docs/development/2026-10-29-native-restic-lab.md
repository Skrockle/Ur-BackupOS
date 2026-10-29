# Reproduzierbarer nativer Backup-/Restoretest

[Release-/Laborstatus und konkrete offene Gates](2026-10-29-release1-status.md), [Sicherheitsentscheidung](../architecture/2026-10-29-native-restic-lab.md). Der Test ist eine Entwicklungsqualifikation, kein produktiver Adapter. Zuerst erfolgreich auf **Rocky10**, auf **192.168.1.173 noch nicht ausgeführt**.

## Voraussetzungen und Vertrauenskette

Linux/amd64, unprivilegierter Benutzer, etwa 512 MiB freie Testkapazität und ein vorhandenes selbst gewähltes privates Elternverzeichnis (0700). Kein Root, kein Podman, keine Dienste/Ports/Hostgeräte oder Kerneländerungen. Alle Daten werden darunter neu erzeugt und nach dem Test gelöscht; der optionale bereinigte Bericht bleibt außerhalb des neu erzeugten Unterverzeichnisses erhalten.

Das offizielle Archiv `restic_0.19.1_linux_amd64.bz2` muss vor Entpacken/Ausführen anhand der GPG-Signatur von `SHA256SUMS` geprüft sein. Offizieller [Installations-/Signaturvertrag](https://restic.readthedocs.io/en/stable/020_installation.html#official-binaries), [Release](https://github.com/restic/restic/releases/tag/v0.19.1). Verifizierter Signaturschlüssel CF8F18F2844575973F79D4E191A6868BD3F7A907. Archiv-SHA256 `f415415624dcc452f2a02b8c33641791a8c6d6d3b65bbb3543fcf9a25151585c`, Binär-SHA256 `20d4142678d0d95ec11a4759def1b73fd9190abc9ca19e4b62d067c0b387e639`. Test lehnt jeden anderen Binärdigest ab. Keine spontane `latest`-/Self-update-Ausführung.

Auf Rocky10 sind das Werkzeug und die geprüften öffentlichen Signaturbelege unter `/home/admin/Documents/Codex/2026-08-28/ka/work/backends/restic-0.19.1/` vorhanden. Private Zufallspasswörter existieren nur während des Tests im Speicher und einer separaten geerbten Pipe, nicht in Dateien, Prozessargumenten oder Umgebung. Rohfehler werden nicht in Bericht/Chat ausgegeben.

## Mit Go ausführen

Ohne beide Opt-in-Variablen wird die native Integration übersprungen. Die normale JSON-Parserprüfung läuft weiterhin.

```bash
umask 077
mkdir -p /ABS/private-lab-runs
chmod 700 /ABS/private-lab-runs
URBACKUPOS_NATIVE_RESTIC_BIN=/ABS/verified/restic \
URBACKUPOS_NATIVE_LAB_PARENT=/ABS/private-lab-runs \
URBACKUPOS_NATIVE_REPORT=/ABS/new-report.json \
go test ./internal/nativelab -run '^TestNativeResticBackupRestore$' -v -count=1 -timeout=10m
```

Berichtspfad muss absolut und neu sein; vorhandene Berichte werden nicht überschrieben. Elternverzeichnis und Enginepfad dürfen keine Symlinks enthalten. Nur frisch vom Test selbst erzeugte Repositories werden benutzt. Engineausgabe wird begrenzt, JSON über gemeinsame Feld-/Duplikat-/Tiefenprüfung geprüft, Prozesse laufen in einer eigenen begrenzten Prozessgruppe mit bestätigtem Wait.

## Auf Labor-VM ohne Go ausführen

Das lokale Entwicklungspaket liegt nach Build unter `.build/native-lab-kit/`; es enthält nur Testbinärdatei, signaturgeprüftes restic, öffentliche Signatur-/Prüfsummenbelege, einen eigenen SHA256-Dateikatalog und diese Anleitung. Keine privaten SSH-/Vault-/Repositoryschlüssel. Es wird vorläufig nicht als signiertes Produktrelease veröffentlicht.

Testbinärdatei reproduzierbar aus dem Checkout bauen:

```bash
CGO_ENABLED=0 go test -c -trimpath -buildvcs=true \
  -o /ABS/kit/urbackupos-native-lab.test ./internal/nativelab
```

Nach authentifizierter Übertragung auf **192.168.1.173** anhand des bereits dokumentierten SSH-Fingerprints öffentliche Prüfsummen prüfen und in einem neuen privaten Verzeichnis starten:

```bash
umask 077
cd /ABS/kit
sha256sum -c SHA256SUMS.kit
mkdir -p runs
chmod 700 runs
URBACKUPOS_NATIVE_RESTIC_BIN="$PWD/restic" \
URBACKUPOS_NATIVE_LAB_PARENT="$PWD/runs" \
URBACKUPOS_NATIVE_REPORT="$PWD/new-lab-vm-report.json" \
./urbackupos-native-lab.test -test.run '^TestNativeResticBackupRestore$' -test.v -test.count=1 -test.timeout=10m
```

Der Bericht muss anschließend den tatsächlich ausgeführten VM-Host zeigen; ein lokaler Rocky10-Bericht zählt nicht als VM-Nachweis. Der vorbereitete neue SSH-Schlüssel ist noch nicht autorisiert, der alte Schlüssel vom ursprünglichen Entwicklungsrechner fehlt. Kein `StrictHostKeyChecking=no`, keine Passwortannahme und kein Entfernen bestehender SSH-Zugänge zur Umgehung.

## Inhalt des bestandenen Vorlaufs

262 Dateien / 264 Manifesteinträge, komprimierbare und zufällige Inhalte, kleine Dateien, Unicode-/Optionspräfix-Dateiname, Leerdatei, Modus/mtime, user-xattr, Symlink und Hardlink. Erstbackup, identische Wiederholung mit null neuen Daten und Teiländerung; jeweils unabhängiges natives Snapshotinventar. Zwei tatsächlich geprüfte Restores ohne verfügbare Originalquelle. Falscher Schlüssel, fehlendes Repository, nativer Teilfehler (Exit 3 bleibt partiell), echter Lockkonflikt und Prozessabbruch ohne neuen Snapshot, bestätigter Prozessabschluss vor normalem stale-only unlock, vollständiger Repositorycheck, Bitkorruption nur in einer separaten Kopie und erneut gesunder Originalcheck.

Der erste Locktest schlug als echter Regressionstest fehl: Native parallele Backups besitzen kompatible Append-Locks. Das versionierte Engineoriginal bestätigt `openWithAppendLock` für backup und `openWithExclusiveLock` für check. Die korrigierte Probe prüft exklusiven check gegen eine laufende native Streaming-Sicherung. Eigene Controllerlocks bleiben unverändert strenger. [Bereinigtes tatsächliches Ergebnis](evidence/2026-10-29-restic-rocky10.json).

Offen: rest-server/mTLS/Append-only, produktiver Job-/Vault-/Fencingadapter und lange Jobs, echtes Vollmedium, Netzwerk-/Quellreadmessung, vollständige Plattform-/ACL-/Eigentümermatrix und physische Ausfälle. Normale Go-Tests/Vet/Format wurden lokal geprüft. Eine neue GitHub-CI-Prüfung ist durch den aktuellen Konto-/Abrechnungshinweis gesperrt und wird nicht als bestanden behauptet.

## Aktueller Werkzeugstand ab 30. Oktober

Der Bericht oben dokumentiert den tatsächlichen ursprünglichen Herstellerbinärstand. Die aktuellen Tests verlangen jetzt das [aktualisierte reproduzierbare Engineprofil](../../deploy/backends/README.md) mit neuem fixiertem Digest; die alte Herstellerdatei ist für neue Teststände nicht mehr zugelassen. Der [Netz-/Lieferkettennachweis](2026-10-30-rest-gateway.md) dokumentiert erneute reale Tests und verbleibende Grenzen. Alte bereits erzeugte Transferpakete gehören zu ihrem damaligen Commit und sind keine aktuelle Freigabe.
