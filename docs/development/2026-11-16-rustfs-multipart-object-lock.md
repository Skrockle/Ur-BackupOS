# RustFS: Multipart-Uploads mit Object Lock

16. November 2026 · Gitea #35 · REQ-DATA-001/002, REQ-JOB-001, REQ-ARCH-002 · SEC-004/007/008/012/013/021. Dieser isolierte Entwicklungsnachweis untersucht einen offenen Bestandteil der [RustFS-Entscheidung](../architecture/2026-11-14-rustfs-primary-storage.md); er ist keine Beta- oder Produktfreigabe.

## Umgebung

Linux/amd64, Kernel `6.12.0-211.74.1.el10_2`, Python 3.12.15, OpenSSL 3.5.8, boto3 1.43.94 und botocore 1.43.127. RustFS 1.0.5 aus dem lokal vorhandenen ZIP mit SHA-256 `5addae2f74756bf80104d0975e6347cda843bc2daffdfcd1f0cb80118b95cbd0`; das extrahierte Binary wurde gegen den Repositorypin `316894c467167288384c0a8512deba4b7d5be0adc301670d29c79730c5029198` geprüft. restic 0.19.1 wurde gegen den reproduzierten Projektpin `0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e` geprüft. Die Herkunftsgrenze des RustFS-Release-Binaries bleibt bestehen: die Upstream-Summen sind nicht signiert und der Upstream-Digest wurde nicht aus der Quelle reproduziert.

Das [Rezept](../../scripts/qual-s3-multipart-object-lock.py) verlangt ein ausdrückliches Opt-in und startet ausschließlich einen eigenen RustFS-Prozess auf einer neu gewählten Loopback-Adresse. Es erzeugt eine private temporäre Datenablage, eigene Test-CA, Serverzertifikat und synthetische Credentials. Das Standard-S3-SDK prüft vor jedem Sendeversuch explizit das eigene HTTPS-Loopbackziel; administrative Anfragen folgen keinen Weiterleitungen. Beide verwenden strikte CA-Prüfung und keinen Proxy. restic erhält denselben festen lokalen Endpoint und die Test-CA. Eine Netzwerk-Namespace-Isolation wird nicht behauptet. Der Prozess wird vor Entfernung seines eigenen temporären Verzeichnisses beendet. Es wurden keine vorhandenen Buckets, realen Zugangsdaten oder Hostgeräte angesprochen.

## Ergebnisse

Der endgültige Ablauf wurde auf frisch erzeugten Instanzen wiederholt ausgeführt; die [bereinigte Ergebnisdatei](evidence/2026-11-16-rustfs-multipart-object-lock.json) enthält den letzten Lauf. Ergebnisse:

| Fall | Beobachtung |
| --- | --- |
| COMPLIANCE-Bucket | Bei Anlage aktiviert; Versionierung an, Default-Retention ein Tag. |
| Drei Teile, vollständiger Upload | 12.582.931 Byte bytegleich heruntergeladen; SHA-256 `54d10658b247b0dd2742ed9d0d94917709827bdbc113c7bae7496f074e239381`. Die Objektversion meldet COMPLIANCE-Retention mit mehr als 23 Stunden Restlaufzeit. |
| Permanente Löschung der geschützten Version | HTTP 403; gezieltes Lesen der ursprünglichen Version bleibt bytegleich möglich. |
| Ungültiges Part-Manifest | HTTP 400 `InvalidPart`; keine Objektversion veröffentlicht. Der anschließende Abort ist bestätigt. |
| Zwei parallele Multipart-Uploads auf denselben Key | Zwei unterschiedliche Versionen; beide bytegleich mit ihrem jeweiligen Eingabewert und COMPLIANCE-geschützt. Die aktuelle Ansicht entspricht einem der beiden vollständigen Werte. Beide Versionsdeletes werden mit 403 abgewiesen. |
| Quellgebundene Identitäten | Zwei synthetische Benutzer erhalten getrennte Prefix-Policies. Beide Richtungen fremder Objektlesezugriffe liefern 403; der zweite Benutzer kann seine eigene Kontroll-Datei lesen und schreiben. Ein Daten-DELETE der ersten Identität wird abgewiesen und lässt die aktuelle Ansicht erhalten. Die Tests laufen nach Neustart erneut. |
| Multipart-Abort der Quellidentität | Die Policy erlaubt `AbortMultipartUpload` nur unter `locks/`: Ein Abort unter dem Datenprefix liefert 403, und ein hochgeladener Part bleibt im offenen Upload sichtbar. Die privilegierte Laboridentität konnte diesen Upload anschließend abbrechen. |
| Überschreiben durch Quellidentität | Ein erneuter Multipart-Upload auf denselben Datenkey ist erlaubt und ersetzt die aktuelle Ansicht durch eine neue geschützte Version. Die erste Version bleibt für die privilegierte Identität mit Versions-ID bytegleich lesbar. |
| Tatsächlicher restic-Lauf | Mit der quellgebundenen Identität wurden 144 MiB synthetische Daten gesichert. Dieselbe Identität konnte anschließend den aktuellen `config`-Key überschreiben; `restic snapshots` schlug fehl. Nach dem Rückspielen des zuvor versionsgebunden gelesenen `config`-Inhalts durch die privilegierte Laboridentität war der Snapshot wieder lesbar und der Restore per SHA-256 bytegleich. Nach Serverneustart gelang ein zweiter vollständiger Restore. |
| Nativer Multipart-Poll | Im endgültigen Lauf während des restic-Backups kein Multipart-Upload beobachtet (38 Stichproben im letzten gespeicherten Lauf). Das ist wegen des Abtastintervalls kein Beweis für die Abwesenheit. Der gepinnte Quelltext setzt für das S3-Backend eine Partgröße von 200 MiB; restic weist Pack-Ziele über 128 MiB ab. Ein nativer Multipart-Lauf bleibt damit nicht nachgewiesen. |
| Kontrollierter Neustart | Die geprüften SDK- und Quellversionen, ihre Retention und IAM-Objektgrenzen bleiben erhalten; der abgebrochene Upload erzeugt keine Objektversion. Versionsdeletes bleiben abgewiesen. |
| Falsche TLS-CA | Die SDK-Verbindung scheitert; kein Klartext- oder ungeprüfter TLS-Fallback. |

