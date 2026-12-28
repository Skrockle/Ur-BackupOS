# Zwischen-CA auf der Appliance, Wurzel offline (#105, Stufe 3)

## Kontext und Status

- 6. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Unabhängige Sicherheitsabnahme bleibt Folgegate.
- Status: vorläufig entschieden. Stufe 3 des [Zertifikats- und Anmeldeplans](2026-12-06-certificates-and-login.md). Betroffen: `internal/pki`, `internal/state` (Audit), `internal/server` (Laden), `urbackupos-server`.
- Problem: Clientzertifikate stellt heute nur die Offline-CA aus (`pki-ca-init`/`pki-issue`, Laufzeit 12 Stunden). Für die automatische Erneuerung (Stufe 4) muss die Appliance selbst ausstellen können, ohne dass der Wurzelschlüssel auf ihr liegt.
- Bisher: einstufige CA mit pathlen 0; das Paket `pki` wurde nie vom Netzwerkserver geladen. Diese Grenze wird für genau einen eng begrenzten Aussteller geändert.

## Optionen und Entscheidung

1. Offline-CA auf die Appliance legen: verworfen, ein kompromittierter Server könnte dann beliebig lange gültige CAs und Blätter erzeugen.
2. Bisherige CA behalten und Agenten von Hand erneuern: verworfen, Agenten fallen nach 12 Stunden aus.
3. **Gewählt:** zweistufige PKI.

- `pki-root-init --audit-dir A --recipient R --out D` (offline): Wurzel `client-root-v1`, pathlen 1, 10 Jahre, Schlüssel per age an den Offline-Empfänger.
- `pki-intermediate-request --recipient R --out D` (auf der Appliance): Schlüssel der Zwischen-CA entsteht dort und wird an den age-Empfänger des Dienstes versiegelt; nur die CSR verlässt die Appliance.
- `pki-intermediate-issue --audit-dir A --authority ROOT --identity ID --request CSR --out D` (offline): Zwischen-CA mit pathlen 0, nur `KeyCertSign`, EKU ausschließlich `clientAuth`, höchstens ein Jahr und nie länger als die Wurzel. Namen und Erweiterungen der CSR werden nicht übernommen.
- Beide Offline-Schritte laufen über den vorhandenen auditierten Ausstellerweg (`pki.ca-*`/`pki.issue-*` mit dem Zertifikatsdigest).
- Server: `client_issuer` (`request_dir`, `identity_file`, `certificate_file`) verlangt verwaltete Identitäten. Beim Start prüft der Server Profil, Laufzeit, Kette genau bis zu einer Wurzel aus `client_ca_file` (Profil `client-root-v1`) und dass der entschlüsselte Schlüssel zum Zertifikat gehört. Jeder Fehler verhindert den Start.
- `Intermediate.IssueClient` signiert nur clientAuth-Blätter für einen bereits geprüften öffentlichen Schlüssel, höchstens 24 Stunden (Identitätsvertrag; für Rechner stellt `IssueAgent` seit dem [27. Dezember](2026-12-27-agent-certificate-lifetime.md) 30 Tage aus), nie über das Ende der Zwischen-CA hinaus; das Blatt wird mit der Zwischen-CA als Kette ausgegeben. Die Identitätsentscheidung bleibt beim Aufrufer (Stufe 4).
- Das bisherige einstufige Profil bleibt unverändert gültig; der alte Aussteller lehnt das neue Wurzelbündel ab.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Vertrauen aller mTLS-Clients (Agenten, API, Zeuge).
2. Vertrauensgrenzen: Wurzelschlüssel nur offline (Rettungsbündel); Zwischen-CA-Schlüssel nur auf der Appliance, versiegelt an deren Dienstidentität.
3. Angreifer/Fehler: Ein kompromittierter Server kann bis zum Ablauf der Zwischen-CA Clientblätter ausstellen. Diese tragen aber keine Rolle: Rechte kommen nur aus dem Identitätszustand, und ein neuer Fingerabdruck wirkt erst nach Bindung im Zustand (Stufe 4). Er kann keine weitere CA erzeugen (pathlen 0, geprüft) und keine Serverzertifikate (EKU nur clientAuth).
4. Rechte und Secrets: age-versiegeltes PKCS#8, Entschlüsselung nur im Speicher; keine Schlüssel in Ausgaben (geprüft).
5. Datenerhalt: keine Auswirkung auf Backups oder Jobzustand.
6. Wiederherstellung: Bei Verlust oder Kompromittierung der Zwischen-CA stellt die Wurzel offline eine neue aus; die alte wird durch Ablauf und Austausch unwirksam.
7. Gegenmaßnahmen und Alternativen: Namensbeschränkungen sind für Clientblätter ohne Namen wirkungslos und wurden nicht verwendet.
8. Restrisiken:
   - Es gibt keinen CRL-/OCSP-Widerruf der Zwischen-CA. Bis zum Austausch begrenzt nur die Zustandsbindung den Schaden; ein Austausch verlangt das Entfernen der Wurzel oder eine neue Wurzel.
   - Ein Agent, der länger als 30 Tage aus war, braucht eine neue Einladung.

## Nachweis und Freigabe

- `internal/pki`: `TestTwoTierRootSignsApplianceIntermediate` (falsche Identitäten, fehlende Wurzel, Ablauf, 24-Stunden-Grenze, schwacher Schlüssel, Kette über `VerifyClientPEM`, pathlen 0 verhindert eine Unter-CA).
- `urbackupos-server`: `TestTwoTierPKICommands` (Audit mit Digest, keine Secrets in der Ausgabe, ohne Audit keine Wurzel).
- `internal/server`: `TestClientIssuerMustChainToConfiguredRoots`.
- Offen: Lauf auf der .68, Einrichtung im Labor, Stufe 4 (Ausstellung im Betrieb).
