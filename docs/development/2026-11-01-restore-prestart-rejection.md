# Gemeinsamer endgültiger Ablehnungspfad vor Restorestart

1. November 2026, #17/#14. [Architektur/Sicherheitsvertrag](../architecture/2026-11-01-restore-prestart-rejection.md). REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/011/012/016/020/021.

Der gemeinsame interne `Store.Resolve` akzeptiert jetzt `RejectedBeforeStart` nur für Restore mit `Quiescent`, `NotStarted`, leerer Referenz und weiterhin gültigem Claim samt exakten Ressourcenlocks. Ein bereits bekannter Commit kann dadurch nicht verdrängt werden. Der Job endet im tatsächlichen ersten Versuch auf `failed`, seine Executionidentität bleibt erhalten, Locks und Status ändern sich in einer Transaktion. Keine neue Wire-/HTTP-/Agentenbeobachtung, kein freier Fehlertext, keine Schemaänderung.

Der bestehende Runner verarbeitet diesen Status ohne neuen Abschlussweg. Bereits belegte Ablehnung führt nicht zu Execute; eine nach Execute gelesene Ablehnung wird endgültig aufgelöst. Temporärer bestätigter Nichtstart bleibt dagegen Versuch 0 wartend. Diese Unterscheidung ist nötig, damit dauerhaft fehlende Auswahl nicht endlos wieder vorgeprüft wird.

## Tatsächliche Tests

- Funktionaler RED vor Implementierung: `TestRestorePermanentPrestartRejectionEndsFirstAttemptAndSurvivesReopen` scheiterte mit `invalid backend observation`; danach bestanden.
- Erster Versuch endgültig fehlgeschlagen, Execution erhalten, keine Locks, nach Storeclose/-open gültig und nicht erneut claimbar.
- Fehlende Ruhe/Nichtstart, fremde Job-/Executionidentität/Token/Art, tatsächlicher Backupclaim, Referenz und abgelaufener Claim werden unverändert verweigert. Bekannter Commit bleibt gesperrt und erhalten.
- Erzwungener SQLfehler nach dem geplanten Unlock rollt Status und Locks gemeinsam zurück; derselbe weiterhin gültige Claim kann nach Entfernen der Teststörung korrekt abgeschlossen werden.
- Synthetischer tatsächlicher gemeinsamer Runnerablauf: genau ein Executeversuch bzw. null Execute bei bereits nachgewiesener Ablehnung; danach Versuch 1 fehlgeschlagen, kein Defer/Retry und keine aktiven/Reconciling-/Ressourcenlocks. Das ist eine synthetische Ownerprobe, kein nativer Journalnachweis.
- Go-Gesamttests und Vet bestanden. State-/Jobspakete unter Race terminal bestanden in **79,879 s / 11,475 s**. Windows/amd64-/macOS/arm64-Builds bestanden. [Bereinigter RED-/GREEN-Nachweis](evidence/2026-11-01-prestart-rejection.txt).

## Offene Nativeintegration

Noch kein produktiver Adapter erzeugt den neuen Status; einzige produktive Resolveaufrufstelle bleibt der gemeinsame Runner. Ein flüchtiger Fehler oder Prozesscode darf nicht in diesen Status umgewandelt werden. Nächster Block benötigt einen strengen dauerhaft gebundenen nativen Vorstart-Ablehnungsbeleg, vollständige Inventur tatsächlicher Ziel-/Startabwesenheit, historischen Wiederanlauf unter neuen Guards, Manipulations-/Abbruchtests und ausdrücklich manifestgebundenes selektives Profil. Unvollständige oder widersprüchliche Präfixe bleiben gesperrt. Selektive Aktivierung bis dahin aus; keine weiteren nativen, VM- oder v1-Nachweise aus dieser reinen State-/Runnergrundlage behauptet.
