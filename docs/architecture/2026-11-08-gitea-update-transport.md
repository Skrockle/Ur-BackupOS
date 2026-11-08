# Gitea-Update-Transport: interner Baustein

Status: lokale Vorbereitung, nicht ausgerollt. Bezüge: REQ-OPS-001/002/004;
SEC-001/003/006/008/011/018/020/021. Die bestehende
[TUF-Entscheidung](2026-10-25-native-development-updates.md) bleibt gültig.

Für den Übergang kann die CLI den Gitea-Abrufbaustein mit `source: "gitea"`
ausdrücklich auswählen; ohne dieses Feld bleibt GitHub erhalten. Er bindet Host und Repository fest, wählt
unter begrenzten Releases die höchste veröffentlichte Entwicklungssequenz,
ignoriert Drafts und lädt nur inventarisierte Assetnamen über die feste
Gitea-Downloadroute. Größen, Namen, Token und Redirectziele bleiben begrenzt;
TUF-Prüfung und lokaler Rollbackowner werden nicht ersetzt.

Die bestehende GitHub-Quelle und vorhandene Konfigurationen bleiben bis
zur vollständigen Migration erhalten. Der neue Baustein ist keine Freigabe:
Privater Gitea-Download, Redirect-/Authentifizierungsverhalten am tatsächlichen
Server, vollständige negative Tests und die Übernahme der monotonen
TUF-Versionshistorie müssen noch nachgewiesen werden. Signierkeys dürfen nicht
an einen unqualifizierten Runner. Ein Docker-Socket im Job und unbekannte
Netzgrenzen schließen eine entsprechende Freigabe aus. CI-Erfolg oder ein
synthetischer HTTP-Test beweist weder diese Isolation noch ein Update.
Ein synthetischer End-to-End-Test reicht signierte TUF-Metadaten durch den
Gitea-Transport an denselben `Prepare`-Owner und weist die Ablehnung eines
abweichenden Releaseversionsnamens nach. Ein echter Serverlauf ersetzt er nicht.

Die private Konfiguration wählt mit `"source": "gitea"` den neuen Transport;
der bestehende `token_file`-Pfad muss absolut und geschützt sein. Ohne Tokenfile
liest die CLI für Gitea ausschließlich `GITEA_TOKEN`; GitHub verwendet weiter
`GH_TOKEN`. Das Beispiel bleibt deaktiviert. TUF-Root, Cache, lokale
Versionsuntergrenze und Rückfallzeiger dürfen zur Migration nicht gelöscht
oder zurückgesetzt werden. Ein nicht verfügbarer Feed blockiert das Update.
Auf Gitea sind die alten GitHub-Releasejobs explizit gesperrt. Ein neuer
manueller Draftpfad ist vorbereitet, bleibt jedoch ohne die explizite Variable
`GITEA_DRAFT_RELEASES_ENABLED=true` aus. Er lässt vollständige CI vorausgehen,
bindet den Git-Commit an ein exklusiv neu erstelltes Tag, prüft die vollständige
erwartete Dateimenge samt SHA256SUMS und lädt ausschließlich in einen Draft.
Kollisionen oder Teilfehler werden nicht automatisch bereinigt; ein vorhandenes
Tag wird nicht wiederverwendet. Echter API-/Berechtigungs- und Abbruchnachweis
stehen noch aus. Ein Draft ist kein signierter Updatefeed. Automatische
Gitea-Signierung bleibt gesperrt, bis Signierowner, Schlüsselzugriff und
Versionsübernahme qualifiziert sind.
