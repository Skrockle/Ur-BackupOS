# Nächster Integrationsblock: dauerhafte Startfrist pro Ausführung

30. Oktober 2026, AP04 #14 / AP05 #15 / AP18 #28; REQ-JOB-001/003, REQ-ARCH-002; SEC-008/011/012/019/020/021. Status: in Entwicklung gemäß [Entscheidung und Sicherheitsprüfung](../../architecture/2026-10-30-durable-start-window.md). [Aktueller Nachweis und Grenzen](../../development/2026-10-30-durable-start-window.md). Die folgenden Anforderungen bleiben der Arbeitsvertrag; kein Paket-/v1-Abschluss aus diesem Block.

## Problem und Integration

`Claim.StartBefore` wird heute nur bei Admission in den zurückgegebenen Go-Wert geschrieben. `scanClaim`, aktuelle Claimprüfung, Dispatchpoll und Secretgrant gewinnen die Frist nicht aus der Datenbank zurück. Ein späterer Remoteagent darf diese Lücke nicht als unbeschränkte Startberechtigung interpretieren. Der private Launcher kann die Frist prüfen, besitzt jedoch keine Autorität, eine fehlende Frist selbst zu bestimmen.

Ziel ist eine dauerhafte, unveränderliche Bindung zwischen konkreter Ausführungsidentität und der tatsächlich zugelassenen Startfrist. Gemeinsamen Store/Runner, Pooladmission und Dispatchowner erweitern; keine neue Steuerung und keine lokale Uhr-/Poolentscheidung im Browser oder Agenten. Offer, Watch, Secretpayload und privater Launcherplan müssen anschließend dieselbe Grenze verwenden. Leaseerneuerung darf die Startfrist nicht verlängern. Fensterende allein darf eine schon laufende Sicherung weder canceln noch aus dem Offer entfernen.

## Zu entscheidende Daten-/Migrationsfragen

1. Bekannte unbeschränkte Admission und unbekannte historische Frist ausdrücklich auseinanderhalten. Schema-9-Ausführungen erhalten durch Migration keine neue Startberechtigung. Alte aktive Claims müssen unverändert gefencet werden und bleiben nur zur nativen Inventur/Reconciliation zugelassen.
2. Dauerhafter Datensatz pro Ausführung oder Schemaerweiterung am Jobrun; atomarer gemeinsamer Commit mit Claim/Locks/Poollast_start. Endliche Grenzen, genaue DDL-Prüfung und alte Schema-4–9-Recoveryarchive berücksichtigen. Es darf keine automatische Migration beim Open/Serverstart geben.
3. Trusted DeferUnstarted kann denselben Attempt erneut zulassen und unbegrenzt oft verschieben. Eine Historytabelle darf deshalb nicht durch bloßes Re-Admission wachsen: belegte nicht gestartete Ausführungen atomar bereinigen oder ein anderes begrenztes Modell wählen. Bereits gestartete/unklare Ausführungen niemals dabei verwerfen.
4. Frist stammt ausschließlich aus transaktionaler Admission, nicht aus einem nachträglich vorgelegten Claim oder Agentenrequest. Ein späterer Poolkalendertag darf dieselbe Ausführung nicht in ein neues Fenster versetzen. Bestehende Ressourcenschutzlocks und Audit-/Recoverygates erhalten.

## Erwartete Ausführung und Nachweise

Zuerst echte Store-Regressionsfälle: Frist nach frischer Claimprüfung/Leaseerneuerung/Inventur erhalten; manipulierte Frist ohne Wirkung bzw. abgewiesen; späteres Fenster erweitert alte Admission nicht; Rückstau erhält ausschließlich bei neuer Ausführungsidentität ein neues Fenster. Nicht gebundene und historische unbekannte Fristen dürfen nicht als bekannte unbeschränkte Startfreigabe nach außen gelangen.

Dann explicit verifizierte Migration mit nativer Vorherkopie, Abbruch vor Commit, Wiederaufnahme, unveränderte Claims/Locks/Dispatches/Secrets/Widerrufe, sowie isolierte Recovery alter Archive. Alte Originalbytes erhalten. Jede bereits vorhandene Schema-/Crash-/Recoverymatrix weiter ausführen.

Danach Wirebindung und Negativtests: abweichende oder entfernte Frist im Grant/Watch/Plan ablehnen; Heartbeats verlängern nur Lease, keine Startfrist. Reale isolierte Agent-/Launcher-/Backup-/Restoreprobe und Verlust zwischen Admission und exec. Native Abschluss-/Quieszenzautorität bleibt getrennt. Remote-Uhrskew und Host-/Mountqualifikation bleiben eigene Gates, keine unbelegte Gleichsetzung von Controller- und Agentenuhr.

Go/Vet/Format/Race/Crossbuilds, native Störmatrix, Commit und GitHub-Nachweise. Rocky10 und separate Labor-VM getrennt halten. Keine Produktion, Hostgeräte, Sleep-/Poweroff- oder Kostenänderungen. Dieser Arbeitsvertrag erfüllt selbst noch keinen der genannten Abnahmepunkte.
