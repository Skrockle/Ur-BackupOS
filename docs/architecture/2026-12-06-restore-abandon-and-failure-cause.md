# Hängenden Restore schließen und Fehlerursache zeigen (#103, #104)

## Kontext und Status

- 6. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Unabhängige Sicherheitsabnahme bleibt Folgegate.
- Status: vorläufig entschieden. Gitea #103 und #104; Befunde 3 bis 5 aus [Restore Ende zu Ende](../development/2026-12-06-restore-e2e-agentpunkt.md). Betroffen: `internal/state`, `internal/restic`, `internal/jobs`, `internal/server`, `urbackupos-server`.
- Problem: Bricht ein Restore nach der Wurzelprüfung ab, bleibt der Job `reconciling`, hält Quell-, Ziel- und Restore-Ziel-Sperren und blockiert nach dem nächsten Start fail-closed die gesamte Recovery. Es gab keinen Produktweg zum Schließen. SQL von Hand verletzte die Zustandsvalidierung, eine verwaiste Box `restore-<id>` blockierte das Start-Inventar. Fehler nach der Reservierung wurden zu `ErrUncertain` zusammengefasst; die Ursache war nirgends sichtbar.
- Bisher: Unvollständige Präfixe und verwaiste Boxen behalten Sperren ([Abschluss-/Recoveryowner](2026-10-31-restore-completion-recovery.md)). Das bleibt der automatische Weg. Neu ist nur eine ausdrückliche Operatorentscheidung.

## Optionen und Entscheidung

1. Weiter nur Handarbeit im Labor: verworfen, weil sie die Zustandsprüfung umgeht und nicht prüfbar ist.
2. Automatisches Aufräumen bei unklaren Belegen: verworfen, weil es den Grundsatz „unklar heißt blockieren“ verletzt.
3. **Gewählt:** zwei Offline-Befehle mit Audit, die nichts löschen.

`urbackupos-server restore-abandon --config C --job J --execution E --reason R`

- Öffnet den Zustand mit exklusiver Sperre. Ein laufender Server verweigert das.
- `Store.AbandonRestore` verlangt einen Restore mit genau dieser Execution in `reconciling` oder `running` mit abgelaufener Lease, ohne bekannten Abschluss (`backend_ref` leer) und ohne Ablehnungsbeleg. In einer Transaktion: Zustand `failed`, Sperren dieser Execution frei, Abschlusszeit, neue Auditzeile `restore_abandons` (Execution, Grund, Zeit). Die Admission bleibt, damit die Validierung unverändert gilt.
- Danach legt `AbandonRestoreFiles` beiseite, nur wenn das Repository der Policy keine nativen Sperren veröffentlicht (kein Worker schreibt mehr): Journal `restore-target-E` wird zu `<runtime>/abandoned/E/journal`, die Box `restore-E` im privaten Zielordner wird zu `abandoned-E`, dazu `abandon.json` als Beleg. Beides ohne `restore-`-Präfix, damit die Recovery es nicht mehr als lebende oder verwaiste Execution zählt.
- Wiederholbar: Ein zweiter Lauf meldet `already` und holt einen fehlenden Dateischritt nach (Absturz zwischen beiden Schritten).

`urbackupos-server restore-orphan-aside --config C --execution E --reason R`

- Nur wenn keine Jobzeile die Execution kennt und kein Journal existiert, genau eine konfigurierte Destination die Box hat und keine nativen Sperren vorliegen. Benennt die Box in `abandoned-E` um und schreibt den Beleg.

