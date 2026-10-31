# Wiederanlauf und Restore ohne ursprüngliche Quelle

31. Oktober 2026, #17/#14/#15. [Entscheidung/Sicherheitsvertrag](../architecture/2026-10-31-source-independent-runtime.md). REQ-ARCH-002, REQ-RESTORE-001/002, REQ-CLIENT-001; SEC-006/008/011/012/016/020/021. Geprüfte Voraussetzung des Restore-Recoveryowners, kein vollständiger Job-/Produktabschluss.

## Änderung

Ein vorhandener exakt gepinnter SourceProcess-Runtime kann nach Controller-/Adapterende auch mit fehlender oder ersetzter Originalquelle wieder geöffnet und nativ inventarisiert werden. Bisher verlangten Konfigurationsvalidierung und Sourceprofile-Owner die lebende Quelle schon beim Bootstrap. Die bisherigen Restorenachweise hatten die Runtime während Quellenentzugs offen gehalten; diese Einschränkung ist jetzt tatsächlich behoben.

`sourceprofile.Describe` lädt ausschließlich das bestehende private Profil und liefert eine opake unveränderliche Beschreibung mit tatsächlichem Bytefingerprint. IDs/Binding/Profilformat/gespeicherter Rootdigest/Auswahl/geschützte Pfade werden geprüft. Profilwerte werden als Kopien exportiert, ohne Quell-FD oder Secretautorität. `Description.Open` liest die private Beschreibung erneut, bindet dieselben Bytes und verlangt danach den wirklichen ursprünglichen Root. Das bestehende `sourceprofile.Open` bleibt streng live und verwendet denselben Owner.

SourceProcess teilt diesen Owner: Initialisierung verlangt weiterhin die lebende Quelle; Wiederöffnung prüft unverändert Repository/Vault/Store/Runtime-/Profilbelege, Pins und Guards, aber behandelt eine nicht bestätigte Quelle als fehlende Backupfähigkeit. Korrekte vorhandene Quellen bleiben wie bisher als Livehandle gepinnt. Nur bei anfangs fehlendem Handle darf später exakt derselbe ursprüngliche Root neu geöffnet werden. Kein automatischer Wechsel eines bereits fehlgeschlagenen gepinnten Roots. Gemeinsamer synchronisierter Cache; keine neue Restore-only-Anwendung und kein neuer Konfigurations-/Schema-/Backupformat-/Engine-/Helperpin.

Ein direkter neuer Backupausführungseinstieg prüft Profilfingerprint und Quellfähigkeit nach der gemeinsamen Claim-/Fencingadmission, vor zusätzlicher Secretausgabe und Startjournal. Bestehende Invoker prüfen dieselben Profile/FDs erneut. Fehlende, ersetzte oder verlinkte Quellen erzeugen keinen Backup von Ersatzdaten. Nach Rückkehr des exakten Originals kann die vorhandene Runtime normal sichern. Eine bereits gesondert autorisierte Nativeinventur bleibt von einer neuen Backupsecretausgabe getrennt; keine falschen Auditaussagen über frühere Inventurzugriffe.

## Tatsächliche Nachweise

