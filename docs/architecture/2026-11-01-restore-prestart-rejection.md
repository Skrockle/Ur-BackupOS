# Endgültige belegte Restoreablehnung vor nativem Start

## Kontext und Status

1. November 2026, Codex, #17/#14, gemeinsamer State-/Runnerowner. Vorläufig entschieden, unabhängige Abnahme offen. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-001/006/008/011/012/016/020/021. Vorbereitung des [selektiven Controlleranschlusses](2026-11-01-restore-launcher-literal-v2.md).

## Optionen und Entscheidung

Der Runner gibt sicher nicht gestartete Versuche ohne Verbrauch des Versuchszählers zurück in die Queue. Bei vorübergehender Ressourcen-/Startfensterverweigerung ist das richtig. Bei dauerhaft fehlender Auswahl würde dieselbe Regel jedoch unendlich wiederholen. Einen tatsächlichen Start vortäuschen oder künstlich drei Versuche verbrauchen ist kein wahrer Backendnachweis.

Gewählt: zusätzlicher ausschließlich interner vertrauenswürdiger `OutcomeStatus` `rejected-before-start`. Nur Restore, passende aktuelle Claimidentität, `Quiescent=true`, `NotStarted=true`, keine neue oder vorhandene Commitreferenz. Derselbe atomare `Store.Resolve` setzt den Versuch endgültig auf `failed`, erhält tatsächliche Versuch-/Executionidentität und löst seine exakt geprüften Ressourcenlocks. Kein Defer, automatischer Retry oder zweiter Abschlussowner. Bestehende Unknown-/Absent-/Committed-Regeln bleiben erhalten. Runner führt bei bereits belegter Ablehnung keinen nativen Execute aus; nach Execute darf Inspect die neue belegte Ablehnung liefern.

Dieser erste Teil führt nur State-/Runnersemantik ein. Noch kein produktiver Adapter emittiert den Status. Vor selektiver Aktivierung muss der native Owner einen begrenzten strengen dauerhaft reservierten Ablehnungsbeleg mit Instance, Job/Execution/Versuch, Intent-/Ziel-/Pointbindung und stabilem typisiertem Grund führen. Nur bekannte endgültige Auswahlfehler ohne Ziel-/Startpräfix dürfen ihn begründen. Fehlende oder widersprüchliche Belege, Claimverlust, Unsicherheit und teilweise Ziel-/Prozessjournale bleiben Unknown/Fencing. Native Recovery muss Beleg und tatsächliche Abwesenheit aller Ziel-/Startressourcen unter neuen Guards nachweisen; kein Flüchtigspeicher als dauerhafter Nachweis.

## Sicherheitsbewertung

Schutzgüter: wahrer Jobstatus, Claims, Ressourcenlocks, Ziel- und Backupdaten sowie aktuelle Commitreferenzen. Angreifer/Fehler: veralteter Claim, fremde Job-/Executionidentität, behauptete Ruhe ohne Nichtstart, vorhandener Commit, falsche Jobart, abgebrochene SQLtransaktion und nicht dauerhafter Adapterbeleg. State prüft typisierte Mindestbedingungen und aktuelle Claim-/Ressourcenbindung erneut in derselben Transaktion. Ablehnung darf einen bekannten Commit niemals verdrängen. Aufgelöste Sperren müssen zum aktuellen Claim gehören; SQLfehler rollen Zustand und Unlock zusammen zurück.

Outcome bleibt eine interne Adapterbeobachtung, kein Wirebericht, zusätzlicher HTTP-/Agentenstatus oder vom Operator übergebene Fehlermeldung. Keine Secrets, Dateipfade, freie Gründe, neuen Rechte oder Hostaktionen in dieser Struktur. Bestehende native Owner behalten die alleinige Beweisverantwortung; ein bloßer Exitcode oder Auswahltext reicht nicht. Keine Änderung an Format, Schlüsselbesitz, unabhängigen Kopien oder Aufbewahrung.

Ein falscher vertrauenswürdiger Adapter könnte wie bei bestehenden Committed-/Quieszenzbeobachtungen falsche Fakten liefern. Daher bleibt die spätere konkrete Nativeintegration bis dauerhafter Positiv-/Manipulations-/Abbruch-/Recoveryqualifikation gesperrt. Der gemeinsame State kann die Nativeinventur nicht innerhalb einer SQLiteclaimtransaktion ersetzen.

## Nachweise und Rückfall

Zuerst funktionaler RED für endgültig abgelehnten ersten Restoreversuch, danach minimale gemeinsame Implementierung. Negativfälle: fehlende Ruhe/Nichtstart, falsche Art/Referenz/Claimidentität/Lease und bekannter Commit; Zustand/Locks bei Fehler unverändert. SQLfehlerinjektion nach Unlock muss vollständigen Rollback zeigen. Neustart erhält fehlgeschlagenen Versuch ohne erneute Claimfähigkeit; Runnerprobe bestätigt genau einen Executeversuch und keine Defer-Endlosschleife. Bisheriger temporärer Nichtstart bleibt Versuch 0 wartend.

Kein Schemawechsel: persistierter Status `failed` mit Versuch 1 ist bereits gültig und bleibt durch alte Leser lesbar. Neuer Outcome wird nicht gespeichert oder über Netzwerk ausgegeben. Noch kein produktiver Sender, daher Rückfall ohne Datenkonvertierung. Native Ablehnungsbelege und Runtimeaktivierung benötigen den folgenden gesonderten Anschluss; keine v1-/Paket-/Plattformfreigabe aus dieser Stategrundlage. Ausschließlich neue private synthetische Teststores.
