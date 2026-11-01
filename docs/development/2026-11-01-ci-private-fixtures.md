# Wieder laufende CI: private Testpfade und Namespace-Diagnose

1. November 2026, #14/#17/#32. REQ-ARCH-002; SEC-006/011/016/020/021. Testinfrastruktur, keine neue Plattformfreigabe.

[CI 41285879302 für b61fcea](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41285879302) führte erstmals nach der früheren Kontosperre wieder echte Schritte aus. Schwachstellenscan, Format/Fuzz und Crossbuilds bestanden; die drei Plattform-Testjobs scheiterten tatsächlich. Kein Abrechnungsfehler und kein grüner Gesamtlauf.

macOS meldete vor allem Ablehnungen privater Source-/Restore-/Runtime-/Socketfixtures; Windows scheiterte an der positiven lokalen Pfadschutzfixture. Die Produktprofile verlangen ausdrücklich kanonische Roots. Mit einem symlinkbasierten temporären Stamm ließen sich entsprechende Fixtureablehnungen auf Rocky10 tatsächlich reproduzieren, bevor die Tests angepasst wurden. Gemeinsames `testsupport.TempDir` löst ausschließlich frisch erzeugte Testverzeichnisse auf; Produktpfadprüfungen werden nicht gelockert und echte Alias-/Roottausch-Negativfälle bleiben erhalten. Die kurzen Socketfixtures behalten ihr Längenbudget und kanonisieren ihren selbst erzeugten Stamm. Der Aliasregressionstest verwendet einen frischen Subtest, da Go `T.TempDir` seinen Stamm pro Testinstanz zwischenspeichert.

Go-Gesamttests und Vet lokal bestanden. Die acht betroffenen Pakete einschließlich State/Server bestanden zusätzlich mit bewusst aliasbasiertem kurzem TMPDIR. Der erste lokale Aliaslauf hatte für Unixsockets einen zu langen temporären Stamm; die kurze isolierte Fixture beseitigte diese unabhängige Testpfadgrenze. Kein Wechsel auf TCP und keine gelockerte Socketprüfung.

Ubuntu scheiterte separat im Namespaceprofil mit Exit 82 (unerwartete Capabilitymenge). Der Test gibt jetzt nur die nötigen numerischen Effective/Permitted/Inheritable/Bounding/Ambient-/NoNewPrivs-/Seccomp-Fakten aus. Er bleibt bei Abweichung fehlgeschlagen; kein neues Skip und keine Änderung an produktiven Namespace-/Rechtebedingungen. Die genaue Ursache wird anhand des nächsten tatsächlichen CI-Laufs geprüft, nicht geraten.

Der Produktstand von b61fcea bleibt unverändert, einschließlich vollständig bestandener nativer Rocky10-Race-Matrix (949,973 s). Testfixturekorrekturen sind weder eine tatsächliche macOS-/Windows-Backupqualifikation noch ein Ersatz für die weiterhin fehlende Labor-VM-/Betriebs-/Sicherheitsabnahme. Nur neue private synthetische temporäre Verzeichnisse, keine Produktion/Hostgeräte/Cloud/Power-/Kostenänderung.

## Tatsächlicher zweiter CI-Lauf und begrenzte Hostklassifikation

[41286907995 / fadb004](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41286907995): macOS und Windows einschließlich ihrer Testjobs erfolgreich, ebenso Crossbuilds, Scan und Format/Fuzz. Ubuntu meldet weiter Exit 82: Effective/Permitted jeweils 0, Inheritable/Ambient jeweils `0x240000`, NoNewPrivs/Seccomp 0. Die Fixturekorrektur ist damit auf den beiden zuvor fehlschlagenden Plattformen tatsächlich bestätigt.

