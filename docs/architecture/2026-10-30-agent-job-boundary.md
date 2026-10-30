# Agentauftrag und unabhängiger Jobabschluss

Status: vorgeschlagen, Sicherheitsentwurf vor Implementierung. AP05/#15 mit AP03/#13 und AP04/#14; REQ-ARCH-002, REQ-CLIENT-001/002, REQ-JOB-001/002, SEC-006/008/011/012/017/018.

Der tatsächliche verwaltete Servertransport b8c2e31 ist belegt. Die weitere Integration darf dessen Uploadberechtigung nicht mit einem Jobclaim oder erfolgreichen Backup gleichsetzen. Der vorhandene state.Outcome ist ausdrücklich ein interner vertrauenswürdiger Adapterbefund und wird niemals als Agenten-JSON übernommen.

## Verbindlicher Arbeitsumfang

1. Gemeinsames versioniertes typisiertes Auftragsprotokoll mit festen Operationen und begrenzten Feldern. Keine freien Shellargumente, Prozessumgebungen, Ziel-URLs, Dateisystempfade oder Rollen aus Agentenmeldungen. Lokale Dateiauswahl über vorab registrierte Quellprofile; Live-Dateikonsistenz nur ausdrücklich wählbar.
2. Agentidentität bei jeder Anfrage erneut gegen den vorhandenen Store prüfen. Claim nur für zugeordnete Source/Repository/Policy; vorhandene persistente Token-/Epoch-/Lease-/Locklogik bleibt maßgeblich. Kein Export eines allgemeinen internen Claims samt globaler Fähigkeiten.
3. Secretübergabe ausschließlich nach frischem Claim-/Scope-/Versions-/Auditnachweis aus dem bestehenden Vault. Keine Repositorypasswörter in URLs, Argumenten, Umgebung, allgemeinen Auftragsantworten, Statusmeldungen oder Logs. Benötigte Empfänger-/Schlüsselbindung vor erster Freigabe festlegen; keine eigene Kryptografie.
4. Agentstatus bleibt untrusted und getrennt von native Outcome. Native Ergebnisidentität, Vollständigkeitsbeleg und tatsächliche Quieszenz unabhängig abgleichen. Exit 3 oder bloßer Snapshot/HTTP-Erfolg niemals gesund. Fehlender Beleg nach möglichem Commit bleibt unbekannt.
5. Lokaler unabhängiger Helper-/Watchdog begrenzt Konsistenzoperationen und invalidiert Quellsitzungen bei Controller-/Verbindungsverlust. Keine wiederbelebte Freigabe nach Leaseverlust, kein verspätetes Freeze und kein stilles Locklösen.
6. Wiederholte Zustellung, falsche/abgelaufene Identität, verlorene Verbindung, verspäteter Bericht, Agent-/Controllerneustart, Commit vor Bericht und partielles Backup als Pflichtmatrix. Reale isolierte Sicherung/Restore durch dieselben gemeinsamen Pakete, kein zweiter Laborcontroller.

## Sicherheitsprüfung und noch zu entscheidende Punkte

Schutzgüter sind Quellkonsistenz, Schlüssel, vorhandene Punkte und dauerhafte Job-/Auditidentität. Ein kompromittierter Agent darf nicht fremde Quellen claimen, alte Kopien löschen oder mit erfundenem JSON Erfolg herstellen. Bereits gegebene Append-only-/Quoten-/TLS-Grenzen bleiben bestehen. Ein kompromittierter Quellhost kann seine Quelldaten manipulieren; keine Garantie wahrer Ursprungsinhalte daraus ableiten.

Vor produktiver Secretfreigabe müssen Empfängerbindung, lokale Secretablage/Rettung, Widerruf bereits laufender Operationen und unabhängiger Belegtransport konkret auf vorhandene Go-/Vault-/PKI-Primitiven abgebildet sein. Diese wesentlichen offenen Punkte sperren die betreffende Secret-/Ausführungsimplementierung bis zum ausgearbeiteten sicheren Pfad; sie sperren nicht die weiteren typisierten Protokoll-, Scope- und Negativtests. Kein Schema-/Backupformatwechsel nebenbei.

Abnahme bleibt das vollständige AP05-Ziel einschließlich Eigentümer/ACLs/xattrs/Links, lokalem Watchdog und nativen Fehler-/Restoretests. Linuxnachweis ist keine Windows-/QNAP-Freigabe; QNAP bleibt v1-Pflicht. VM .173 und physische Betriebsabnahmen bleiben offen. Das Ziel bleibt volle v1, keine Freigabe aus diesem Entwurf.
