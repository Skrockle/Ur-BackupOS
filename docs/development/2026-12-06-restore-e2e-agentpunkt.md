# Restore Ende zu Ende: Agentenpunkt auf der Labor-VM

6. Dezember 2026. Der Backup-Punkt `agentrun-1` (Agent `agent-test-buildhost`, Quelle `test-buildhost`, Ziel `test-lokal`, siehe [Agentenlauf](2026-12-06-agent-lab-run.md)) wurde auf der Labor-VM .173 über das Produkt wiederhergestellt: Server mit restore-only-Bindung ([Entscheidung](../architecture/2026-12-03-agent-point-product-restore.md)), `POST /api/v1/restores/preview` und `POST /api/v1/restores`, Ziel eine frische exklusive Box unter `restore-target`.

## Ergebnis

- Job `restore-e2e-3` wurde nach rund 18 s `succeeded`. Die Box ist gegen die Quelle (ohne den erwarteten Ausschluss `cache/`) identisch: 3 Dateien, 90139 Bytes, 2 Verzeichnisse. Je Eintrag gleich: Modus, uid:gid, mtime auf die Nanosekunde (auch Boxwurzel und `docs`) und vollständige sha256.
- Idempotenz: dieselbe Anfrage (gleiche ID, gleicher Inhalt) lieferte 202 mit derselben ID, der Job blieb `succeeded`, es entstand keine zweite Box.
- Offen: Web-Oberfläche (Restore-Seite) auf diesem Lauf nicht geprüft; Agentenzertifikat nur 12 h gültig.

## Befunde

1. **Produktweg fehlte:** `agent-provision` legt jetzt Restore-Ziel, Zielregistry und den fertigen `local_jobs`-Abschnitt (restore-only) an; neuer Befehl `local-jobs-init` legt die native Laufzeit des Restore-Owners einmal an (Details im [Provisionierungsdokument](2026-12-06-agent-provision.md)). Laufzeit- und Scratch-Verzeichnis dürfen vorher nicht existieren.
2. **SELinux-Label:** Der Restore verglich die Extended Attributes von Boxwurzel und Zielknoten exakt mit der Quelle, auch `security.selinux`. Auf Hosts mit SELinux vergibt die Host-Policy das Label jedes neuen Knotens, das Label des Client-Originals ist fremd. Beide Prüfungen (Wurzel-Metadaten, Verifikation der Zielknoten) ignorieren jetzt ausschließlich `security.selinux`; jedes andere Attribut bleibt exakt gefordert, `user.`-Attribute werden weiter gesetzt. Diese Lockerung gehört in die Sicherheitsprüfung.
3. **Hängender Restore:** Bricht ein Restore nach der Wurzelprüfung ab, bleibt der Job `reconciling`, hält die Sperren für Quelle, Ziel und Restore-Ziel (auch Backups des Plans sind dann gesperrt) und kann nicht erneut laufen. Ein Operator-Weg zum Schließen fehlt. Direktes Setzen auf `failed` per SQL verwirft der Server beim Öffnen des Zustands. Zusätzlich lehnt das Start-Inventar jede Box `restore-<id>` ohne Journal und ohne Job als Waise ab; im Labor mussten Zeilen, Journal und Box von Hand entfernt werden (Sicherung vorhanden). Das braucht einen Produktweg.
4. **Fehlerursache unsichtbar:** Fehler nach der Reservierung werden zu `ErrUncertain` zusammengefasst, das Journal nennt die Ursache nicht. Für den Betrieb fehlt eine Diagnosemeldung.
5. Der Server fiel nach einem Restore-Abbruch fail-closed in eine Neustartschleife (`local job inventory failed`), solange der Zustand unklar war.