**Beta-blockierende Verfügbarkeitsgrenze:** Ein gewöhnlicher DELETE ohne Versions-ID erzeugt bei der privilegierten Laboridentität trotz COMPLIANCE einen Delete-Marker. Danach liefert die aktuelle Objektansicht 404; die geschützte ursprüngliche Version bleibt über ihre Versions-ID lesbar, auch nach Neustart. Die quellgebundene Identität konnte zwar keinen Daten-DELETE ausführen, aber denselben Key neu schreiben und so die aktuelle restic-Konfiguration beschädigen. Object Lock erhält alte Versionen; es verhindert hier weder das Ersetzen der aktuellen Version noch die daraus folgende Nichtverfügbarkeit des Repositorys. Das Abnahmekriterium #35 verlangt das Abweisen solcher Schreibvorgänge und ist damit **nicht erfüllt**. Die demonstrierte manuelle Admin-Reparatur ist kein automatischer, qualifizierter Wiederherstellungsweg.

## Wiederholung

RustFS muss vorab aus dem geprüften ZIP extrahiert worden sein; restic muss dem Projektpin entsprechen. Der Test verlangt für beide eine absolute kanonische Datei mit exakt gepinntem Inhalt und passender Größe und führt die gehaltenen Dateideskriptoren aus. `uv` und die SDK-Pakete sind ausschließlich Entwicklungshilfen. Im Testlauf werden ausschließlich synthetische S3-Credentials an die lokale restic-Umgebung übergeben; das synthetische Repositorypasswort fließt über einen Dateideskriptor.

```sh
uv run --no-project --python /usr/bin/python3 --with boto3==1.43.94 --with botocore==1.43.127 \
  python scripts/qual-s3-multipart-object-lock.py --run --rustfs /ABS/PFAD/rustfs \
  --restic /ABS/PFAD/restic-ubos.1
```

Die SDK-Zielbindung und Redirect-Sperre lassen sich ohne Server oder Engines separat prüfen:

```sh
uv run --no-project --python /usr/bin/python3 --with boto3==1.43.94 --with botocore==1.43.127 \
  python -m unittest discover -s scripts -p 'test_qual_s3_multipart_object_lock.py'
```

Fehlendes `--run`, ein relativer Pfad, ein Symlink und jeweils ein gleich großes RustFS-/restic-Binary mit falschem Digest wurden separat abgewiesen. Der SDK-Sendehook wies fremden Host, falschen Port, Klartext, Benutzerinfo und Fragment ab; administrative Redirects wurden verweigert. In einer separaten kontrollierten SIGTERM-Injektion nach dem Start der eigenen Instanz und vor den Uploadfällen wurden das RustFS-Kind und das temporäre Verzeichnis nachweislich beendet beziehungsweise entfernt. SIGKILL, Stromverlust oder ein abrupt beendeter Host garantieren diese Bereinigung nicht. Die Probe gibt ausschließlich Versionen der Entwicklungswerkzeuge, öffentliche Binarydigests und aggregierte Ergebnisse aus.

## Offene Grenzen

- SDK-Multipart ist sowohl mit privilegierter als auch mit quellgebundener synthetischer Identität nachgewiesen. Die gleichzeitigen Uploads auf denselben Key wurden mit der privilegierten Identität geprüft; per-Source-Multipart unter Konkurrenz bleibt offen. Die Bucket-Liste kann weiterhin Metadaten anderer Prefixe offenlegen; diese Probe behauptet keine Prefix-Isolation der Listenoperation.
- Kein nativer restic-Multipart-Upload beobachtet, kein reproduzierter Upstream-RustFS-Binarydigest, keine Netzwerk-/Prozessabbruchmatrix, kein unerwarteter Stromausfall und keine physische RAID-Ausfallprüfung. Der Testneustart beendet den Server kontrolliert.
- Der gemeinsame Vault-/Job-/Commitpfad und das Verhalten unter realen Quoten, konkurrierender Wartung und einem echten RustFS-Deployment bleiben gesonderte Abnahmen. Der bestehende rest-server-Pfad und sämtliche Freigabesperren bleiben unverändert.

API-Kontext: [RustFS-TLS-Konfiguration](https://docs.rustfs.com/en/integration/tls-configured), [AWS Multipart Upload](https://docs.aws.amazon.com/AmazonS3/latest/userguide/mpuoverview.html), [AWS Object Lock](https://docs.aws.amazon.com/AmazonS3/latest/userguide/object-lock-managing.html). Aussagen über RustFS-Verhalten oben beruhen auf den lokalen Tests, nicht auf der AWS-Dokumentation.
