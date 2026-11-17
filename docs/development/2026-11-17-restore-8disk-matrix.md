# #36-Teilplan: Restore nach Stromausfall und zwei HDD-Ausfaellen (8er-RustFS-Set)

17. November 2026, #36 (AP14/AP21). Elternpakete #17 und #25; Roadmap #30. Anforderungen: REQ-STOR-001, REQ-STOR-002, REQ-STOR-003, REQ-STOR-004, REQ-RESTORE-001, REQ-RESTORE-002. Sicherheit: SEC-009, SEC-012, SEC-020, SEC-021. Grundlage: [Entscheidungsvorlage RustFS-Primarspeicher](../architecture/2026-11-14-rustfs-primary-storage.md) und [8er-Set-Nachweis](2026-11-14-rustfs-8disk-set.md). Status: Kriterien 1 und 3 belegt, Kriterium 2 teilweise (1 von 28 Paaren), Kriterium 4 als physisches Gate offen. Keine Produktfreigabe.

## Gepruefter Stand (17.11.2026, VM ur-backupos-dev, 192.168.1.173)

- **Kriterium 1 belegt (14.11., Kommentar 468):** 8x LUKS2/XFS (vdb-vdi), verifizierte Mountidentitaet, EC:2. **Wiederholte Verifikation (17.11.):** alle 8 Platten per blkid als die Lab-vdisks identifiziert (Label `ubos-lab-<d>`, 20 G, Systemplatte vda unberuehrt); je Platte LUKS-UUID <-> Label <-> Mapper <-> XFS-UUID <-> Mountpoint-Quelle konsistent; Set-Positionen 0-7 = vdb-vdi (je Platte `xl.this` konsistent mit `sets[0]` der Deployment); Admin-API: `onlineDisks: 8, offlineDisks: 0, standardSCParity: 2, rrSCParity: 1, totalSets: [1], totalDrivesPerSet: [8]` (EC:2 = K6/M2); restic-Repo `ubos-lab-restic` intakt (6 Snapshots inklusive der Nov-14-Baselines 73001275 und 7aa03167); TLS-Verankerung = Lab-CA (CN `Ur-BackupOS Lab CA (synthetic)`), auf der VM unter `/opt/ubos-lab/rustfs/certs/ca.pem`.
- **Kriterium 3 belegt (14.11., Kommentar 478):** Stromunterbrechung vor und nach Snapshot-Commit; Neustart-Abgleich belegt. Kein neuer Lauf ohne Codeaenderung.
- **Kriterium 2 teilweise (14.11., Kommentare 473/492):** Einzelausfall (vdb, Position 0) und Paar (vdd+vdg, Positionen 2+5) mit Kaltstart, Ersetzung, Heal und Restore gemessen; 27 der 28 Paare offen.
- **Kriterium 4:** physische Ausfalltests auf isoliertem Testhost - offenes Gate (Nutzerbeschluss); hier nur der Plan.

## Restarbeit Kriterium 2: 28-Paar-Ausfallmatrix

Ziel: alle C(8,2) = 28 Paare von Set-Positionen abdecken. Je Paar (i, j):

1. **Vorzustand:** Set 8/8 online, restic-Repo pruefbar; frischer restic-Snapshot mit paarspezifischen synthetischen Daten und ein SigV4-Testobjekt (Commit vor der Stoerung).
2. **Kaltstart mit fehlenden Platten:** RustFS gestoppt; beide LUKS2-Container geschlossen und ausgehaengt; VM-Neustart; Serverstart mit ausschliesslich den 6 gemounteten Pfaden -> erwarteter fail-closed-Abbruch (`InconsistentDisk`), je Paar belegt.
3. **Ersetzung beider Slots:** frischer LUKS2-Container mit gleichem Label und Keyfile, XFS, Mount; `format.json` aus derselben Deployment mit `xl.this` = Set-Positions-UUID des jeweiligen Slots (aus `sets[0]` einer gesunden Platte abgeleitet, programmatisch, nicht handkopiert).
4. **Heal:** Serverstart mit 8 Pfaden -> 8/8 online; Rekonstruktion auf den frischen Slots aus den 6 verbliebenen Drives (K=6/M=2-Grenzfall) gemessen.
5. **Restore:** `restic check` (Metadaten), Restore des Paar-Snapshots byteidentisch (SHA256 je Datei), SigV4-Testobjekt bytegleich.

