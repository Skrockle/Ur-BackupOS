# Native Entwicklungsbuilds

`profiles.json` fixiert die signaturgeprüften Herstellerquellen, Go-Version, alternative Modul-/Sumdateien, Buildflags und erwarteten Linux/amd64-Binärdigests. Die Herstellerquellen bleiben unverändert; nur das aufgezeichnete Modulprofil und der Compiler werden ersetzt. Kein eigenes Backupformat und keine neue produktive Sprache. Beide ursprünglichen Herstellerbinärdateien wurden aufgrund der aktuellen Schwachstellenprüfung für neue Entwicklungsproben durch diese Builds ersetzt; historische Berichte bleiben unveränderte tatsächliche Nachweise ihres damaligen Binärstands.

Quellen vor Entpacken gegen die **GPG-geprüfte** `SHA256SUMS` des jeweiligen Releases und den Manifestdigest prüfen. Signaturschlüssel-Fingerprint: `CF8F18F2844575973F79D4E191A6868BD3F7A907`. Einen unbekannten heruntergeladenen Schlüssel nicht allein wegen der dazu passenden Signatur als vertrauenswürdig behandeln. Hier wurde derselbe bereits separat geprüfte Release-Schlüssel der nativen Vorprüfung verwendet.

Reproduktion mit exakt Go 1.27.3, Linux/amd64, im jeweiligen entpackten Herstellerquellverzeichnis; `URBACKUPOS_REPO` bezeichnet diesen Checkout, `URBACKUPOS_BUILD` ein neues isoliertes Ausgabeverzeichnis. Buildausgaben dürfen keine vorhandene aktive Engine überschreiben.

```bash
CGO_ENABLED=0 GOTOOLCHAIN=local go build \
  -modfile="$URBACKUPOS_REPO/deploy/backends/restic-0.19.1-ubos.1.mod" \
  -trimpath -buildvcs=false -ldflags '-buildid= -X main.version=0.19.1' \
  -o "$URBACKUPOS_BUILD/restic-ubos.1" ./cmd/restic
```

```bash
CGO_ENABLED=0 GOTOOLCHAIN=local go build \
  -modfile="$URBACKUPOS_REPO/deploy/backends/rest-server-0.14.0-ubos.1.mod" \
  -trimpath -buildvcs=false -ldflags '-buildid= -X main.version=0.14.0-ubos.1' \
  -o "$URBACKUPOS_BUILD/rest-server-ubos.1" ./cmd/rest-server
```

Vor Ausführung Binärdigest gegen Manifest prüfen und die neuen lokalen Dateien auf 0700 setzen. Native Tests verlangen weiterhin ausdrückliches Opt-in und isolierten synthetischen Laborparent. Diese Profile sind kein Installationsauftrag, kein Applianceupdate und keine Betriebsfreigabe. Alte Laufzeitjournale mit anderem Enginepin dürfen nicht still übernommen werden; die kompatible Betriebs-/Updatemigration ist noch zu qualifizieren. Das native Repositoryformat bleibt unverändert.

Die bekannte Schwachstellenprüfung ist zeitgebunden und muss vor jeder Lieferung wiederholt werden. Scan ohne bekannte betroffene Symbole beweist keine allgemeine Fehlerfreiheit. [Prüfbericht und verbleibende Grenzen](../../docs/development/2026-10-30-rest-gateway.md).

## RustFS 1.0.5 (Release-Binary, Labornutzung)

`rustfs-1.0.5-ubos.1.json` fixiert das RustFS-1.0.5-Release-Binary (linux/amd64, GNU) mit Zip-Digests gegen die veröffentlichten SHA256SUMS/SHA512SUMS und dem SLSA-Provenanz-Subject (unsigniert, git commit 34e6449e…). Das 1.0.5-Release publiziert keine signierten Summen; die Herkunftsstufe ist deshalb niedriger als bei den Go-Engines (GPG-Kette), und der Build aus gepinnter Quelle mit fixierter Rust-Toolchain ist als Qualifikation belegt ([Quell-Build](../../docs/development/2026-11-15-rustfs-source-build.md); eigener Digest `a24ccae6…`, der Upstream-Digest bleibt Referenz-Pin für das Release-Binary und ist aus der Quelle nicht reproduziert). Vor Ausführung den Binary-Digest gegen das Pin prüfen und die Datei auf 0700 setzen. Dieses Profil ist kein Installationsauftrag und keine Betriebsfreigabe; die Schwachstellenprüfung wird vor jeder Lieferung wiederholt. Labornachweise und offene Punkte: [RustFS-Labornachweis](../../docs/development/2026-11-14-rustfs-lab.md).
