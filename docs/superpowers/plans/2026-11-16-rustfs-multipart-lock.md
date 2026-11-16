# #35: Multipart unter Object Lock im isolierten Labor

## Ziel und Grenzen

Den für Beta noch offenen S3-Nachweis mit dem gepinnten RustFS 1.0.5 und einem Standard-S3-SDK erbringen: vollständiger Multipart-Upload in einen neu angelegten COMPLIANCE-Bucket, bytegenauer Download, Versions-/Retentionprüfung und Negativprüfung gegen permanenten Versionsdelete. Abgebrochene und unvollständige Uploads sowie konkurrierende Uploads derselben Objektkennung werden gesondert beobachtet. Ergebnisse werden nicht als Produktfreigabe oder als Ersatz für die native restic-/Adapter-/Ausfallmatrix ausgegeben.

## Anforderungen und Sicherheit

REQ-DATA-001/002, REQ-JOB-001, REQ-ARCH-002; SEC-004/007/008/012/013/021. Eine eigene TLS-Instanz ausschließlich auf Loopback, neue private temporäre Verzeichnisse, synthetische Credentials und Daten. Kein Kontakt zu bestehenden Servern, Hostgeräten, Buckets oder echten Schlüsseln. Kein selbst implementiertes S3-/Signaturprotokoll: boto3/botocore als Entwicklungshilfe. Die Serverversion wird vor Ausführung anhand des Repositorypins geprüft. Compliance-Versionen sind innerhalb des selbst erstellten temporären Instanzroots eingeschlossen; kein Löschen von Objekten in fremden Systemen.

## Ausführung und Nachweise

Eine reproduzierbare, explizit aktivierte Laborprobe startet und beendet ihren eigenen Prozess, prüft TLS über eine eigene CA und validiert Zielbindung. Separate Fälle für vollständigen Upload, fehlende Teile/Abort und zwei konkurrierende Uploads; Versionen und Objektinhalte unabhängig vergleichen. Statuscodes, Versionsanzahl und Integritätsdigests ohne Schlüssel oder geheime Inhalte dokumentieren. Ergebnisse gegen tatsächliches RustFS-Verhalten beurteilen; unerwartete Fehler nicht als Erfolg umdeuten. Der Test muss bei fehlendem Opt-in, fehlendem oder abweichendem Binärpin und nicht isolierbarem Ziel geschlossen verweigern. Go-/State-/Vault-/Routercode bleibt unverändert.

Ergänzung: Dieselbe frische Instanz erhält zwei synthetische quellgebundene IAM-Identitäten über die RustFS-Admin-API mit SDK-Signatur. Daten-DELETE, fremder Zugriff, erneutes Schreiben desselben Keys und Abbruchrechte werden getrennt gemessen. Ein zusätzlich gepinnter restic-Lauf sichert und restauriert ausschließlich synthetische Daten; eine kontrollierte Beschädigung des aktuellen Repository-Konfigurationskeys durch die eigene Quellidentität muss erkannt werden, bevor die privilegierte Laboridentität die zuvor gelesene geschützte Version als neue aktuelle Version zurückspielt. Ein Multipart-Poll ist nur Beobachtung: Wird kein echter Engine-Upload gesehen, darf keiner behauptet werden. Die Aktion betrifft ausschließlich den zuvor selbst erzeugten flüchtigen Labor-Bucket.

## Abbruch und Rückfall

Ein fehlender oder fehlerhafter Nachweis lässt #35 und den bisherigen rest-server-Pfad unverändert offen. Bei normalen Fehlern und behandeltem SIGTERM beendet die Probe ihren gestarteten Prozess; ein verbleibendes eindeutig eigenes Testverzeichnis ist kein produktives Repository und darf nicht mit fremden Daten vermischt werden. Bei SIGKILL oder Hostabsturz ist diese Bereinigung nicht garantiert. Nach Prozessende wird ausschließlich die selbst erzeugte lokale Testablage entfernt; es gibt kein Löschen vorhandener Infrastruktur oder serverseitiges Aufheben von Retention.

## Ergebnis

[Nachweis, Wiederholungsbefehl und Grenzen](../../development/2026-11-16-rustfs-multipart-object-lock.md): lokaler RustFS-/SDK-Lauf mit geschütztem Multipart, zwei konkurrierenden Uploads, quellgebundenem Zugriff, ungültigem Manifest, Abort, CA-Negativ und kontrolliertem Neustart bestanden. Eine privilegierte Löschung ohne Versions-ID verdeckt die aktuelle Objektansicht per Delete-Marker, ohne die geschützte Version zu löschen. Die Quellidentität darf zwar Daten nicht löschen, aber denselben Key überschreiben; sie konnte damit eine restic-Konfiguration unbrauchbar machen. Privilegiertes Rückspielen der alten Version und bytegeprüfter restic-Restore gelangen auch nach Neustart. Der getestete Daten-Upload-Abort durch die Quellidentität wird verweigert. Opt-in-/Pfad-/Pin-Negative und kontrollierte SIGTERM-Bereinigung bestanden. `go test -count=1 ./...`, `go vet ./...` und Dokumentaudit bestanden lokal. Kein nativer restic-Multipart beobachtet; die Ablehnung von Überschreibungen und der tatsächliche Adapter-/Commitpfad bleiben offen. Keine #35-, Beta- oder Produktfreigabe aus diesem Schritt.
