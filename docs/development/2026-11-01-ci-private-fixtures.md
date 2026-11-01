# Wieder laufende CI: private Testpfade und Namespace-Diagnose

1. November 2026, #14/#17/#32. REQ-ARCH-002; SEC-006/011/016/020/021. Testinfrastruktur, keine neue Plattformfreigabe.

[CI 41285879302 für b61fcea](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41285879302) führte erstmals nach der früheren Kontosperre wieder echte Schritte aus. Schwachstellenscan, Format/Fuzz und Crossbuilds bestanden; die drei Plattform-Testjobs scheiterten tatsächlich. Kein Abrechnungsfehler und kein grüner Gesamtlauf.

macOS meldete vor allem Ablehnungen privater Source-/Restore-/Runtime-/Socketfixtures; Windows scheiterte an der positiven lokalen Pfadschutzfixture. Die Produktprofile verlangen ausdrücklich kanonische Roots. Mit einem symlinkbasierten temporären Stamm ließen sich entsprechende Fixtureablehnungen auf Rocky10 tatsächlich reproduzieren, bevor die Tests angepasst wurden. Gemeinsames `testsupport.TempDir` löst ausschließlich frisch erzeugte Testverzeichnisse auf; Produktpfadprüfungen werden nicht gelockert und echte Alias-/Roottausch-Negativfälle bleiben erhalten. Die kurzen Socketfixtures behalten ihr Längenbudget und kanonisieren ihren selbst erzeugten Stamm. Der Aliasregressionstest verwendet einen frischen Subtest, da Go `T.TempDir` seinen Stamm pro Testinstanz zwischenspeichert.

Go-Gesamttests und Vet lokal bestanden. Die acht betroffenen Pakete einschließlich State/Server bestanden zusätzlich mit bewusst aliasbasiertem kurzem TMPDIR. Der erste lokale Aliaslauf hatte für Unixsockets einen zu langen temporären Stamm; die kurze isolierte Fixture beseitigte diese unabhängige Testpfadgrenze. Kein Wechsel auf TCP und keine gelockerte Socketprüfung.

Ubuntu scheiterte separat im Namespaceprofil mit Exit 82 (unerwartete Capabilitymenge). Der Test gibt jetzt nur die nötigen numerischen Effective/Permitted/Inheritable/Bounding/Ambient-/NoNewPrivs-/Seccomp-Fakten aus. Er bleibt bei Abweichung fehlgeschlagen; kein neues Skip und keine Änderung an produktiven Namespace-/Rechtebedingungen. Die genaue Ursache wird anhand des nächsten tatsächlichen CI-Laufs geprüft, nicht geraten.

Der Produktstand von b61fcea bleibt unverändert, einschließlich vollständig bestandener nativer Rocky10-Race-Matrix (949,973 s). Testfixturekorrekturen sind weder eine tatsächliche macOS-/Windows-Backupqualifikation noch ein Ersatz für die weiterhin fehlende Labor-VM-/Betriebs-/Sicherheitsabnahme. Nur neue private synthetische temporäre Verzeichnisse, keine Produktion/Hostgeräte/Cloud/Power-/Kostenänderung.
