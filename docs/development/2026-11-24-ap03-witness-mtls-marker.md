# AP03: Vaultmarker am mTLS-Empfänger des Audit-Witness

24. November 2026 · Gitea #6 · SEC-004/008/019, REQ-OPS-003.
Bestehender [Witness-Vertrag](../architecture/2026-10-27-audit-witness.md), keine Änderung an Produktcode, Protokoll oder Schema.

Die [Go-Integration](../../internal/auditnet/witness_marker_test.go) erzeugt einen synthetischen Vaultwert in einem neuen privaten Testverzeichnis, gibt ihn unter aktuellem Jobclaim an einen begrenzten Testleser aus und publiziert den echten Audit-Batch per `Store.PublishAudit` mit dem normalen Client. Der Test beobachtet Requestziel und vollständigen HTTP-Body nach der mTLS-Entschlüsselung im Witness. Die Produkt-Handler- und SQLite-Pfade bleiben unverändert; das Capture ist nur in der Testbinary vorhanden. Die erfasste Anfrage muss vom geprüften Writer über TLS 1.3 stammen und die passenden akzeptierten Store-/Release-Ereignisse enthalten. Der Test bindet den Payload an den Digest, die im Controller verbuchte Quittung, den idempotenten Writer-Retry sowie den nach Dienstende erneut aus dem Witness-Store gelesenen Datensatz. Derselbe Batch mit gültiger Recoveryidentität erhält HTTP 403, der Writer-Retry dagegen dieselbe Quittung.

Geprüft werden Klartext, Hex und gepaddetes/ungepaddetes Standard-Base64 des synthetischen Werts im erfassten Requestziel, im Requestbody und im zurückgelesenen Datensatz. Absichtlich kontaminierte Kopien müssen vom selben Detektor erkannt werden. Es werden keine Payloads oder Marker ausgegeben. Auf `ur-backupos-dev` wurde die Linux/amd64-Testbinary per SHA-256 abgeglichen und als UID 1000 zehnmal erfolgreich ausgeführt (separate temporäre SQLite-Stores, eigener Loopback-Port, keine bleibende Dienständerung). SHA-256 der dabei ausgeführten Testbinary: `1f6fe11739766694737880b56e847986b9e1d7cf5526723b63aaa38950dda60f`.

Negativkontrollen am Test selbst: Eine absichtlich kontaminierte Kopie des beobachteten Bodys ließ die Markerassertion fehlschlagen; eine absichtlich falsche Erfolgserwartung für die Recovery-Publikation scheiterte am tatsächlich beobachteten HTTP 403. Beide Mutationen wurden verworfen und sind nicht Teil des Tests.

```sh
go test -count=1 -v -run '^TestVaultMarkerAbsentAtWitnessMTLSReceiver$' ./internal/auditnet
# Für die Labor-VM die Linux/amd64-Testbinary bauen, gekennzeichnet übertragen und dort prüfen:
go test -c -o auditnet.test ./internal/auditnet
./auditnet.test -test.v -test.run '^TestVaultMarkerAbsentAtWitnessMTLSReceiver$' -test.count=10 -test.timeout=45s
```

**Grenze:** gegengeprüft sind post-TLS-HTTP-Ziel und -Body sowie der gelesene Witness-Record für einen synthetischen Vaultwert. Keine Aussage über sämtliche HTTP-Header, Paketmitschnitte, andere Transportpfade, allgemeine Hostjournale/Supportexporte, den laufenden Appliance-Dienst oder getrennt administrierte Hosts. Kein Deployment oder Produktabnahme; der kombinierte Gitea-Abnahmepunkt bleibt offen.
