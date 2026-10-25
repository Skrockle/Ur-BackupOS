# Sicherheit melden

Dies ist ein Entwicklungsprojekt ohne produktionsfreigegebene Backup-Appliance. Keine Version hat bereits eine vollständige Sicherheits-/Restorefreigabe; siehe [Anforderungen](docs/security/security-requirements.md).

Sicherheitsprobleme vertraulich an den Repositoryinhaber über GitHubs private Sicherheitsmeldung melden, sofern im Repository aktiviert. Falls diese Funktion nicht verfügbar ist, zuerst einen privaten Kontakt zum Repositoryinhaber herstellen. Keine Exploitdetails, Nutzdaten, Schlüssel oder Zugangsdaten in öffentliche Issues oder CI-Logs stellen.

Ein Bericht sollte betroffenen Commit, synthetische Reproduktion, Auswirkung auf Daten/Identitäten und erforderliche Voraussetzungen enthalten. Keine fremden Systeme oder produktiven Backupziele als Reproduktion verwenden.

Abhängigkeiten und Go-Werkzeugkette werden geprüft aktualisiert. Ein bestandener Schwachstellenscan ist kein vollständiges Sicherheitsaudit. Entwicklungsartefakte dürfen keine gesunden Sicherungen überschreiben oder als Produktupdate installiert werden.
