# S3-Backendadapter: Teilplan für die Anbindung an Job-, Vault- und Commitlogik

14. November 2026, #7 (AP04) und #35 (AP04/AP14) Kriterium 3. Grundlage: [RustFS-Entscheidung](../../architecture/2026-11-14-rustfs-primary-storage.md) und die [Labor-Nachweise](../../development/2026-11-14-rustfs-8disk-set.md) vom 14.11.2026 (Backup/Restore über S3, Append-only über Bucket-Policy, Multipart, Konkurrenz, Stromausfall vor/nach Commit). Vor Implementierung konkretisierter Teilplan; Status: vorgeschlagen.

## Ziel

Den qualifizierten S3-Pfad (restic über S3 gegen das RustFS-EC:2-Set) an die vorhandene Job-, Vault- und Commitlogik anbinden: der produktive restic-Adapter registriert am gemeinsamen Runner, Credentials laufen ausschließlich über den Vault, Erfolg erst nach dauerhaft bestätigtem Backendabschluss.

## Vorhandene Schnittstellen (inspiziert)

- `internal/jobs/runner.go`: `Adapter` (`Recover`/`Inspect`/`Execute`), `ScopedAdapter` (`ClaimScope()`), `Runner` — „No productive engine is registered by the server yet“; die Registrierung ist genau diese Anbindung.
- `internal/restic/adapter.go`: der bestehende lokale Adapter (`Config` + `runtimeManifest`, `privatefs`-Backupprofil, `sourceProcess`, `restorebinding`, Katalogflüsse). trusted local Linux executor, nicht automatisch registriert.
- `internal/storage/planner.go`: Kapazitätsplanung (historisches RAID6-Modell, auf EC:2-Topologie umgestellt).
- `internal/state` (Schema 17): `Store.Resolve` bleibt alleiniger Erfolgs-/Unlock-Owner (SEC-012).
- `internal/secrets`/Vault: opake Bindungen; Credentials nie argv/URLs/Logs (SEC-008).

## Teilplan (Umsetzungsschritte)

1. **Repository-Backend im Adapter:** `Config`/`runtimeManifest` um ein S3-Repository-Bindung erweitern (Endpoint, Bucket/Prefix je Quelle, Repositoryformat-Pin). Das Manifest bleibt unveränderlich; ein Wechsel des Backends erfordert eine neue Runtime-Bindung (DeepEqual-Grenze bestehen lassen).
2. **Credential-Bindung über den Vault:** die RustFS-Zugangsdaten laufen als opake Bindung aus der unveränderlichen privaten Controllerkonfiguration (SEC-008); nie argv, URLs, Logs. **Dokumentierter offener Punkt:** RustFS 1.0.5 unterstützt nur ein Root-Credential-Paar (IAM 501) — Wartungs- und Backup-Identität leben bis zu einem IAM-Release beide im Appliance-Vault; die Trennung ist offener Qualifikationspunkt, kein Blocker des Adapterbaus. **Korrektur (15.11., [IAM-Qualifikation](../../development/2026-11-15-rustfs-iam-qualification.md), [per-Source-IAM-Qualifikation](../../development/2026-11-15-s3-persource-iam-qualification.md)):** der 501-Befund ist für den dokumentierten Admin-Pfad `/rustfs/admin/v3` widerlegt — User-Verwaltung und Policy-Bindung sind implementiert; die getrennte Wartungsidentität und per-Source-User sind auf der lokalen gepinnten Instanz (dieselbe 1.0.5-ZIP) ausdrückbar und wirksam belegt (restic-Fluss mit per-Source-User); eine Wiederholung gegen die VM-Instanz bleibt offen. Der Vault-only-Fallback bleibt unberührt.
3. **Per-Source-Scoping ohne IAM:** ein Bucket je Quelle; serverseitige Append-only-Ablehnung über Bucket-Policy (Deno/deletion), nach dem im Labor nachgewiesenen Muster; restic-Repositoryschlüssel pro Quelle (SEC-007 auf restic-Ebene).
4. **Job-Anbindung:** die S3-Jobart registriert am gemeinsamen `Router` (disjunkte Policies, gleiche Arten, vollständige native Inventur jedes Owners — Adapter-Routingvertrag); kein zweiter Runner.
5. **Commitlogik:** Erfolg erst nach dauerhaft bestätigtem nativen Backendabschluss und erfasstem Ergebnis (SEC-012); `Store.Resolve` alleiniger Zustandsübergang; unbekannter Ausgang wird abgeglichen, nie übersprungen.
6. **Schema-Folgen:** falls die S3-Bindung neue persistierte Felder braucht (Engine, Endpoint-/Bucket-Bindung), Bump nach dem Touchpointkatalog (Migration, Recovery-Kette, State-Tests, nativelab, CLI-Test) — nicht still.

## Verpflichtende Sicherheitsbewertung (Kurzfassung)

1. **Schutzgüter:** Nutzdaten restic-verschlüsselt (SEC-004: TLS für S3 ist Pflicht, im Labor nachgewiesen); Steuerzustand unverändert.
2. **Vertrauensgrenzen:** Quellen halten keine Storage-Credentials; Storage-Credential nur im Appliance-Vault.
3. **Angreifer/Fehler:** Kompromittierter Client kann ohne Credential nicht auf Storage zugreifen (Agent-Grenze); Abbruch/Neustart erzeugt keine falschen Erfolge (SEC-012, im Labor durch Stromausfall vor/nach Commit belegt); Platzmangel über Quoten, Schutzfristen nie angehoben (SEC-013).
4. **Rechte/Secrets:** minimale Rechte je Quelle; Widerruf über Vault/Identitäten; Rettungsweg USB-Archiv + restic-Schlüsselrettung.
5. **Datenerhalt:** restic-Lockdateien nativ; Retention beachtet Abhängigkeitshüllen; Wiederholung/Teilabschluss über die vorhandenen Journal-/Reconciliationmuster.
6. **Wiederherstellung:** Restore ohne Originalquelle/Appliance mit restic-Binary, Schlüssel und gepinntem RustFS-Release.
7. **Gegenmaßnahmen:** Digest-/Herkunftspin, TLS-Pflicht, Bucket-Policy-Append-only, Vault-only Credentials, Labor-Opt-in.
8. **Restrisiken:** RustFS-IAM-Lücke (Wartungsidentität offen); S3-Semantikdifferenzen als offene Qualifikationspunkte; keine Produktfreigabe aus diesem Teilplan. **Stand (15.11.):** die IAM-Lücke ist am dokumentierten Admin-Pfad `/rustfs/admin/v3` widerlegt ([IAM-Qualifikation](../../development/2026-11-15-rustfs-iam-qualification.md)) — die Wartungsidentität ist ausdrückbar; die Wiederholung gegen die VM-Instanz bleibt offen.

## Nachweis und Freigabe (RED→GREEN)

1. **RED:** Unit-Negative zuerst — unbekanntes Backend, fehlende Credential-Bindung, Policy-verweigerte Löschung, Manifestwechsel ohne neue Runtime-Bindung; erwartete Fehler exakt beobachten.
2. **GREEN:** minimale Implementierung; `gofmt`, `go vet ./...`, betroffene Pakettests, dann volle Suite.
3. **Labornachweis:** der Adapterlauf gegen die VM-Instanz (127.0.0.1:9110) mit synthetischen Daten — Backup, Restore, Abruch-/Wiederanlauf.
4. **Registrierung:** erst danach die produktive Registrierung am Router; keine Betriebsfreigabe aus Unit-Tests oder Cross-Builds.