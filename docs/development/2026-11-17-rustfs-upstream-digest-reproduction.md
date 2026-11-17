# RustFS 1.0.5: Upstream-Digest-Reproduktion aus gepinnter Quelle

17. November 2026, #35 (AP04/AP14). Laeufe vom 16. November 2026: cargo-zigbuild-Langlauf (10:04, 50m 32s) und Build mit exakter Upstream-Toolchain (18:41, 63m 33s); Pfad-Quantifizierung 17. November. Umgebung: Sandbox-VM, Clone des Provenanz-Commits `34e6449e…` (HEAD verifiziert, Arbeitskopie leer), `RUSTUP_TOOLCHAIN=1.99.1-x86_64-unknown-linux-gnu` (exakt die Upstream-Compilerversion), `SOURCE_DATE_EPOCH=1794318688` (= 2026-11-10 13:51:28 UTC, die Upstream-Build-Zeit), `CARGO_INCREMENTAL=0`, `TZ=UTC`, Linker `zig cc 0.17.0` als `cc`-Wrapper (System ohne C-Compiler, kein sudo), protoc 36.2. Release-Profil aus der Upstream-Workflow: `cargo build --release --locked --features pyroscope --config 'profile.release.strip="none"' -p rustfs --bin rustfs`, als cargo-zigbuild-Variante mit glibc-2.31-Target. Repro-Evidenz: `~/lab/rustfs-repro-20261116/` (digests.json, final-verification.json, build-environment.json, embedded-build-inputs.json, actual-source-build-job.json). Vorlaeufer: [Quellbuild-Doc](2026-11-15-rustfs-source-build.md). Keine Produktfreigabe.

## Kontext

Der [Quellbuild-Doc](2026-11-15-rustfs-source-build.md) belegt den Quellbuild (`a24ccae6…`, rustc 1.100.0, zig cc) mit dokumentierter Abweichung vom Upstream-Binary; der offene Rest aus dem Beta-Gate ([Kommentar 630](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/35#issuecomment-630)) ist die **Upstream-Digest-Reproduktion**: ob der Upstream-Binary-Digest (`316894c4…`, aus dem gegen SHA256SUMS geprueften ZIP) aus der Quelle mit dem exakten Release-Profil reproduziert werden kann. Gegenstueck: restic 0.19.1 reproduziert seinen aufgezeichneten Digest exakt (`0196ad08…`) — die staerkste Reproduktionsstufe gilt dort fuer den eigenen Engine-Pin.

## Binaries im Vergleich

| Build | Bytes | SHA256 | rustc | Build-Zeit (selbst gemeldet) |
| --- | --- | --- | --- | --- |
| Upstream (Release-ZIP, Pin) | 375.717.688 | `316894c4…5029198` | 1.99.1 (58cf8f9c3 2026-10-13) | 2026-11-10 13:51:28 +00:00 |
| exakter Toolchain-Rebuild (16.11.) | 375.704.712 | `17c3f011…1f52fc57` | 1.99.1 (58cf8f9c3 2026-10-13) | 2026-11-10 13:51:28 +00:00 |
| cargo-zigbuild (16.11., glibc 2.31) | 375.809.776 | `8bc932f1…54758` | 1.100.0 | 2026-11-10 13:51:28 +00:00 |
| erster Quellbuild (15.11., zig cc, nativ) | 366.420.392 | `a24ccae6…3ac65` | 1.100.0 | 2026-11-15 02:31:39 +01:00 |

Alle vier melden selbst `git commit 34e6449e…`, Tag `1.0.5`, leere Arbeitskopie.

## Ergebnisse

| Pruefung | Ergebnis |
| --- | --- |
| `--version`-Output Upstream vs. exakter Rebuild | ✓ byte-identisch (SHA256 `08837c72…` beide, 17.11. selbst verifiziert) |
| Protoc-voll-Descriptor (prost-build) | ✓ byte-gleich |
| Eingebrennte Zeitstempel | ✓ beide Binaries tragen exakt dieselben zwei Zeitstempel (`2026-11-09T22:44:06` ×2, `2026-11-10 13:51:28 +00:00` ×2) — SOURCE_DATE_EPOCH wirkt |
| **Binärdigest** | **nicht byte-gleich**: 12.976 B kleiner (0,0035 %) |

**Materielle Ursache (17.11. quantifiziert, `bytes.count` ueber beide Binaries):**

- Upstream bettet **4.288× `/home/runner`** ein (CARGO_HOME-Checkouts, z. B. `/home/runner/.cargo/git/checkouts/s3s-5cf49da3e5499213/5761ddf/…`), den exakten Rebuild **3.955× `/home/hermes`** + **423× `/tmp/rustfs-exact-repro`** (CARGO_TARGET_DIR) — mit `strip="none"` bleibt die Debuginfo mit den Buildpfaden im Binary.
- Workspace-Crates werden **relativ** kompiliert: `/home/runner/work` kommt 0× vor — die Pfad-Abweichung stammt ausschliesslich aus CARGO_HOME/TARGET_DIR, nicht aus dem Workspace-Pfad.
- Die Pfad-Strings sind gleich lang (`/home/runner` = `/home/hermes` = 12 Zeichen) — das Groessendelta von 12.976 B stammt unabhaengig davon aus dem Linker-/Section-Layout (`zig lld 0.17.0` statt des `cc` des selbst-gehosteten Runners `sm-standard-4`).

## Verdict

**Der Upstream-Digest ist in dieser Umgebung nicht byte-exakt reproduzierbar.** Er verlangt (1) exakt `CARGO_HOME=/home/runner/.cargo` (Runner-Umgebung; Anlegen von `/home/runner` braucht Root, das System hat kein sudo) und (2) den Original-`cc` des selbst-gehosteten Runners, der nicht oeffentlich replizierbar ist. Ein Pfad-Replica-Versuch (CARGO_HOME-/TARGET_DIR-Replica via User-Namespace-Overlay) wuerde das Pfad-Delta isolieren, braeche aber weiterhin am Linker-Layout; bei 93 % Plattenauslastung (2,4 G frei, target ~6,5 G) nicht vertretbar.

**Herkunftsbindung bleibt am ZIP-Pin:** [deploy/backends/rustfs-1.0.5-ubos.1.json](../../deploy/backends/rustfs-1.0.5-ubos.1.json) (ZIP `5addae2f…95cbd0`, Binary `316894c4…5029198`, SLSA-Provenanz-Subject-Commit `34e6449e…` — Subject-Digest-Match geprueft). Der Quellbuild dient als unabhaengige Herkunftspruefung (der gepinnte Commit ist nachweislich ins Binary eingebrannt und gegen die Arbeitskopie geprueft), **nicht** als Digest-Reproduktion. Restrisiko: keine signierten Summen im 1.0.5-Release und keine byte-exakte Reproduktion; vor jeder Lieferung neu zu pruefen (cargo-audit-Befunde im [Quellbuild-Doc](2026-11-15-rustfs-source-build.md)).

## Grenzen

Sandbox-VM; die exakte-Toolchain-Binary liegt unter `/tmp` (fluechtig, Digest dokumentiert) und der cargo-zigbuild-Rebuild unter `~/lab/rustfs-src/target`; beide Digests per SHA256 neu verifiziert (17.11.). Die Pfad-Quantifizierung ist ein Byte-Zaehler, keine Differenzanalyse — welche Section das 12.976-B-Layout-Delta konkret traegt, ist nicht ausdifferenziert. Keine Produktfreigabe.