- Der neue echte Neustartfall wurde unverändert gegen den vorherigen Commit `e1d8127` in einem eigenen detachierten Checkout ausgeführt: terminales RED nach 9,510 s beim Wiederöffnen ohne Originalquelle (`native execution unavailable`). Nur der neue Test war dort kopiert, keine neue Produktimplementierung. Derselbe Fall besteht auf dem neuen Code: Runnerbackup → Adapter/Store geschlossen → Originalquelle wegbewegt → Runtime erneut geöffnet und Inventur abgeglichen → tatsächlicher isolierter Restore → unabhängiger Produkt-Inhalts-/Metadatenabgleich von **265 Einträgen**, ohne Originalquelle. Entwicklungs-Vorlauf 21,328 s, kein Restorejobcommit daraus.
- Die gesamte Managed-Restore-Matrix verwendet jetzt echte Source-unabhängige Wiederöffnung vor jeder neuen Restoreclaim-Erteilung, statt nur eine bereits offene Runtime weiterzuverwenden. Der bestehende Intent-/Target-Recoveryfall wurde ebenfalls verstärkt: Quelle bleibt bei beiden Wiederöffnungen weg; unvollständige Targetpräfixe behalten trotzdem die globale Recoverybarriere und werden nicht fortgesetzt oder gelöscht.
- Drei echte Source-Neustart-/Ausführungsfälle: Original fehlt, anderer Root an gleicher Stelle, Symlink auf Controllerzustand. Runtime-/Repositoryinventur möglich; direkte Backupausführung verweigert vor neuer Vaultfreigabe, Startjournal und Snapshot. Danach kommt das exakt gleiche ursprüngliche Verzeichnis zurück; derselbe noch gültige Claim wird über gemeinsamen Vault, gepinnten Sourceowner und tatsächlichen nativen Abschluss erfolgreich beendet. Vorlauf 26,536 s für alle drei Fälle.
- Profiltests: Beschreibung ohne Quelle lesbar, Exportkopien verändern sie nicht, kein Öffnen fehlender/ersetzter/verlinkter Quellen, Legacy-Live-Open bleibt streng. Fremdes Binding, fehlender/ungültiger gespeicherter Rootdigest und veränderte private Beschreibungsdatei erwerben keine ursprüngliche Fähigkeit. Source-/State-/Repository-/Scratch-/Profiltrennung bleibt erhalten.
- Go-Gesamttests und Vet bestanden; Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Betroffene Racepakete (`restic`, `sourceprofile`, `agentclient`, `jobs`, `server`) bestanden. Vollständige native Race-Matrix terminal bestanden in **629,196 s** (`-timeout=15m`); darin neun neu gestartete Managed-Restore-Fälle in 187,43 s und drei Source-Neustartfälle in 29,42 s. Keine neue Fremdabhängigkeit und keine plattformspezifische Freigabe aus Crossbuilds.

Der ursprüngliche und der neue Code verwenden dieselben zuvor qualifizierten Launcher-/Enginedigests. Die zusätzliche Profilbeschreibung ist im Controller; der feste Launcher erhält wie zuvor ausschließlich bestätigte Profile und gehaltene Quell-/Ziel-FDs. Kein Neubau oder stiller Swap der noch verwendeten Helperbinärdateien.

## Verbleibende Arbeit

Diese Änderung ist Voraussetzung des dauerhaften Restore-Ergebnis-/Recoveryowners, ersetzt ihn aber nicht. Restoreziel-/Prozess-/Verifizierjournale fencen weiterhin die globale Recoverybarriere, bis sie vollständig und aktuell inventarisiert werden können. Kein Resume/Retry/Commit aus einem erfolgreichen Bootstrap, kein Aufweichen von Locks. Gemeinsamer Runner-Restoreanschluss, atomarer Jobabschluss und öffentlicher UI-/APIablauf bleiben offen.

Device-/Mount-/Snapshotqualifikation, vollständige Auswahl, ACL-/Fremdowner-/Plattform-/Medien-/Energie-/Dauernachweise und unabhängige Sicherheits-/Betriebsabnahme bleiben erforderlich. Sourceausfall wird durch diese Änderung nicht als gesunde Quelle angezeigt oder durch Ersatzdaten geheilt. Nur neue synthetische private Testressourcen auf Rocky10; keine Produktionsdaten, Hostgeräte, Cloud- oder Power-/Kostenänderung. VM 192.168.1.173 bleibt ungeprüft, Serverdefault aus, #17/#14/#15 und v1 offen.

## Bereinigte Prüfprotokolle

- [parent-red](evidence/2026-10-31-source-independent-parent-red.txt) — erwarteter Regressionstestfehler des vorherigen Codes.
- [go](evidence/2026-10-31-source-independent-go.txt) — bestanden.
- [race](evidence/2026-10-31-source-independent-race.txt) — bestanden.
- [full-native-race](evidence/2026-10-31-source-independent-full-native-race.txt) — bestanden.

Nächste Voraussetzung: [gepinntes privates Restorezielinventar](2026-10-31-restore-runtime-destinations.md) für den künftigen Ergebnis-/Recoveryowner. Der quellunabhängige Bootstrap umgeht dessen Targetbarriere weiterhin nicht.
