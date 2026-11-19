# Vorläufiger RustFS-Patchstand für AP36

19. November 2026 · vorläufig entschieden · #36 · REQ-STOR-001–004, REQ-RESTORE-001/002, SEC-009/012/020/021.

## Kontext und Entscheidung

RustFS 1.0.5 kann die automatische Recovery eines Ersatzpaars als abgeschlossen melden, obwohl auf beiden Ersatzgeräten der IAM-Format-Shard fehlt. Der [A/B-Nachweis](../development/2026-11-19-ap36-clean-rebuild.md) trennt das vom erfolgreichen Restore. Weiterarbeit mit dem unveränderten Referenz-Pin würde diesen Fehler lassen; der manuelle Root-Heal-Kandidat würde einen zusätzlichen Eingriff verlangen. UR-BackupOS führt deshalb `rustfs-1.0.5-ubos.2` als temporären Entwicklungs-Pin für das isolierte AP36-Labor. `ubos.1` bleibt unverändert als historischer Vergleich und Rückfall; kein Updatekanal und keine automatische Installation werden umgestellt.

## Schutzwirkung und Grenzen

- Das Profil bindet Upstream-Commit, versionierten Patch, Quellbaum, Lockdatei und das tatsächlich getestete Binary. Dieses Debug-Artefakt ist weder ein Herstellerrelease noch ein reproduzierter oder signierter Produktbuild. Es bleibt auf internen Entwicklungsmaschinen; keine Fremdbeschaffung, keine Weitergabe an Produktionsappliances und keine neue Bibliothek im UR-BackupOS-Prozess.
- Die Reparatur verwendet den bestehenden automatischen Ersatzpfad und verlangt Readback je gebundenem Ersatz-Endpunkt. Kein Löschen des IAM-Objekts und keine Änderung an S3-Credentials, Clientrechten, Retention, Verschlüsselung oder restic-Format. Die Eignung ist nur für die geprüfte Einzel-Pool-/Einzel-Set-Konfiguration mit acht Laufwerken und EC:2 belegt. Keine automatische Provisionierung oder Schreibaktion aus dem Web-Frontend.
- SHA-256 und Größe vor Nutzung am unabhängigen Profil prüfen; bei Abweichung, unklarer Geräteidentität oder unvollständigem Heal gesperrt bleiben. Ein erreichbares Quorum oder `completed` allein ist kein Readback. Mount-, Schlüssel-, Netzwerk- und Portgrenzen des bestehenden Labors bleiben unverändert. Der bekannte Upstream-Provenanz- und Abhängigkeitsrest aus 1.0.5 wird nicht durch den Patch geschlossen.
- Beim Rückfall nur den verifizierten, gestoppten Labordienst auf `ubos.1` umstellen, dieselben gebundenen Mounts beibehalten und per 8/8, Shard-Inventur und `restic check --read-data` prüfen. Vor oder nach einem Abbruch keine halb initialisierten Ersatzgeräte erneut formatieren. Rückfall behebt die alte IAM-Lücke nicht; erneuter Plattenersatz mit `ubos.1` ist daher kein alternativer freigegebener Pfad.

## Nachweis und Ablösebedingung

Die versionierte Prüfroutine verifiziert Patch und Basisquellen gegen den erwarteten Quellbaum oder das vorhandene Binary gegen den Pin. Der gepinnte Debug-Build bestand den RED/GREEN-Ersatztest, 1.034 Unit-Tests (3 ignoriert), beide Integrationsprüfungen und die virtuelle 28-Paar-Matrix mit automatischem Readback; daraus folgen weder echte Gast-Kaltstarts in dieser Matrix noch Stromverlust- oder Hardwarefreigabe.

Ein neuer Upstream-Tag ersetzt den Patch nicht allein anhand seiner Versionsnummer. Für RustFS 1.0.6 (`de9009d882644effc2628e777650025c3d8e7c65`, 15. November 2026 UTC) zeigte der Vergleich Änderungen an MRF, aber keinen gleichwertigen Nachweis für IAM-Shards auf beiden Ersatzpositionen. Vor Ablösung: Herstellerartefakt und Sicherheitsstand prüfen; fail-closed Start, automatische Reparatur beider IAM-Ziele und nativen Restore im isolierten Set erneut qualifizieren; Rückfallprofil bis zum Nachweis aufbewahren. Betriebsfreigabe erfordert zusätzlich die noch offenen AP36-Ausfallnachweise.
