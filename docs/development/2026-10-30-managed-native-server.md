# Nativer Transport am dauerhaften Serverowner

30. Oktober 2026, AP03/#13 und AP04/#14 mit Restore-Nachweis für AP08/#17. Getestet auf Rocky10; keine VM-.173-/Betriebs-/v1-Abnahme.

## Anschluss

`server.NewWithReceiver` übernimmt ausschließlich den bestehenden opaken gepinnten Empfangsprozessowner. Keine freie Socketadresse und keine neue öffentliche JSON-/CLI-Aktivierung. Normales `server.New` bleibt beim bisherigen Umfang. Der neue interne Anschluss verlangt verwaltete Identitäten, vorhandenen aktiven State und gültige Source-/Repository-/Policyzuordnung mit lokalem Ziel. Daten-/Runtimeverzeichnisse dürfen weder State noch bekannte Server-/Client-CA-/Audit-Trustdateien enthalten oder überlappen. Auditclient-Trustpfade stammen aus dessen bereits validierter Konfiguration; keine zweite ungeprüfte Dateileselogik im Gateway.

Anfragen laufen über den tatsächlichen bestehenden TLS-1.3-/Loopback-Server und dessen bei jeder Anfrage frisch geprüfte SQLite-Identität. Noch nicht aufgenommene, widerrufene und fremde Agenten erhalten keinen Repositoryzugang. Bootstrap-Administratoren werden nicht zu Agenten und erhalten keinen rohen Repositoryzugriff. Clientheader ersetzen keine Sourcebindung. Die native Transportaktion ist von Verwaltungs-/Restoreberechtigungen getrennt. Origin-/Browser-Fetch-Kontext wird entsprechend dem bestehenden Agentenvertrag vor Weiterleitung abgewiesen.

Ein gültiger nativer Request bekommt nach Scope-/Objekt-/Budgetprüfung ein begrenztes längeres Lese-/Schreibfenster; die kurzen Verwaltungs-/Headergrenzen bleiben für andere Requests erhalten. Elterncancel, Gateway-Close und Receiververlust bleiben Fehler. Unerwarteter Receiververlust beendet den gemeinsamen Server mit explizitem Fehler; ein bereits ausgefallener Receiver kann keinen Listenerbetrieb starten. Geordnetes Schließen cancelt HTTP/Gateway, bestätigt den nativen Stop und schließt State. `backup_ready` bleibt false: Upload/Transport allein ist kein verifizierter Jobabschluss.

## Tatsächliche native Integration

Die opt-in-Probe verwendet den echten `server.Server`, bestehenden verwalteten Store und tatsächlichen rest-server-Prozessowner. Schritte: persistente gepinnte Agenteneinladung, abgewiesener Zugriff vor Aufnahme, tatsächliche Aufnahme über die bestehende Agenten-API, scoped Repositoryzugriff, Fremdrepository und Administrator-Rohzugriff abgewiesen. Unverwalteter Modus, falsche Policybindung, ungestarteter Receiver und Trustmaterial innerhalb des nativen Datenroots werden vor Betrieb abgewiesen. Abgelehnte Konstruktion übernimmt nicht den Receiver des Aufrufers.

Danach Sicherung von 262 synthetischen Dateien / 264 Manifesteinträgen über restic → tatsächlichen mTLS-Server → Gateway → nativen Receiver. Originalquelle umbenannt; Restore über denselben Pfad in neues Ziel, SHA256/Größe/Typ/Modus/mtime/user-xattr/Hardlink/Symlink identisch. Administrator widerruft anschließend den Agenten über die bestehende persistente API; erneute native Anfrage auf derselben nachweislich wiederverwendeten TLS-Verbindung scheitert. Receiverstop wird als Serviceausfall erkannt, vollständiger nativer Inhaltscheck des Bestands bleibt erfolgreich.

Alle Secrets/Zertifikate entstehen ausschließlich im isolierten Test. Das bestehende Server-TLS-Dateiprofil verwendet dabei eine private synthetische Schlüsseldatei außerhalb Quelle, Repository und Runtime; sie wird mit dem Testverzeichnis entfernt. Native Clientkey-/Passwortübergabe weiterhin per anonymem Descriptor. Kein realer Schlüssel und kein Produktionsdatum; kein Hostdienst, Mount oder Stromsparaufruf.

## Korrektur des Dedup-Nachweises

Die erste Gesamtprüfung zeigte eine echte Fehlannahme im Laborassert: natives `data_added` umfasst sowohl Dateidaten als auch Baum-/Verzeichnismetadaten. Bei geänderter Vorfahrenverzeichnis-Metadatenzeit kann dieser Wert steigen, obwohl keinerlei neue Dateidaten gespeichert werden. Ein deterministischer echter Regressionstest ändert ausschließlich das eigene synthetische Vorfahrenverzeichnis und scheiterte zuerst: 0 neue/geänderte Dateien, 0 Datenblöcke, 9 Baumblöcke, 4431 zusätzliche unkomprimierte Metadatenbytes.

Die Prüfung trennt jetzt native Daten-/Baumblöcke und verlangt für unveränderte Dateidaten gleichzeitig 0 neue Datenblöcke, 0 neue/geänderte Dateien, vollständigen Unmodified-Zähler sowie identische logische Datei-/Bytezahlen. Neuer Dateiblock oder widersprüchliche Zähler scheitern weiter. Inhalts-/Metadaten-/Restorevergleiche und Teiländerungsprüfung bleiben bestehen. Keine Engineflags zum Ignorieren von ctime oder Metadaten ergänzt. Historische gemessene 0-Byte-Läufe bleiben ihre tatsächlichen Nachweise; sie sind kein allgemeines Versprechen über Verzeichnis-/Snapshotmetadaten.

[RED/GREEN-Nachweis](evidence/2026-10-30-native-metadata-regression.txt). Die offiziellen nativen JSON-Zähler sind in der [versionierten Implementierung](https://github.com/restic/restic/blob/v0.19.1/internal/ui/backup/json.go) und die Summe von Datei-/Baumgröße in der [Archiver-Summary](https://github.com/restic/restic/blob/v0.19.1/internal/archiver/archiver.go) definiert.

## Prüfstand und nächste Integration

Vollständige erneute Race-/Native-Gesamtmatrix bestanden: native Gruppe 125,840 Sekunden, State 52,716 Sekunden und alle weiteren Pakete erfolgreich. [Paketresultate](evidence/2026-10-30-managed-native-server-race.txt), [neuer tatsächlicher nativer Bericht](evidence/2026-10-30-restic-ubos1-rocky10.json). Vet/Format und Cross-Builds Windows/amd64 sowie macOS/arm64 bestanden; kein nativer Plattformnachweis daraus. [Aktueller Quell-Schwachstellenscan](evidence/2026-10-30-managed-native-server-vulnerabilities.txt): keine bekannten betroffenen Symbole, ein nicht aufgerufener Modulbefund weiterhin sichtbar.

Noch offen: öffentliche sichere lokale Konfigurations-/Bedienintegration, dauerhafte Agentauftrag-/Secret-/Commitsteuerung und Job-/Restorebedienung. Die native Sicherung in diesem Transporttest wird durch das Labor gestartet; daraus entsteht kein produktiver Joberfolg in SQLite. Ebenso offen bleiben VM 192.168.1.173, physische Trennung, passende Plattform-/ACL-/Mount-/Ausfall-/Dauerbetriebs-/Sicherheitsabnahmen sowie die vor Jobstart gesperrte GitHub-CI. Arbeitspakete offen lassen.
