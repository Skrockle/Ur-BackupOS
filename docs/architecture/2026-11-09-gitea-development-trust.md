# Neuer Vertrauensanker für Gitea-Entwicklungsupdates

## Kontext und Entscheidung

9. November 2026, vorläufig; Sicherheitsreview und Betriebsfreigabe offen. Betrifft REQ-OPS-001/002/004 und SEC-001/003/006/008/011/018/020/021. Der bisherige Entwicklungskanal und seine Vertrauensregeln sind in [der ursprünglichen Entscheidung](2026-10-25-native-development-updates.md) beschrieben. Der bisherige Offline-Schlüssel ist nicht verfügbar; laut Nutzer gibt es keine vorhandenen Installationen. Deshalb wird für einen künftigen Entwicklungsbootstrap ein neuer unabhängiger TUF-Root erzeugt. Dies ist keine Rotation bestehender Installationen. Alternativen sind Stillstand bis zum Auffinden des alten Schlüssels oder ein neuer Entwicklungsroot; letzterer ermöglicht einen neuen Bootstrap ohne Abschwächung der Signaturprüfung.

## Sicherheitsbewertung

Geschützt werden Updateprogramme, Vertrauenszustand und Signierschlüssel; Backupdaten, Backupformate und Restoreziele sind nicht betroffen. Gitea, Runner und Netz bleiben nicht vertrauenswürdige Transporte. Der neue öffentliche Root wird über den vertrauenswürdigen Bootstrap verteilt; vorhandene Installationen mit altem Root könnten ihn nicht automatisch übernehmen und dürfen nicht durch Löschen ihres Zustands umgangen werden. Der Root-Privatschlüssel bleibt außerhalb von CI, Repository und SMB-Freigabe in einem benutzergeschützten lokalen Verzeichnis; Online-Schlüssel sind getrennt. Die Rechte schützen nicht vor demselben kompromittierten Benutzer oder Hostadministrator. Eine geschützte externe Offline-Sicherung muss der Betreiber selbst einrichten; bei Schlüsselverlust ist ein späterer regulärer Rootwechsel unter Umständen unmöglich.

Die bestehenden gemeinsamen TUF-Prüfungen, Versionierung, Ablauf- und Fehlerbehandlung bleiben verbindlich. Abbruch, unvollständige Artefakte, unbekannter Signer oder fehlende Schlüssel dürfen nicht zur unsignierten Veröffentlichung führen. Keine Backup- oder Restoreoperation wird verändert. Der Aufbau einer automatisierten Signierung benötigt einen gesondert qualifizierten isolierten Signierweg; globale Runner mit Docker-Hostzugriff sind dafür nicht freigegeben. Ein aktiver Release oder Update wird durch diese Entscheidung nicht autorisiert.

## Nachweise und offene Punkte

Der Root und die getrennten Schlüssel wurden lokal mit dem vorhandenen Go-Publisher erzeugt. Verzeichnisrechte 0700 und Dateirechte 0600 wurden auf dem lokalen macOS-Dateisystem geprüft. Der neue öffentliche Root hat SHA-256 `6ab0fe761dd0449a8f69e5e1d3687aa25f1c5d952ed7c1b7e0a9aba17da28ce2`. Die alte öffentliche Version bleibt in der Git-Historie erhalten. Externe Schlüsselsicherung, unabhängige Sicherheitsprüfung, isolierte Signierung und tatsächlicher Ende-zu-Ende-Test auf Gitea stehen aus. Weder Produktfreigabe noch Wiederherstellungsnachweis folgen aus dieser Initialisierung.
