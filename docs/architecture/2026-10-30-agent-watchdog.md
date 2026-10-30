# Agent-Auftragswatchdog

AP05/#15, REQ-CLIENT-001/002, SEC-006/011/017/018. Vorläufige Entscheidung vom 30. Oktober 2026, verantwortlich Projektentwicklung. Betroffen: gemeinsamer `agentclient`, bestehende mTLS-Angebotsprüfung und spätere native Ausführung. Kein unabhängiger Freezehelper und keine Backupstartfreigabe.

## Entscheidung und Datenfluss

Ein einzelnes Angebot oder reine RPC-Zeitlimits begrenzen einen bereits laufenden Prozess nicht ausreichend. Statt zusätzlicher Netzwerkprotokolle wird der bestehende authentifizierte Offers-Endpunkt verwendet. `Client.Watch` prüft zunächst erneut die identische Job-/Execution-/Policy-/Source-/Repository-/Operationsbindung und liefert danach einen abbrechbaren Kontext. Alle Sekunde wird erneut geprüft. Angebote werden weder geclaimt noch erneuert; ausschließlich der interne Controllerowner darf seine Claimlease erneuern.

Unabhängige lokale Timer begrenzen jeweils die letzte bestätigte Lease und eine bei Aufruf festgelegte maximale Gesamtdauer (höchstens sieben Tage wie beim gemeinsamen Runner). Ein laufender RPC kann die Timer nicht blockieren. Controllerverlust, fehlendes Angebot, geänderte Bindung, rückläufige Lease, ungültige Antwort, Zertifikatswiderruf, Client.Close oder Elternabbruch beenden den Kontext. Eine bestätigte spätere Lease darf nur den Lease-Timer verlängern, nicht das feste Gesamtlaufzeitlimit. Maximal acht aktive Monitore pro Client. Kein automatisches Wiederbeleben oder Wiederholen eines unbekannten Backupabschlusses.

Die initiale Wirefrist wird in eine lokale monotone Frist umgerechnet; identische Antworten setzen keinen Timer zurück. Verlängerung erfolgt nur um die Differenz zur zuletzt bestätigten Wirefrist. Bereits lokal abgelaufene Fristen werden auch bei verspätet laufendem Timercallback nicht wiederbelebt. Uhrsprünge können zu konservativer Sperrung führen, dürfen die lokale Laufzeitgrenze aber nicht entfernen.

## Sicherheitsprüfung

Schutzgüter: Auftragsidentität, Quell-/Repositorygrenzen und laufende lokale Operation. Netzwerkantworten bleiben untrusted; gemeinsamer strikter Decoder, lokale Bindung und frische Serveridentität gelten weiter. Der Watchdog liest keine Quelldaten und besitzt keine Repository- oder Helpersecrets. Keine zusätzlichen Rechte, freien URLs oder Kommandos. Kompromittierter Controller kann innerhalb seiner bestehenden Berechtigung Angebote liefern, aber lokale Laufzeitobergrenze und weitere Profil-/Secret-/Helpergates nicht ersetzen.

Kontextabbruch ist keine Bestätigung eines Prozessendes, Thaw oder Backendabschlusses. Native Integration muss weiterhin eigene Prozessgruppe abbrechen, Wait/Quieszenz nachweisen und unsichere Ergebnisse abgleichen. Gemeinsame Storelocks werden hier niemals gelöst. Der unabhängige Quellhelper muss vor Freeze eine eigene Frist/Invalidierung installieren; dieser Transportwatchdog ersetzt ihn ausdrücklich nicht. Agentprozess-/Kernel-/Hostausfall benötigen weitere Plattformnachweise.

## Nachweis, Rückfall und offene Gates

Tests: gleiche Bindung, Leaseverlängerung, monotones Gesamtlaufzeitlimit, blockierter RPC über Leaseablauf, fehlende/ausgetauschte Angebote, rückläufige Lease, begrenzte Anzahl, Close/Elternabbruch und keine Wiederbelebung. Zusätzlich bestehender echter Server mit verschlüsselter PKI, Rotation/Widerruf und Watchdogabbruch. Datenformat/API/Repository unverändert; Rückfall beendet Monitore ohne Schreib-/Löschaktion. Native Prozess-/Freeze-/Snapshot-/Plattformtests bleiben offen, bis die entsprechende Integration tatsächlich läuft. Keine AP05- oder Releasefreigabe aus diesem Block.

Der [Entwicklungsnachweis](../development/2026-10-30-agent-watchdog.md) ergänzt einen echten isolierten restic-Streamabbruch nach mTLS-Controllerfehler, bestätigtes Wait/Prozessgruppenende und praktischen Restore eines vorherigen gesunden Punktes. Dies qualifiziert weder einen unabhängigen Freezehelper noch den vollständigen Produktionsagenten.
