# Native Entwicklungsbuilds

`profiles.json` fixiert die signaturgeprüften Herstellerquellen, Go-Version, alternative Modul-/Sumdateien, Buildflags und erwarteten Linux/amd64-Binärdigests. Die Herstellerquellen bleiben unverändert; nur das aufgezeichnete Modulprofil und der Compiler werden ersetzt. Kein eigenes Backupformat und keine neue produktive Sprache. Beide ursprünglichen Herstellerbinärdateien wurden aufgrund der aktuellen Schwachstellenprüfung für neue Entwicklungsproben durch diese Builds ersetzt; historische Berichte bleiben unveränderte tatsächliche Nachweise ihres damaligen Binärstands.

Quellen vor Entpacken gegen die **GPG-geprüfte** `SHA256SUMS` des jeweiligen Releases und den Manifestdigest prüfen. Signaturschlüssel-Fingerprint: `CF8F18F2844575973F79D4E191A6868BD3F7A907`. Einen unbekannten heruntergeladenen Schlüssel nicht allein wegen der dazu passenden Signatur als vertrauenswürdig behandeln. Hier wurde derselbe bereits separat geprüfte Release-Schlüssel der nativen Vorprüfung verwendet.

Unter `profiles` steht der Stand, den das Produkt mitliefert. `previous` nennt die restic-Version davor: Das Produkt liefert sie nicht mehr aus, startet aber vorhandene private Kopien weiter ([Übergang](../../docs/architecture/2026-12-27-engine-succession.md)). Ein Test vergleicht beide Listen mit `internal/nativeexec`.

Reproduktion mit exakt der im Profil genannten Go-Version (`GOTOOLCHAIN=go1.27.5` für restic 0.20.0, sonst Go 1.27.3), Linux/amd64, im jeweiligen entpackten Herstellerquellverzeichnis; `URBACKUPOS_REPO` bezeichnet diesen Checkout, `URBACKUPOS_BUILD` ein neues isoliertes Ausgabeverzeichnis. Buildausgaben dürfen keine vorhandene aktive Engine überschreiben.

```bash
CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 go build \
  -modfile="$URBACKUPOS_REPO/deploy/backends/restic-0.20.0-ubos.1.mod" \
  -trimpath -buildvcs=false -ldflags '-buildid= -X main.version=0.20.0' \
  -o "$URBACKUPOS_BUILD/restic-ubos.1" ./cmd/restic
```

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

restic 0.20.0 ubos.1 weicht vom Hersteller nur in `golang.org/x/net` 0.65.0 (GO-2026-7051) und den dadurch angehobenen `x/crypto`, `x/sys`, `x/term` und `x/text` ab. `govulncheck` 1.9.0 am 27. Dezember 2026: keine erreichbare Lücke.

Die bekannte Schwachstellenprüfung ist zeitgebunden und muss vor jeder Lieferung wiederholt werden. Scan ohne bekannte betroffene Symbole beweist keine allgemeine Fehlerfreiheit. [Prüfbericht und verbleibende Grenzen](../../docs/development/2026-10-30-rest-gateway.md).

## RustFS 1.0.5 (Release-Binary, Labornutzung)

`rustfs-1.0.5-ubos.1.json` fixiert das RustFS-1.0.5-Release-Binary (linux/amd64, GNU) mit Zip-Digests gegen die veröffentlichten SHA256SUMS/SHA512SUMS und dem SLSA-Provenanz-Subject (unsigniert, git commit 34e6449e…). Das 1.0.5-Release publiziert keine signierten Summen; die Herkunftsstufe ist deshalb niedriger als bei den Go-Engines (GPG-Kette), und der Build aus gepinnter Quelle mit fixierter Rust-Toolchain ist als Qualifikation belegt ([Quell-Build](../../docs/development/2026-11-15-rustfs-source-build.md); eigener Digest `a24ccae6…`, der Upstream-Digest bleibt Referenz-Pin für das Release-Binary und ist aus der Quelle nicht reproduziert). Vor Ausführung den Binary-Digest gegen das Pin prüfen und die Datei auf 0700 setzen. Dieses Profil ist kein Installationsauftrag und keine Betriebsfreigabe; die Schwachstellenprüfung wird vor jeder Lieferung wiederholt. Labornachweise und offene Punkte: [RustFS-Labornachweis](../../docs/development/2026-11-14-rustfs-lab.md).