**Ausfuehrung:** automatisierter Treiber auf der VM (root SSH), Zustandsdatei je Paar; der Treiber resuemiert nach jedem Neustart. **Mechanik-Anmerkung (getrennt dokumentiert):** der Hypervisor-Entzug der vdisks (Zyklen 1-2 vom 14.11., von Hand ausgefuehrt) wird durch das Schliessen der LUKS2-Container ersetzt - serverperspektivisch identischer Zustand (6/8 gemountete Pfade, leere Mountpoint-Verzeichnisse auf der Systemplatte vda). Der fail-closed-Befund bei echtem Entzug ist positionsunabhaengig in beiden Zyklen belegt und wird je Paar mit der LUKS-Schliessung reproduziert. Renumbering-Effekte betreffen nur Devicenamen; die on-disk LUKS-Labels sind die stabile Identitaet. Kriterien-2-Resultate sind virtuelle Nachweise auf der Lab-VM; physische Resultate (Kriterium 4) bleiben getrennt.

**Sicherheitsvoraussetzungen (verifiziert):** verifizierte Zielidentitaet aller 8 virtuellen Platten (oben) vor jedem Formatier-/LUKS-Schritt; keine Tower-/Host-Platten und keine fremden Daten im Umbau; ausschliesslich synthetische Daten; fremde Labor-Ressourcen (adapter-/qual-Buckets aus #35, src1/src2) bleiben unangetastet - der Heal rekonstruiert deren Shards; Zugangsdaten und LUKS-Keyfile 0600 auf der VM, keine Secrets in Logs oder Artefakten.

## Kriterium 4: physischer isolierter Testhost (offenes Gate)

Nicht ausgefuehrt; Nutzerbeschluss noetig. Plan fuer die Spaetere Ausfuehrung:

- Isolierter Testhost mit 8 physischen Platten, RustFS-1.0.5-Pin (`deploy/backends/rustfs-1.0.5-ubos.1.json`), EC:2-Storage-Class.
- Kaltstart mit fehlenden physischen Platten, Ersetzung, Heal und Restore je getestetem Paar; Stichprobe oder vollstaendige Matrix nach Beschluss.
- Trennung der Nachweise: die virtuelle Matrix (dieses Dokument, Lab-VM) und die physischen Resultate werden getrennt dokumentiert; kein gegenseitiger Ersatz.

## E2E-Abhaengigkeiten (nicht still als erledigt behandeln)

- #33 (Rocky-Appliance-Image) in Arbeit: 1 von 4 Abnahmekriterien geprueft; Bündeln und Bootpfade offen.
- #34 (A/B-Update und Rollback) offen: alle Kriterien offen.
- #35 Beta-Gate geschlossen (produktiver Provisionierungslauf am Adapterpfad, CI 166); die physische Ausfallmatrix bleibt separates Hardware-Gate.
- Die Ende-zu-Ende-Abnahme von #36 baut auf deren Stand auf und bleibt offen, bis diese Pakete ihre Nachweise erbracht haben.

## Nachweise und Freigabe

- Nach Fertigstellung der Matrix: Erweiterung des 8er-Set-Nachweisdokuments mit der Paartabelle (28 Zeilen), Evidenzdatei unter `docs/development/evidence/`, Issue-Kommentar mit verifizierten Punkten.
- Issue #36 bleibt offen: Kriterium 4 (physisches Gate) und die E2E-Abhaengigkeiten bleiben offen; keine Produktfreigabe.
