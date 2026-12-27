# Exklusive dauerhafte Restorezielbox

31. Oktober 2026, #17/#14; Ergänzung zu Schritt 4 der [Restoreabsicht](2026-10-31-durable-restore-intents.md). Entwicklungsentscheidung, keine Produktfreigabe. REQ-RESTORE-001/002, REQ-ARCH-002, REQ-JOB-001; SEC-006/011/012/016/019/020/021.

## Entscheidung und Arbeitsvertrag

Ein gemeinsamer interner `restoretarget`-Baustein erzeugt ausschließlich eine neue Box unter der opaken privaten `restorebinding`-Elternwurzel. Er besitzt keine Netzwerk-, Vault-, Claim- oder Startautorität. Der tatsächliche Adapterowner muss aktuellen Claim/Admission, Pointprüfung, Zielprofil und geschützten Journalpfad liefern; der Baustein ersetzt diese Owner nicht. Kein freier Rootpfad aus Requestdaten.

Vor der ersten Zielmutation wird eine begrenzte unveränderliche Reservation im geschützten Journal dauerhaft publiziert: Job/Policy/Execution/Versuch, Digest der tatsächlichen Restoreabsicht und Fingerprint der privaten Zielbindung. Der Boxname ist deterministisch an die kanonische ExecutionID gebunden. Danach ausschließlich mkdir ohne Existenzfallback; vorgefundenes Verzeichnis wird niemals übernommen, auch wenn es leer ist. Gehaltene Eltern-/Boxfähigkeiten, identischer nativer Root und dauerhafte Verzeichnisflushes sind vor Readybeleg erforderlich. Ready bindet Reservation und tatsächliche Boxidentität. Journal und Elternroot dürfen nicht überlappen.

Wiederöffnung liest ausschließlich vollständige passende Reservation/Readybelege und prüft die aktuelle Eltern-/Boxidentität. Sie erzeugt kein Ziel, bereinigt nichts und setzt keinen fehlenden Beleg fort. Reservation ohne Ready, Ziel ohne Beleg, ausgetauschte Wurzel, Symlink, fehlerhafter Flush oder geänderte Bindung führt zu Abgleich/Blockierung. Nach Prozessverlust bleiben vorhandene Bytes erhalten. Auch ein vollständiger Readybeleg ist kein Nachweis eines ungestarteten Prozesses: Die Box wird nach Wiederöffnung nie als frisch freigegeben. Vor Launch muss ein live ausschließlich vom Preparepfad stammender Handle zusätzlich leer und unverändert sein; Prozess-/Abschlussjournal bleibt separater Owner.

## Sicherheitsprüfung

Schutzgüter sind bestehende Originale, Teilrestores, Zielidentität und Journale. Angreifbare Eingaben sind Kennungen, Digests, Journalinhalt und Dateisystemeinträge. Begrenzte strikte Datensätze, opake Bindung, kanonische ExecutionID, gehaltene Fähigkeiten und mkdir-exklusiv verhindern Pfadübernahme und stilles Überschreiben. Keine rekursive Bereinigung oder Löschung, keine Hooks/Autostarts, keine zusätzliche Secretfreigabe. Journal muss vor tatsächlichem Produktanschluss in die geschützte private Adapterkonfiguration und globale Recoveryinventur aufgenommen werden. Same-user/root-/Host-/Mountkompromiss und echte Medienpersistenz bleiben eigene Freigabegates; Directoryidentity ist kein Dateisystem-/Mountqualifikationsnachweis.

Verworfen: zufälliger neuer Retryname nach Abbruch, Übernahme eines vorhandenen leeren Ziels, Journal in der Workerbox, Ready aus Dateiexistenz, Fortsetzung einer halbfertigen Reservation und automatische Bereinigung. Zwei Dateienysteme werden nicht als atomar ausgegeben: Reservation und Ready machen die Zwischenzustände ausdrücklich sichtbar und sperren sie.

## Ausführung und Nachweise

Zuerst Tests für frische leere Box/Ready/Wiederöffnung, Reservation vor Zielmutation, Wiederholung/anderer Versuch, belegtes Ziel, Inhaltserhalt, Root-/Boxtausch, Symlink und unvollständiges Journal. Fehler-/Flush-/Prozessverlustproben mit neuen synthetischen privaten Zielen. Anschließend Adapteranschluss mit aktuellem Claim und tatsächlicher Pointqualifikation; noch keine Prozess-/Restorefreigabe durch den isolierten Baustein. Keine neuen Fremdmodule und keine Schema-/Backupformatänderung. Paketabnahme/v1 bleibt offen bis vollständiger Runner-/Launcher-/Abschluss-/Plattformnachweis.

## Begrenzter Adapteranschluss

`Adapter.PrepareRestoreTarget` qualifiziert aktuellen Restoreclaim und Punkt am gemeinsamen Vaultowner neu, prüft alle bekannten privaten Adapterwurzeln gegen den Zielparent und hält den Callback bis Ende. Ein explizites `Config.RestoreTargets` wird unveränderlich im Runtimebundle gepinnt; Standard und Serveranbindung bleiben aus. Ältere Programme bzw. ein nachträglich abgeschaltetes Flag passen nicht zu den geänderten Bundlebytes. Bestehende Runtimes werden nicht automatisch erweitert.

Das Journal liegt ausschließlich unter dem privaten Adapterruntime mit festem Executionnamen. Vor weiterer Anlage darf kein vorheriges Targetjournal vorliegen. Jeder solche Eintrag sperrt derzeit die gemeinsame Recoverybarriere; der spätere Prozess-/Ergebnisowner muss diese Inventur vollständig übernehmen. Fehler nach möglicher Reservierung/Anlage markieren den Adapter unsicher. Keine Start-/Secret-/Commitautorität aus einem früheren Pointresultat oder einer wiedergeöffneten Box. Die normale ClaimScope bleibt backup, kein automatischer Restore-/Retrypfad. Dieses vorläufige Fencing ist eine ausdrückliche Entwicklungssperre, keine vollständige Restore-Recoveryimplementierung. Ein Restore-only-Recoveryprofil ohne verfügbare Source ist vor Produktfreigabe ebenfalls noch erforderlich; Wiederöffnung des aktuellen Backup-/SourceProcess-Runtime verlangt weiterhin die Quelle.

Bei historischem Zugriff auf eine konsumierte Box wird inzwischen die tatsächliche Directoryidentität unter dem unverändert privaten Elternroot geprüft, ohne restaurierte Rootrechte wie 0755 als neuen Frischestatus zu missdeuten. Erststart behält strikt private/leere Ausgangsrechte; Wiederöffnung bleibt nie frisch. Der [gemeinsame Prozessowner](2026-10-31-managed-restore-process.md) sperrt seine Zielfähigkeit zusätzlich bis zur bestätigten Prozessruhe.

Seit dem 27. Dezember 2026 erkennt die Box ihr Verzeichnis nach einem Neustart über Dateisystemkennung und Inode statt über die Gerätenummer: [Verzeichnisse wiedererkennen](2026-12-27-directory-identity.md).
