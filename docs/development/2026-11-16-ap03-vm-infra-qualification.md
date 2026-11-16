# AP03: Infrastrukturqualifikation auf der Appliance-VM

Am 16. November 2026 wurde der gebaute Server aus Repositorybasis `48be33c` als echter Dienst auf **ur-backupos-dev / 192.168.1.173** betrieben und der vollständige Identitäts-Zertifikatsbetrieb über getrennte Hosts qualifiziert. AP03 [#6](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/6); REQ-CLIENT-001, REQ-OPS-003; SEC-004/006/007/008. [Bereinigter Bericht](evidence/2026-11-16-ap03-vm-infra.json). Dies ist eine infrastrukturelle Qualifikation auf einer echten Hostinstanz; kein Produktfreigabe- oder Backupbereitschaftsnachweis.

## Betriebsumgebung (echte Hostinstanz)

- Serverdienst als systemd-Unit `urbackupos-server-ap03.service` (`Restart=on-failure`, `NoNewPrivileges`, `PrivateTmp`), Binary aus Basis `48be33c` meldet exakt diesen Commit mit `modified=false`.
- Rechtergetrenntes, unprivilegiertes Dienstkonto `urbackupos-svc` (uid 994, `nologin`); State-Dateien ausschließlich 0600 im Konto, privates Verzeichnis 0700.
- **LUKS2-State:** dedizierter LUKS2-Container (Version 2, UUID `59906fbd-e6d1-4998-bdd3-06a82bdcf3f7`, Kernel-dm-crypt, Schlüsseldatei 0600 root), XFS darin, gemountet unter `/srv/ubos-ap03-state`; Server-State darin initiiert (Schema 14). Das bestehende RustFS-Acht-Platten-Set (vdb–vdi, EC:2) wurde nicht angetastet.
- **Getrennte Hosts auf dem Draht:** der Server nimmt bewusst nur explizite Loopback-Adressen an (fail-closed im Config-Contract); der Client lief vom getrennten Sandbox-Host (192.168.1.68) über einen SSH-Tunnel zum Appliance-Loopback. TLS läuft Ende-zu-Ende mit echten Zertifikaten — der Tunnel ist Transport, kein Vertrauensumgehung.
- Server-TLS-Zertifikat: CN `localhost`, SAN `DNS:localhost, IP:127.0.0.1`, ServerAuth, 30 Tage, ausgestellt von der synthetischen Lab-CA.

## Echter Offline-PKI-Betrieb

Ausgestellter Issuer-Audit-State (eigener State, Schema 14), age-X25519-Authority-Identität (0600), CA-Anlage über `pki-ca-init` (`ca.pem` + `ca-key.age`, ECDSA P-256, MaxPathLenZero, Schlüssel nur als Standard-PKCS#8-in-age-Datei). Admin- und Agenten-Clientzertifikate über `pki-request`/`pki-issue` (ClientAuth EKU, digitale Signatur, 12 Stunden). **Der private Agentenschlüssel verließ den Client nie** (`client-key.age` blieb auf dem Client-Host); die Ausstellung lief über die öffentliche CSR.

## Tatsächliches Betriebsergebnis

Der qualifizierte Betrieb (Commit-Test `internal/nativelab/ap03_vm_infra_test.go`, Opt-in per Umgebungsvariablen, Lauf 0.04 s, zweistufig reproduziertes Rezept) bestand vollständig:

- ✓ Administrator-Status über den Tunnel mit CA-geprüftem Clientzertifikat (positiv).
- ✓ Aufnahme mit dem Einladungstoken: der live geprüfte TLS-Schlüsselbesitz bestimmt den Fingerprint; Aufnahme und Tokenverbrauch atomar (positiv).
- ✓ Replay desselben Tokens abgewiesen (negativ).
- ✓ Authentifizierter Identity-Read (positiv).
- ✓ Rotation auf eine neue Zertifikatsbindung vorbereitet; der neue TLS-Schlüsselbesitz verbrauchte die Rotationseinladung (positiv).
- ✓ Die alte Bindung ist nach der Rotation zurückgezogen (negativ).
- ✓ Permanenter Widerruf durch den Administrator (positiv); die widerrufene Identität wird abgewiesen (negativ).

## Befund: Doku/Code-Abweichung bei Objektexistenz

Die Bedienungsdokumentation verlangt bestehende Quelle- und Repositoryobjekte vor der Agentenaufnahme; das Schema erzwingt dies über Fremdschlüssel (`identity_sources.source_id REFERENCES sources(id)`, `identity_repositories.repository_id REFERENCES targets(id)`). Es gibt keinen CLI-/API-Pfad für die Anlage; der Lab-Seed [`tools/qual-ap03-seed`](../../tools/qual-ap03-seed/main.go) legt beide über den gemeinsamen auditierten `CreateConfiguration`-Owner (`LocalVaultCaller`) an. Lab-only: kein Produktadapter, keine Netzautorität.

## Grenzen (Residualrisiken, ausdrücklich offen)

- Beide Hostinstanzen teilen denselben Tower als Hypervisor-Basis; die Qualifikation belegt **keine physische Trennung**, keinen physischen Stromausfall und kein reales HDD-Versagen (#36 bleibt eigene Freigabe).
- LUKS-Auto-Open beim Boot ist nicht konfiguriert: der State wird manuell geöffnet und gemountet; der Dienst startet erst danach.
- Die Signierschlüssel der Authority liegen im Root-Privatverzeichnis der Appliance; Schlüsselrettung/externe Rotation bleibt AP20/AP21.
- Einladungstoken 10 Minuten, Zertifikate 12 Stunden; das Admin-Material ist synthetisches Labmaterial (0600-Dateien).
- Der Tunnel-Transport ist Teil des Labors; eine LAN-Anbindung des Servers wäre eine eigene Konfigurations- und Firewallentscheidung.