Die [offiziellen Ubuntu-24.04-Releasehinweise](https://documentation.ubuntu.com/release-notes/24.04/#unprivileged-user-namespace-restrictions) beschreiben ein Standard-AppArmorprofil, das neue Usernamespaces erlaubt und anschließende Capabilityverwendung darin verweigert. Die gemessenen CI-Werte sind damit vereinbar; der Test prüft die tatsächliche Thread-AppArmoridentität und Einstellungen zusätzlich, statt aus Exit 82 allein einen Skip abzuleiten.

Nur die vollständige Kombination aus exakt `unprivileged_userns (enforce)`, aktiviertem AppArmor, eingeschalteter Usernamespacebeschränkung, passenden Inheritable/Ambient-Werten und vollständig fehlenden Effective/Permitted-Werten gilt als bekannte nicht verfügbare Hostumgebung. Davor wird ausdrücklich geprüft, dass produktives `Enter` mit Namespacefehler vor Root-/Mountzugriff verweigert. Andere Profile, unvollständige Evidenz und unerwartete Rechte bleiben Fehler. Pure Negativtests decken jede unvollständige Klassifikationsbedingung ab.

Der Verfügbarkeitstest läuft jetzt pro Variante als Subtest: Ein nachgewiesen gesperrtes positives Profil wird ausdrücklich nicht qualifiziert, während die fünf Namespace-/Mapping-/Capability-Negativfälle weiter ausgeführt werden. `URBACKUPOS_REQUIRE_RESTORE_NAMESPACE=1` macht auch bekannte Hostverweigerungen zum Fehler für echte Qualifikationsläufe. Lokal auf Rocky10 bestand diese strikte Prüfung einschließlich positivem Profil und aller Negativfälle. Produktive Namespace-/Capabilityregeln und Host-Sicherheitskonfiguration bleiben unverändert. Der nächste CI-Lauf muss die tatsächliche AppArmoridentität und den Gesamtstand noch belegen.

## Nächster CI-Fortschritt und Coverage-Kindprozess

[0134062 / Lauf 41287579395](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41287579395): macOS/Windows, Crossbuilds, Scan und Format/Fuzz bestanden. Ubuntu bestand nun Unit-Tests, Vet, die echte synthetische Browserprobe und den nativen Entwicklungsupdate-/Rollbacktest. Der anschließende Race-/Coverage-Schritt scheiterte an `processwatch`.

Der Fehler wurde lokal mit denselben Race-/Coverageoptionen tatsächlich reproduziert. Der kontrollierte Go-Testkindprozess meldete zunächst PASS und dann Exit 2, weil sein von `nativeexec.Command` vorgegebenes privates TMPDIR `<scratch>/tmp` in der Fixture nicht existierte; Go konnte dort keine Coverage-Temporärdateien anlegen. Die Fixture erstellt nun dieses eigene Verzeichnis vor Start und erfasst Kinddiagnosen für künftige Fehler. Kein Exitcoderemapping, kein Abschalten der Instrumentierung und keine produktive Monitoränderung. Danach vollständige Processwatch-Race-/Coverageprüfung bestanden (2,124 s). Die CI protokolliert die Namespace-Verfügbarkeit zusätzlich ausführlich, damit ein nicht qualifiziertes Hostprofil sichtbar bleibt.

Bereinigte lokale Coveragebelege:

- [tatsächlicher Coveragefehler vor Fixturekorrektur](evidence/2026-11-01-processwatch-coverage-red.txt).
- [Race-/Coverageprüfung nach Korrektur bestanden](evidence/2026-11-01-processwatch-coverage-green.txt).

## Bestätigter grüner Gesamtstand

[9a66ad8 / Lauf 41288698369](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41288698369) endete erfolgreich: alle acht Jobs einschließlich Linux/macOS/Windows, Race/Coverage, synthetischem Browser, Entwicklungsupdate/Rollback, Schwachstellenscan, Format/Fuzz, Crossbuilds und Entwicklungskanalveröffentlichung.

Der ausführliche Ubuntu-Schritt bestätigt die tatsächliche bekannte Hostverweigerung mit `AppArmor current="unprivileged_userns (enforce)"`, Restriktion `1`, aktiviertem AppArmor `Y`, Ambient `0x240000` sowie Effective/Permitted `0`. `Enter` verweigert vor Root-/Mountzugriff. Der positive Profilsubtest ist ausdrücklich SKIP, alle fünf negativen Namespace-/Mapping-/Capabilityfälle sind PASS. Keine native Ubuntu-Restorefreigabe aus diesem CI-Erfolg; positiver Namespace-/Restorebeleg bleibt die echte dokumentierte Rocky10-Qualifikation. Keine Hostrichtlinie oder Kosteneinstellung geändert.