## Engine-Pin-Watcher (automatische Erkennung)

Der Workflow `engine-pin-watch.yml` prueft taeglich (und per Dispatch) den in `rustfs-active.conf` ausgewählten RustFS-Pin gegen das neueste Upstream-Release. Bei einer neueren Version laedt er die veroeffentlichten Summen und Assets, verifiziert Zip-Digests gegen beide Summendateien und den SLSA-Provenanz-Subject, berechnet den Binary-Digest und oeffnet automatisch einen **Vorschlags-Pull-Request** mit einem fertigen Pin-Manifest (`rustfs-<version>-ubos.1.json`, Branch `automation/rustfs-pin-<version>`). Der Watcher fuehrt nichts zusammen: Jede Pin-Hebung bleibt an die Qualifikation gebunden (Speicherpfade, Schwachstellenpruefung, Patch-Entscheidung); der PR-Text nennt die noetigen Schritte. Die Pull-Request-Anlage nutzt bevorzugt das Repo-Secret AUTOMATION_TOKEN (PAT mit Schreibrecht) und sonst den Job-Token. Alle API-Aufrufe der Instanz tragen einen expliziten User-Agent, weil Cloudflare den Python-urllib-Standard-Agenten sperrt (403/1010). Bestehende Vorschlaege werden nicht doppelt angelegt (Idempotenz ueber offene PRs). `scripts/engine-pin-watch.py` ist separat lauffaehig (`--out`, state `up-to-date`/`update`).

## RustFS 1.0.7 + AP36 (aktiver Entwicklungs-Pin)

[`rustfs-1.0.7-ubos.2.json`](rustfs-1.0.7-ubos.2.json) und der [AP36-Patch](rustfs-1.0.7-ubos.2.patch) binden den lokalen Build für das isolierte Acht-Platten-Entwicklungsprofil (ein Pool, ein Set, EC:2). Der [unveränderte Herstellerbuild](rustfs-1.0.7-ubos.1.json) ist eine Vergleichsreferenz und ersetzt den AP36-Patch nicht. [`rustfs-1.0.5-ubos.2.json`](rustfs-1.0.5-ubos.2.json) bleibt der explizite Rückfall. Die Debug-Binärdateien werden nicht im Repository oder im Appliance-Updatekanal verteilt. Diese Auswahl ist kein Bestandsrollout und keine Produktfreigabe.

```bash
python3 scripts/verify-ap36-rustfs.py --source /pfad/zum/rustfs-checkout
python3 scripts/verify-ap36-rustfs.py --binary /pfad/zum/lokalen/rustfs-binary
python3 scripts/verify-ap36-rustfs.py --fallback --binary /pfad/zum/1.0.5-ap36-binary
```

`--source` erwartet eine Git-Objektdatenbank mit dem Upstream-Basiscommit und prüft den Patch mit einem temporären Git-Index; Arbeitsbaum und regulärer Index werden nicht verändert. `--binary` prüft vor einer Ausführung die Größe und SHA-256 des vorhandenen Builds. Ein neu erzeugtes Binary darf nicht ohne neue Qualifikation oder Digestgleichheit verwendet werden. [Portierung und Rückfallgrenzen](../../docs/architecture/2026-11-30-rustfs-ap36-1.0.7-port.md) · [VM- und Vergleichsnachweise](../../docs/development/2026-11-30-ap36-rustfs-1.0.7-port.md).

Für Versionskandidaten: [AP36-Prüfablauf für die Labor-VM](../../docs/development/rustfs-candidate-qualification.md).

### Vormerkung für den nächsten RustFS-Neubau

Im jetzigen Binary stehen Pfade des Baurechners (`/home/…`). Sie sind kein Geheimnis und kein Grund für einen eigenen Neubau. Der nächste ohnehin fällige Bau entfernt sie: `RUSTFLAGS` mit `--remap-path-prefix` für Quellbaum, `CARGO_HOME` und Rust-Toolchain, danach muss `strings rustfs | grep -c /home/` null ergeben. Der Digest ändert sich dadurch, also gehört die übliche Qualifikation dazu.
