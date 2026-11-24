# AP17: Persistente Jobzustände als getrennte Fachmetriken

24. November 2026, Hermes; vorläufig entschieden. Gitea #20, REQ-MON-001/002/003/005; SEC-008/020/022. Ergänzt den [Metrikvertrag](2026-10-25-prometheus-monitoring.md). Der bisherige Server bindet ausschließlich leeren Snapshotzustand; reale Jobzustände bleiben unsichtbar. Schema 18 speichert weder einen universellen Abschlusszeitpunkt noch qualifizierten Quellzeitpunkt aller Backends. Deshalb keine falschen RPO-, Prüf-, Agentenfrische- oder Erfolgszeitwerte aus Jobstatus bilden.

Ein unabhängiger, begrenzter Hintergrundleser übernimmt ausschließlich fünf SQLite-Jobzustandsummen vom gleichen Storeowner in den vorhandenen speicherbasierten Collector. Separate Timestamp-/Validitätsfamilien zeigen die Teilabdeckung; der vollständige Fachsnapshot bleibt ungültig. Alternative synchroner Scrape mit Datenbank-I/O verworfen (Last- und Ausfallkopplung). Die Statistik ergänzt den bestehenden lokalen mTLS-Metadatenpfad, fügt keinen externen Listener hinzu.

1. Schutzgüter sind Backupverfügbarkeit, vertrauliche Bestandsdaten und korrekte Metriksemantik. Keine IDs, Public Keys, Referenzen, Pfade oder Fehlertexte in zusätzlicher Ausgabe.
2. Keine per Anfrage erteilte Storage-/Statusautorität. Der Metrics-Principal erhält nur die bisherige Route; Status, Agent und Browser gewinnen keinen Zugriff.
3. Ein Hintergrundzyklus nimmt den vorhandenen Store-Gate nur wenn frei, liest genau eine Aggregate-Abfrage mit 100 ms Kontext, und wird alle fünf Sekunden ausgelöst. Bei belegtem Gate, Schema-/DB-Fehler oder nicht monotoner Beobachtung nicht erneut sofort versuchen. Ungültige Beobachtung löscht die fünf Zustandswerte; behält nur letzten akzeptierten Erfassungszeitpunkt. Kein Freigabe- oder Startgate.
4. Keine Secret-, Netz- oder Backendzugriffe aus der Sammlung. Nur bestehender Shared Store und mTLS-Owner. Recoveryadministration bleibt vom Sampler ausgenommen.
5. Eine laufende/abzugleichende Ausführung wird nicht in Erfolg oder Backupbereitschaft übersetzt; terminale Jobs sind gespeicherter Jobzustand, keine Inhaltsprüfung oder aktuell verfügbare Kopie.
6. Neustart baut die Sicht erst nach neuer Beobachtung aus persistentem Zustand auf. Keine Altwerte ohne Zeitbeleg; bestehende Store-Übernahme fencet alte Claims separat. Kein Restore-, Schema- oder Backendformatwechsel.
7. Ein Goroutine-Owner, geschlossen vor normalem Store-Abbau; nicht auf externen Scrape oder offenen Socket warten. SQLite-Zeitbudget begrenzt den kurzen internen Gate-Hold; keine zweite Datenbank, kein Schema-/Indexumbau.
8. Kein Live-RPO, keine Abschluss-/Archiv-/Restorezeit, kein Nachweis externer Alarme, eines getrennten Monitoringlisteners, Last auf Produktionsdaten oder Produktfreigabe.

Prüfung: mTLS am echten Loopbackserver mit persistenten Zuständen, Neustart und Scope-Negative; Store-Gate-Belegung und ungültige Beobachtung; native Jobprobe zusätzlich separat, ohne externen Metrikserver.