Fehlerursache (#104): Schema 20 ergänzt `job_failures` (Execution, Schritt, Klasse, Zeit). Schritte und Klassen sind ein fester Katalog, kein Freitext, keine Pfade. Der Restore-Adapter umhüllt Fehler mit dem Schritt (`destination`, `process`, `root-check`, `verification`, `evidence`), ohne die Fehlerwerte zu ändern (`errors.Is` gilt weiter). Der Runner speichert die Ursache nach Execute- und Inspect-Fehlern bestmöglich; ein Schreibfehler ändert kein Ergebnis. Das Auftragsdetail zeigt Schritt, Fehlerart und „vom Betrieb geschlossen“.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: restaurierte Daten in der Box, Journal als Beleg, Steuerzustand und Sperren, gesicherte Repositorys.
2. Vertrauensgrenzen: nur lokaler Operator mit Zugriff auf Konfiguration und Zustand (root bzw. Dienstkonto). Kein Netzwerk- oder Browserweg.
3. Fehler/Angriffe: Server läuft noch (exklusive Sperre verweigert), Worker läuft noch (Lease- und native Sperrprüfung), falsche Execution (muss exakt passen), bekannter Abschluss (verweigert), Absturz zwischen Schritten (Wiederholung), fremde Policy/Destination (verweigert). Ein kompromittierter root ist nicht abgedeckt.
4. Rechte: dieselben wie `local-jobs-init`; keine Secrets, keine Engine, kein Netz.
5. Datenerhalt: Nichts wird gelöscht. Box und Journal bleiben vollständig erhalten; Löschen ist eine eigene spätere Entscheidung. Der Repositoryinhalt wird nicht berührt.
6. Wiederherstellung: Der geschlossene Restore kann als neuer Auftrag in eine neue Box wiederholt werden. Die beiseitegelegte Box ist kein geprüfter Restore.
7. Alternativen: automatische Bereinigung verworfen (siehe oben). Browserknopf verworfen, solange der Server dafür gestoppt sein muss. (Seit dem 27. Dezember 2026 gibt es ihn für [gesperrte Pläne der Appliance](2026-12-27-restore-abandon-button.md).)
8. Restrisiken: Beiseitegelegte Boxen zählen weiter zur Eintragsgrenze des Zielordners; der Operator muss sie irgendwann entfernen. Netzwerk-Repositorys haben keine lokale Sperrprüfung; dort schützt nur die abgelaufene Lease und der gestoppte Server. Die Ursache ist eine Diagnose, kein Beleg.

## Nachweis und Freigabe

- Tests: `internal/state/job_failures_test.go` (gebundene Ursache, falsche Execution, Grundtext, Wiederholung, Wiedereröffnen, Lease), `internal/restic/restore_abandon_test.go` (native Sperre, fremde Policy, Daten bleiben, Wiederholung, Waise nur ohne Journal), `internal/jobs/failure_cause_test.go` (Runner speichert, Ergebnis unverändert).
- Migration 19 nach 20 ausdrücklich und verifiziert wie bisher, auch im Vault-Recoverypfad. Keine Rückmigration.
- Offen: Laborlauf auf der .173 mit einem provozierten Abbruch nach der Wurzelprüfung, Neustart des Servers danach.

## Nachtrag 27. Dezember 2026: Pläne der Appliance (#33, #17)

Beide Befehle verlangten einen Abschnitt `local_jobs`. Die Appliance richtet Rechner über `agent_plans` ein; dort endeten die Befehle mit „requires a local job section“, und ein Restore ohne Ergebnis ließ sich nicht schließen. Jetzt lesen sie zusätzlich die Planbündel und verwenden je Plan dasselbe private Profil wie der Server.

- `restore-abandon` bestimmt den Plan aus der Policy des gespeicherten Auftrags, bevor es etwas ändert. Ohne passendes, lesbares Profil bleibt alles unverändert.
- `restore-orphan-aside` sucht die Box in den Zielordnern aller lesbaren Pläne. Die Executionkennung ist zufällig, höchstens ein Plan hat sie.
- Alle Prüfungen bleiben: gestoppter Server, genau diese Execution, kein bekannter Abschluss, keine veröffentlichten nativen Sperren, nichts wird gelöscht.

Sicherheitsbewertung: keine neuen Rechte, kein Netzwerkweg, keine neue Autorität; nur die Herkunft des Profils ist neu. Nachweis: `TestAbandonRestoreOfAnAppliancePlan` (vorher rot). Labor in qemu: zwei hängende Wiederherstellungen aufgegeben, ein zweiter Aufruf meldet „already“, Journal und Box liegen beiseite; danach lief der Plan weiter und eine neue Wiederherstellung schloss ab.
