# REST-Empfänger: dokumentierten Binärpin durchsetzen

## Kontext und Status

24. November 2026, Hermes, AP04 #7; vorläufig entschieden. SEC-003/020 und REQ-DATA-001. Das native Startgate verweigert den nach `deploy/backends/profiles.json` reproduzierten rest-server vor Runtimeanlage: Go-Code und Lieferprofil nennen verschiedene SHA-256-Werte. Die Lieferkorrektur vom 13. November änderte nur das Profil. Keine neue Engineversion oder Transportarchitektur.

## Optionen und Entscheidung

Den dokumentierten und reproduzierten Einzelpin auch beim Laufzeitowner durchsetzen und Abweichungen per Test erkennen. Die vorherige Annahme des nicht reproduzierbaren Digests und eine Doppelzulassung werden verworfen. Signatur- und Hashprüfung nicht lockern. Kein zusätzlicher Laufzeitzugriff auf JSON oder Netzwerk. Die Änderung betrifft nur den Linux/amd64-Empfänger vor nativer Prozessanlage; der restic-Pin bleibt unverändert.

## Sicherheitsbewertung

1. Schützt Repositorydaten, Metadaten und Vertraulichkeit durch Bindung des nativen Empfängers an genau den qualifizierten Build.
2. Gehaltener Binär-FD, Unix-Socket, Profil-/Rollenprüfung und Append-only-Grenzen bleiben unverändert. Keine neue Client- oder Betreiberberechtigung.
3. Unbekannte oder manipulierte Binärdateien bleiben gesperrt; Quote, Ausfallverhalten und Native-Commitregeln bleiben unverändert.
4. Kein neuer Secretpfad, keine Änderung an UID, TLS, Schlüsselbesitz oder Widerruf.
5. Eine Runtime mit altem Pin wird wegen ihrer unveränderlichen Manifestbindung nicht akzeptiert. Kein Auto-Migrieren, Überschreiben, Aufräumen oder Löschen.
6. Repositoryformat bleibt identisch; lokaler Testrestore ohne Originalquelle prüft die Datenkopie getrennt vom Serverstart.
7. Abgleich des Laufzeitpins mit dem versionierten Lieferprofil fällt automatisch in normalen Go-Tests auf. Ein Test mit dem gepinnten Binary bestätigt zusätzlich den tatsächlichen Prozess-/Gatewaypfad.
8. Keine Aussage zu älteren Runtimes bei Betriebsumstellung, Appliance-Deployment, langfristiger Lieferkettenpflege oder Produktabnahme.

## Nachweis und Freigabe

RED: dokumentierter Binärdigest stimmt, der native Empfänger verweigert dennoch den Start; der neue Abgleichtest muss am alten Code fehlschlagen. GREEN: standardmäßiger Pin-Abgleich, bestehender Wrong-Engine-Negativtest und native mTLS-Backup-/Restore-/Append-only-Probe mit exakt geprüftem Binary. Rückfall höchstens mit separat erhaltener kompatibler Runtime und geprüfter Restaurierbarkeit; diese Änderung migriert nichts. Vor einem Einsatz bestehende Runtimebindungen inventarisieren, nicht automatisch ersetzen.
