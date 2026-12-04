# Ersatz des TUF-Trust-Roots des nativen Entwicklungskanals

> **Hinweis (4. Dezember 2026):** Seit dem Umzug am 3. Dezember 2026 liegen Updatequelle und Secret `DEVELOPMENT_TUF_KEYS` auf GitHub (Repository-Secret, Releases `dev-N`); die Gitea-Angaben unten beschreiben den damaligen Stand. Siehe [CI/CD-Architektur](../development/ci-cd-architecture.md).

Stand: 15. November 2026. Verantwortlich: Hermes Agent (Auftrag Justus); Review durch die Full-CI-Signierung und die erste erfolgreiche Publikation. Status: **angenommen** — nachgewiesen mit Run 120 auf Gitea (15. November 2026): Gate grün, Signierung mit dem neuen Root erfolgreich, Tag `dev-113-2c5faa5412a7` zeigt exakt auf den geprüften Commit, Prerelease mit zehn Assets veröffentlicht. Betroffen: nativer Entwicklungskanal (`urbackupos-check`/`urbackupos-update`, TUF-Vertrauenskette, `deploy/updates/development-root.json`, Repository-Secret `DEVELOPMENT_TUF_KEYS`). Anforderungen: REQ-OPS-001/002/004; SEC-001/003/006/008/011/018/020/021. Vorherige Entscheidung: [Nativer Entwicklungskanal](../development/2026-10-25-development-updates.md).

## Kontext und Auslöser

Nach der Gitea-Migration existiert das Repository-Secret `DEVELOPMENT_TUF_KEYS` auf der Gitea-Instanz nicht (die Instanz hat keine Actions-Secrets); der tägliche Full-CI-Lauf scheitert daher fail-closed an der Signierung (Run 108 und 112: „Sign complete development feed" mit leerem `ONLINE_KEYS`, Publish bleibt übersprungen — keine unsignierte Veröffentlichung). Der frühere Schlüsselbestand (drei Onlinekeys und Offline-Rootkey) wurde ursprünglich über einen externen KI-Dienst erzeugt und ist nach Nutzerangabe verloren; weder die Sandbox-VM noch lokale Backups enthalten eine Kopie.

## Optionen und Entscheidung

1. Alte Keys wiederherstellen (ChatGPT-Verlauf, lokale Backups): geprüft, nicht vorhanden. Die alten Keys transitieren zudem einen externen Dienst — aus Sicherheitsgründen verworfen, selbst wenn sie auffinden würden.
2. Signierte TUF-Rootrotation: erfordert den alten Root-Privatkey zum Gegenzeichnen — ohne ihn technisch unmöglich.
3. **Gewählt: neuer Trust-Root** mit dem projekt-eigenen Werkzeug auf kontrollierter Maschine: `urbackupos-release init` (ed25519-Satz für root/targets/snapshot/timestamp, Rootgültigkeit 365 Tage) auf der Sandbox-VM (Linux, Go 1.27.4). Neuer öffentlicher Root ersetzt `deploy/updates/development-root.json`; das Secret wird als Gitea-Repository-Secret `DEVELOPMENT_TUF_KEYS` (Inhalt `online-keys.key`) vom Nutzer eingerichtet; der Offline-Rootkey wird unmittelbar extern (Passwort-Manager) gesichert und die lokale Kopie nach der Übertragung entfernt.

Da keine bestehenden Installationen existieren (Nutzerbestätigung 15.11.2026), entsteht kein Übergangszustand für Installer; die Root-Pinning-Ablehnung des Updaters trifft keine aktive Umgebung.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Development-Feed-Metadaten und zehn digestbenannte Assets synthetischer Entwicklungsprogramme; keine Nutzdaten, keine Produktbackups.
2. **Vertrauensgrenzen:** Updatequelle ist das private Gitea-Repository. Der Installer pinnt den Bootstrap-Root per SHA256 bei der ersten Nutzung und lehnt jeden anderen Root ab (`internal/updates/client.go`: „update bootstrap differs from initialized trust") — ein stiller Rootwechsel ist ausgeschlossen; der neue Root gilt nur über den ausdrücklichen Bootstrap.
3. **Angreifer/Fehler:** Eine kompromittierte Updatequelle kann ohne die Onlinekeys nicht signieren (fail-closed in der CI nachgewiesen). Ein Angreifer mit Zugang zum externen KI-Dienst könnte höchstens den ALTEN Root signieren — mit dem Ersatz ist der alte Root ungültig und der neue Kanal nicht betroffen. Manipulierte Feeds scheitern an der TUF-Verifikation; falsche Buildidentität wird abgelehnt.
4. **Rechte und Secrets:** Das Secret existiert ausschließlich als Gitea-Repository-Secret und wird in der CI nur in eine owner-only-Datei in `$RUNNER_TEMP` geschrieben (trap löscht sie). Keine Schlüssel in Chat, Terminalausgabe oder Logs. Der Offline-Rootkey verlässt die kontrollierte Maschine nur in den Passwort-Manager des Nutzers. Widerruf = künftige Rootrotation — jetzt mit erhaltenem Rootkey möglich.
5. **Datenerhalt:** Versionsnamen `dev-<run_number>-<commit>` und die Draft-zuerst-Publikation sind unverändert; der Kanal bleibt entwicklungsspezifisch ohne Produktanspruch.
6. **Wiederherstellung:** Geht der neue Rootkey erneut verloren, wiederholt sich dieses Verfahren; deshalb ist die externe Sicherung verpflichtender Teil der Umsetzung.
7. **Gegenmaßnahmen/Alternativen:** Fail-closed-Signierung (nachgewiesen), Root-Pinning im Installer, Schlüsselerzeugung ausschließlich mit projekt-eigenem Werkzeug auf kontrollierter Maschine — die Alternative „Schlüsselerzeugung über externe KI-Dienste" wurde wegen der Secret-Weitergabe an Dritte verworfen.
8. **Restrisiken:** Die Onlinekeys liegen verschlüsselt verwaltet beim Gitea-Server (wie jedes CI-Secret); der Offline-Rootkey muss extern gesichert werden, sonst wiederholt sich der Verlust; der Root läuft nach 365 Tagen ab — Verlängerung/Renewal ist ein separater, dann zu dokumentierender Schritt.

## Nachweis und Freigabe

Init auf der Sandbox-VM (Linux, Go 1.27.4) am 15. November 2026; Fingerabdruck des öffentlichen Roots: `381d4ab8a576c7ccc55247cfab4a6ad778c7f0b257f979875c8743e76b7690e6`. Freigabekriterium für „angenommen": erfüllt — Run 120 (Gate grün, Signierung, Tag `dev-113-2c5faa5412a7` am geprüften Commit, Prerelease mit zehn Assets).
