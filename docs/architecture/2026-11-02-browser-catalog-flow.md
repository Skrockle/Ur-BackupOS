# Dateibaumauswahl am gemeinsamen Browserowner — #17/#19

## Kontext und Status

2. November 2026; Projektentwicklung, vorläufig entschieden für das private Linux/amd64-Entwicklungsprofil. REQ-RESTORE-001/002, REQ-UI-001–005, SEC-004/005/011/016/020. Native Katalogaufträge und der frische CatalogResult-Owner sind vorhanden; die bisherige Texteingabe ist kein Dateibaumbrowser.

## Optionen und Entscheidung

Die gemeinsame Go-SSR-Form erhält eine Dateikatalogvariante. Ein geschütztes POST aus der Restorevorbereitung legt explizit einen eigenen Metadatenauftrag über CreateCatalogRequest an. Die stabile Katalogkennung wird aus der zufälligen Restoreentwurfskennung abgeleitet, identischer Retry bleibt derselbe Auftrag. Ein anderer Punkt oder ein anderes Ziel unter derselben Kennung wird verweigert; für einen neuen Entwurf die Vorbereitung neu öffnen. Kein automatischer Refresh, zusätzlicher Runner, JSON-CORS-Fallback oder Browser-Vaultzugriff.

POST-Navigation trägt ausschließlich opake Auftrags-/Punkt-/Zielkennungen, relative Verzeichnis-/Auswahlpfade und begrenzte Seitenoffsets im Body. Sitzung, Origin, CSRF, strenge skalare Felder und die bestehende 64-KiB-Restoreformgrenze bleiben gemeinsam. Der Katalogjob wird vor jeder Ansicht frisch über CatalogRequest dem gewählten Punkt/Ziel zugeordnet und CatalogResult prüft erneut die Leserechte. Seiten maximal 25 Einträge. Relative Pfade sind escaped Literaltext, niemals Übersetzungsschlüssel.

Die bestehende Formkomponente erhält eine eingebettete Katalogtabelle mit Typ, Dateigröße, mtime/UTC und explizitem Öffnen/Hinzufügen. Die Auswahl ist eine kanonische begrenzte Pfadmenge über literalpaths, keine Tabellen-Bulkaktion. Verzeichnisnachkommen werden durch ihren ausgewählten Elternpfad abgedeckt; Entfernen wirkt auf den Entwurf. Öffnen/Hinzufügen sind nur aus der frisch gelesenen Seite bzw. dem aktuellen Verzeichnis/Parent zulässig, Seitenwechsel nur auf die tatsächliche vorige/nächste Seite. Symlinks bleiben Blätter. Nicht literal darstellbare Namen werden sichtbar, aber ohne Hinzufügen dargestellt. Ganze Quelle ausschließlich über eine ausdrücklich beschriftete Aktion für `.`. Auswahl übernehmen kehrt als geschütztes POST mit denselben Werten/Restorekennung in die bestehende Vorbereitung zurück; danach unveränderte Vorschau und atomare Anlage. Die Kataloganzeige ist keine Restore-Startfreigabe.

available zeigt Daten und Ablaufzeit, queued/running/reconciling ehrlichen Zustand mit manuellem Aktualisieren. Leere Verzeichnisse haben eigenen Text. expired/failed/unavailable geben keine Dateiauswahl frei und erklären die Wiederaufnahme über eine neue Vorbereitung. Kein stiller Retry mit neuer Kennung. Keine Pfade in URL, Storage oder Diagnoseartefakten.

Benannte Submitbuttons müssen ihren gewählten Namen/Wert trotz gemeinsamem Busy-Disable übertragen. Der gemeinsame Pendingowner übernimmt genau den ausgewählten Buttonwert als Hiddenfeld vor Disable; Browserregression prüft das tatsächlich übermittelte Kommando. Bestehende namenlose Submitbuttons behalten ihren Ablauf.

## Sicherheitsbewertung

Schutzgüter sind vertrauliche Backupmetadaten, Steuerzustand und gesunde Kopien. Browserwerte bleiben untrusted; weder Root-/Snapshot-/Digestpins noch Zeit werden übernommen. Frische Scope-/Widerrufsprüfung am gemeinsamen Store und CatalogResult verhindert Wiederverwendung alter Seiten als Grant. Manipulierte Seiten-, Pfad-, Entwurfs-/Punkt-/Zielwerte und mehrere gleichzeitige Aktionen werden verweigert, ohne Restorejob oder Zielbox. Anlage nutzt denselben atomaren Auditowner, Replays dieselbe Absicht. Keine Datenlöschung, Migration, Secrets oder ursprüngliche Quellreads im Browserhandler. Expiry/Backendfehler bleiben gesperrt, vollständige Katalog-/Restore-Recovery bleibt beim vorhandenen nativen Owner.

Alternative clientseitiger Baum würde mehr vertraulichen Zustand und eine zweite Navigationslogik benötigen; direkte Engineaufrufe würden native Sperren/Admission umgehen und sind ausgeschlossen. Die SSR-Variante teilt die vorhandenen Sprach-/Theme-/Form-/Fehler-/Unsavedowner. Verbleibend: kompromittierter berechtigter Server/Browser kann freigegebene Metadaten lesen; breitere Plattform-, unabhängige Accessibility-/Sicherheits- und VM-Abnahme sind weiterhin Produktgates.

## Ausführung und Nachweisvertrag

1. Tests für echte TLS-/Session-/CSRFformanlage, stabile Retry-ID, pending/available/empty/expired, Scope/Widerruf und Manipulationen zuerst.
2. Gemeinsame Form-/Browserhandler erweitern, DE/EN-Texte und UX-/Designvertrag pflegen.
3. Tatsächlicher Chromiumablauf für Öffnen/Seiten/Hinzufügen/Entfernen/Übernehmen/Vorschau/Anlage, leere/abgelaufene Ansicht, beide Sprachen/Themes, Tastatur, 390px, axe und keine privaten URLs/Storage.
4. Native gemeinsame Serverprobe mit realem Katalog und Browserformularen zusätzlich zur synthetischen UIprobe. Go/Test/Vet/Race und Crossbuilds, CI, Commit-/Issuenachweise getrennt von Produktfreigabe.

Keine Änderung an Backupformat/Schema. Privates Catalogs-Profil bleibt ausdrücklich opt-in; vorhandene Profile erhalten keine stillen Fähigkeiten. Fehlende Katalogfähigkeit lässt den bisherigen manuellen Restoreablauf verfügbar. Bei unbekanntem Anlageabschluss dieselbe Kennung lesend/erneut prüfen; neue Kennung nicht automatisch erzeugen.
