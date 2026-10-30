# Dauerhafte Admission der nativen Startfrist

30. Oktober 2026, Projektentwicklung; vorläufig für Entwicklung entschieden, unabhängige Betriebsabnahme offen. AP04 #14 / AP05 #15 / AP18 #28, REQ-ARCH-002, REQ-JOB-001/003, SEC-008/011/012/019/020/021. Präzisiert den bestehenden Runner-/Poolvertrag; kein neuer Ausführungsowner.

## Entscheidung

Schema 10 ergänzt `execution_admissions`: maximal ein Datensatz pro aktuellem Jobrun, gebunden an dessen ExecutionID. StartBefore NULL bedeutet unbekannte historische Admission; 0 bedeutet bekannte unbeschränkte Admission; positive Nanosekunden die konkret zugelassene Startfrist. Neue Claims schreiben diesen Datensatz im selben Commit wie Token, Locks und Poolstart. Claimprüfung, Inventory und Reconciliation lesen denselben Datensatz. Leaseerneuerung verändert ihn nicht. Übergebene abweichende Claimfristen werden abgewiesen.

Eine Historientabelle wird verworfen: belegtes DeferUnstarted kann beliebig oft denselben Attempt erneut zulassen. Die gewählte aktuelle Zuordnung wächst nicht mit Verschiebungen. Bei dauerhaft sicherem Übergang nach queued wird der Admissiondatensatz atomar entfernt; native Abschlussbelege bleiben in ihren bisherigen Journalen. Terminale aktuelle Ausführungen behalten den Datensatz bis zu einer zulässigen neuen Ausführung. Kein Löschen nativer Daten oder unbekannter Ausführungsbelege.

Explizite Migration aus Schema 1–9 mit nativer Vorherkopie. Bereits vorhandene ExecutionIDs erhalten NULL, niemals eine erfundene Frist. Beim regulären Open werden alte aktive Claims wie bisher gefencet und reconciling. Unbekannte Admission erlaubt keine running-Claimautorität und keinen neuen Start; native Inspektion unter frischem Reconcilingclaim bleibt möglich. Nach bestätigter nativer Abwesenheit ist erst eine neue Ausführung mit neuer Admission startfähig. Alte Recoveryarchive 4–9 bleiben isoliert, gesperrt und werden auf denselben Zustand überführt. Kein automatisches Upgrade beim Serverstart.

## Sicherheitsprüfung

1. Schutzgüter: Claims, Startfenster, Locks, Journal-/Snapshotbelege, Vault-/Dispatchbindung. Keine Nutzdaten oder Secrets in der neuen Tabelle.
2. Nur gemeinsamer interner Store entscheidet Admission. Kein Browser-/Agentenfeld kann eine Frist bestimmen oder entfernen. Angebotsformat 2 bindet StartBefore ausdrücklich und verweigert alte Angebote, fehlendes Feld und null. Statusbeobachtungen bleiben Format 1, damit alte dauerhafte Beobachtungen gültig bleiben. Der Watchdog vergleicht die Startfrist unveränderlich, Secretpayload und privater Launcherplan binden denselben Wert. Kein neuer HTTP-Grantendpunkt und keine öffentliche Startautorität.
3. Fehlende, fremde, beschädigte oder abweichende Datensätze sperren Claimverwendung. Unbekannte historische Fristen werden ausdrücklich von unbeschränkten neuen Claims unterschieden. Ein späterer Pooltag verlängert keine bestehende Ausführung.
4. Keine neuen Rechte, Schlüssel, Prozesse oder Netzwerkendpunkte. Vault-/Agentengrant behalten aktuelle Claim-/Identitäts-/Auditprüfung. Fristablauf ist kein Grund, einen bereits laufenden Job oder sein Offer zu entfernen.
5. Claim, Admission und Locks werden atomar aktualisiert; Fehler rollen alles zurück. Erneuerung und Neustart erhalten die Frist. Reconciling bleibt inspect-only. Ressourcenschutz wird niemals allein durch Fristablauf aufgehoben.
6. Native Daten-/Restoreformate unverändert. Alte Originalstates/-archive bleiben erhalten; Migration benötigt ausdrücklichen Befehl und verifizierte Vorherkopie. Rückfall nutzt alte Kopie ausschließlich zur gesperrten Inventur/Recovery, nicht als neue Startautorität.
7. NULL statt rückwirkendem Kalenderlookup verhindert historische Startfreigaben. Aktuelle Zuordnung statt unbeschränkter Historie verhindert Quotenwachstum bei wiederholtem DeferUnstarted.
8. Offen bleiben Remote-Uhr-/Mount-/Agent-/Helperadmission, Abschlussautorität, Plattform-/Hardware-/unabhängige Sicherheitsfreigaben und separate Labor-VM. Keine v1-Freigabe aus Schema-/Modelltests.

## Arbeits- und Nachweisvertrag

Zuerst Regression für verlorene Frist bei aktueller Claimprüfung. Dann dauerhafte Admission, vollständige Validierung, explizite Migration und Recovery ergänzen. Grenzen, Manipulation, fehlende/fremde Zeilen, Lease, Reopen, spätere Poolfenster, wiederholtes DeferUnstarted, Migrationsprozessverlust und erhaltene alte Archive prüfen. Bestehende Go-/Race-/Migration-/Recoverytests und native Backup-/Restore-/Störmatrix ausführen. Offer/Watch/Secret/Launcherfrist an denselben Wert binden und mit eigenen Negativ-/nativen Prüfungen belegen. Die vollständige konkrete Remoteausführung und unabhängige Abschlussautorität bleiben separat offen.
