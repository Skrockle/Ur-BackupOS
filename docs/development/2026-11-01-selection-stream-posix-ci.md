# POSIX-Pfadvertrag des nativen Dumpbefehls

1. November 2026, #17/#14. REQ-ARCH-002, REQ-RESTORE-001; SEC-011/020.

CI 41291879562, Windowsjob 124804814737, tatsächlicher funktionaler RED: `TestNativeDumpStreamArgumentsStayLiteralAndCommandBound` verweigert den gültigen Selektor `/`, weil die Linux-Snapshotroot `/source` mit `filepath.IsAbs` auf dem Windows-Testhost geprüft wurde. Native Engine ist ausschließlich Linux/amd64 qualifiziert; ihre POSIX-Kommandovalidierung muss trotzdem auf allen Testplattformen dieselbe Syntax prüfen.

Korrektur: Root mit `path.IsAbs/Clean` statt Host-`filepath` prüfen. Digest-/Versions-/Größen-/Literal-/Backslash-/Kontrollzeichen-/UTF-8-Prüfung unverändert; reale Repositorydateien weiter über Host-`filepath` und gehaltene Plattformowner. Auf Linux sind die bisherigen kanonischen Rootwerte identisch. Keine Windows-Backendaktivierung, keine Aufweichung tatsächlicher Dateiprüfungen oder zusätzliche Plattformqualifikation. Derselbe bereits vorhandene Regressionstest bleibt verpflichtend, kein Skip. Tatsächliche Windows-GREEN erst nach neuem CI-Lauf behaupten.
