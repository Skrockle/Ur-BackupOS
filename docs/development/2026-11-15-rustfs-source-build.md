# RustFS 1.0.5: Build aus gepinnter Quelle und Schwachstellenpruefung

15. November 2026, #35 (AP04/AP14). Umgebung: Sandbox-VM, Clone des gepinnten Commits, Toolchain rustc 1.100.0 (stable, Stand des Commit-Datums), Linker zig cc 0.14.1 als cc-Wrapper, protoc 36.2 (fuer prost-build/pulsar). Keine Produktfreigabe.

## Herkunft

- Clone: `github.com/rustfs/rustfs` am Tag `1.0.5`; `git rev-parse HEAD` = `34e6449ed90e3d3a106f6655342e0b3127f33082` — exakt der Provenanz-Subject-Commit des Pins (`deploy/backends/rustfs-1.0.5-ubos.1.json`, ZIP-SHA256 `5addae2f…95cbd0`).
- Build-Profil aus der Release-Workflow (`rustfs/rustfs/.github/workflows/build.yml`, linux-x86_64-gnu): `cargo build --release --locked --features pyroscope --config 'profile.release.strip="none"' -p rustfs --bin rustfs`. Statt cargo-zigbuild mit glibc-2.31-Target nativ gebaut; der Linker ist `zig cc 0.14.1` als `cc`-Wrapper, der Rust-Triples (`x86_64-unknown-linux-gnu`) in zig-Form (`x86_64-linux-gnu`) uebersetzt — zig versteht die Rust-Form nicht (`UnknownOperatingSystem`). Das System hat keinen C-Compiler und kein sudo; zig bringt den Linker mit.
- `--locked` gegen `Cargo.lock` des gepinnten Commits; 1152 Crate-Dependencies.

## Ergebnis

- Binary: `target/release/rustfs`, 366.420.392 B, SHA256 `a24ccae631a4646b154b7e883c71b7eace269bc99f11dae2bb222d1b0f13ac65`, Laufzeit 55m 12s (`-j 2` nach OOM-Kill bei `-j 4` auf 7,5-GiB-VM).
- Das Binary meldet selbst: `rustfs 1.0.5`, `git commit 34e6449ed90e3d3a106f6655342e0b3127f33082`, `git tag 1.0.5`, `rustc 1.100.0 (0ef1bc386 2026-11-09)`, `build profile: release`, `build target: x86_64-unknown-linux-gnu`, `git status:` leer. Der gepinnte Commit ist also in das Binary eingebrannt und gegen die Arbeitskopie geprueft.
- **Abweichung vom Upstream-Binary:** der Digest weicht vom SHA256SUMS-geprueften ZIP-Binary (`316894c4…`, extrahiert aus dem gepinnten ZIP) ab — erwartet: andere Toolchain (zig cc/clang 19 statt der GitHub-Runner-Toolchain, rustc 1.100.0 statt des Build-Zeitpunkts). Der Upstream-Digest bleibt der Referenz-Pin fuer das Release-Binary; der Quell-Build ist ein eigener Build mit eigener Digest-Bindung (`a24ccae6…`). Reproduktion des Upstream-Digests aus der Quelle ist inzwischen geprueft: [Upstream-Digest-Reproduktion](2026-11-17-rustfs-upstream-digest-reproduction.md) — exakte Upstream-Toolchain (rustc 1.99.1, SOURCE_DATE_EPOCH), `--version`-Output und Protoc-Descriptor byte-gleich, Binärdigest nicht byte-gleich; Ursache quantifiziert (eingebettete Runner-CARGO_HOME-Pfade, Linker-Layout); Referenz bleibt der ZIP-Pin.

## Schwachstellenpruefung (cargo-audit 0.23.0, 1509 Advisories)

Gegen `Cargo.lock` des gepinnten Commits:

| Befund | Einordnung |
| --- | --- |
| **RUSTSEC-2023-0071** (Marvin Attack, Timing-Seitenkanal) in `rsa 0.9.10` (medium 5.9) via `openidconnect 4.1.0` → `rustfs-iam` | Token-Signatur**verifikation** ist Public-Key-Operation; der Marvin-Angriff betrifft Private-Key-Operationen (Decrypt/Sign). Kein Decrypt-Oracle im S3-/Backup-Pfad belegt. |
| **RUSTSEC-2023-0071** in `rsa 0.10.0-rc.18` direkt via `rustfs-crypto` (im Binary); `russh`-Pfad nur in `e2e_test` (dev-dependencies, nicht im Binary) | Direkte Nutzung im Binary; Einsatz im Laborpfad nicht als Decrypt-Oracle belegt. Restrisiko. |
| RUSTSEC-2026-0253 (unsound, `lru 0.16.4`, use-after-free in `LruCache::pop()`), von cargo-audit als allowed gefuehrt | patched >= 0.18.2; Warning, kein Vulnerability-Blocker. |

**Verdict:** der gepinnte 1.0.5-Baum traegt zwei dokumentierte rsa-Findings (Marvin Attack, gepatcht in rsa >= 0.10.0 stable) und eine unsound-Warning. Fuer den Labor-/Qualifikationspfad kein Blocker; fuer jede Lieferung/Produktfreigabe ist die Schwachstellenpruefung gegen den aktuellen Baum zu wiederholen und die rsa-Exposition (Decrypt/Sign-Oracle) am Adapter-/Betriebslauf zu belegen — oder eine neuere RustFS-Version mit aktualisierten Dependencies zu pinnen. 3 Manifest-Warnings beim Build (u. a. Hinweis zur `s3s`-Dependency) sind Cargo-Lints, keine Sicherheitsbefunde.

## Grenzen

Sandbox-VM, kein reproduzierter Upstream-Digest; die Toolchain-Abweichung (zig cc) ist dokumentiert, der Reproduktionsversuch mit exakter Upstream-Toolchain und die quantifizierte Ursache im [Upstream-Digest-Doc](2026-11-17-rustfs-upstream-digest-reproduction.md). Keine Produktfreigabe; das Release-Binary bleibt am gepinnten Upstream-Digest (`316894c4…` Binary / `5addae2f…` ZIP) verankert.
