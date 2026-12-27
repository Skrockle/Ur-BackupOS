# Browserablauf für isolierte Restoreaufträge

1. November 2026, #17/#19. Vorläufige Entwicklungsentscheidung. REQ-UI-001–003, REQ-RESTORE-001/002; SEC-005/006/008/011/016/020.

## Entscheidung und gemeinsame Owner

Die bestehende Go-Oberfläche erhält Auswahl → konkrete Metadatenvorschau → dauerhafte Restoreabsicht → gespeichertes Auftragsdetail. Gemeinsame browserForm-/browserConfigurationForm-/browserField-/Templateowner, Session/CSRF, Sprachen und Themes bleiben maßgeblich. Kein zweites UI-/Queue-/Secret-/Validierungssystem. Nur ausdrücklich provisionierte automatische private Restoreprofile. Rollen/Scopes aus bestehender RestoreNew-Policy; Recovery und fehlendes Profil sperren.

Auswahllisten zeigen nur passende erfolgreiche Backupjobs und konfigurierte opake Ziel-IDs im vollständig autorisierten Bereich. Pfade zunächst explizit literal, eine relative Auswahl je Zeile, höchstens 32; `.` ausdrücklich für ganze Quelle. Das ersetzt nicht den noch ausstehenden nativen Dateibaumbrowser. Vorschau nennt Quelle/Repository/Point/Ziel/kanonische Auswahl, neue isolierte Zielbox und fehlende native Existenzbestätigung. Kein Root, Digest, Snapshotreferenz oder Secret im Browser/URL/Storage. Keine Überschreib-/Hookoption.

## Sicherheitsprüfung

Schutzgüter sind Originalkopien, Restoreinhalte, Identitäten, Schlüssel und Controllerzustand. Untrusted sind alle Formwerte einschließlich versteckter Felder. Frische Vorschau/Anlage über dieselben geprüften Stateowner; private Runtimebindings bleiben serverseitig. Keine Autorität aus Vorschauseiten oder versteckten Angaben. Stabile zufällige Auftrags-ID über Vorschau/Fehler/Retry; kein automatischer neuer Auftrag bei Antwortverlust. Idempotenz bleibt beim atomaren CreateRestoreRequest. Die explizite letzte Aktion heißt Restoreauftrag anlegen und bestätigt nur dauerhafte Absicht, nie Restoreabschluss.

Gemeinsamer Formularparser erlaubt ausschließlich feste Felder, keine Duplikate; nur Restoreformulare haben 64-KiB-Transportlimit für percentkodierte bestehende 16-KiB-Auswahl. Gemeinsame Textarea-Variante, ausreichende Zeilen, globale Tokens, resize:none, automatisch wachsende Höhe mit erreichbarem Scrollbereich; derselbe Unsaved-Guard berücksichtigt Textareas. Read-only-Vorschau als benannte gemeinsame Formvariante mit versteckten Werten und escaped Anzeige. Auswahl ändern sendet CSRF-geschützt an dieselbe Auswahlseite und erhält Eingaben. Deutsch/Englisch/Dark/Light/System, Fehler mit Felderhalt/Fokus, keine privaten Queryparameter. Erfolg 303 auf bestehendes Jobdetail, Abbrechen zurück zur Auftragsliste. Keine UI-Action ohne tatsächlichen Owner.

## Nachweise und Grenzen

Go-Tests prüfen Rollen/Scopes, CSRF/Duplikate, Werteerhalt, Vorschau ohne Auftrag, veränderte/ungültige Auswahl, idempotente Anlage und echte Details. Browserprobe für beide Sprachen/Themes, 390px, Tastatur/native Selects, Textarea/Unsaved, Vorschau/Anlage/Fehler, Accessibility und keine externen Requests. Strikter Premiumaudit und Design-/Tokenabgleich. Native mTLS-/Runnerqualifikation bleibt separat erhalten; Browserfixture mit synthetischen Statepunkten ist kein nativer Backupnachweis. Kein Schema-/Backupformatwechsel, kein Init/Migrate, keine Host-/Cloud-/Poweraktion. Vollständiger Dateibaum-/Plattform-/ACL-/Ausfall-/unabhängiger Betriebsnachweis bleibt v1-Gate.

## Ergänzung vom 2. November: gespeicherte Auswahl im Detail

Das bestehende Auftragsdetail liest die Restoreabsicht ausschließlich über `Store.RestoreRequest` mit frischer Objektberechtigung. Sichtbar werden Pointjob-ID mit Verweis auf sein bestehendes Detail, opake Ziel-ID, Anlagezeit in UTC und kanonische Pfade. Keine privaten Bindungsdigests oder Snapshotreferenzen. Dateipfade werden als escaped literaler Text ausgegeben, niemals durch den Übersetzungskatalog verändert. Ein historischer Restorejob ohne lesbare Absicht behält seine Statusansicht mit ausdrücklichem Verfügbarkeitshinweis; weder geratenes Ziel noch nachträgliche Absicht/Startautorität. Dies ist eine Metadatenansicht, kein neuer Grant oder nativer Abschlussbeleg.

## Ergänzung vom 27. Dezember: Ablauf der v1-Oberfläche

`GET /admin/restores/new` nimmt jetzt `source` oder `point`, beides öffentliche Kennungen. Sie wählen nur vor, was die Seite zeigt. Angeboten werden ausschließlich gelungene Backups, deren Plan ein Restoreziel im freigegebenen Bereich hat; andere Kennungen ergeben 404. Vorschau und Anlage prüfen Rechte, Stand und Ziel unverändert erneut, weitere Parameter und jeder Parameter an POST bleiben gesperrt.

Die Seite ist ohne Restoreprofil und für Prüfer lesbar und nennt dann nur, welche Voraussetzung fehlt. POST bleibt für sie gesperrt. Dateipfade erscheinen weiterhin nicht in der URL. Ziel ist immer eine neue isolierte Zielbox; ursprünglicher Ort, anderer Rechner und Überschreiben aus dem Entwurf fehlen, weil es dafür keinen geprüften Owner gibt.
