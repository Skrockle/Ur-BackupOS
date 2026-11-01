# Gemeinsamer Owner für Restoreauswahl und Vorschau

1. November 2026, #17. Vorläufige Entwicklungsentscheidung. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-006/008/011/016/020.

## Kontext und Entscheidung

Die öffentliche Oberfläche darf Policy, Snapshotreferenz und Ziel-Digest nicht als Autorität aus Formularen übernehmen. Der gemeinsame Stateowner erhält deshalb eine begrenzte Vorschau aus Pointjob-ID, literalen Pfaden und bereits privat geladenem Binding. Er leitet Policy/Quelle/Repository aus demselben erfolgreichen Backupjob ab und prüft aktuelle RestoreNew-Rechte sowie private Zielidentität. Die Vorschau enthält nur opake IDs und kanonische Auswahl; keine Rootpfade, Secrets, Digests oder native Existenz-/Gesundheitsbehauptung.

Der Anlageowner für diese Auswahl verwendet dieselbe Ableitung und den bestehenden CreateRestoreRequest-Owner. Zwischen Vorschau und Anlage wird frisch geprüft; ein alter Vorschaurückgabewert ist kein Grant. CreateRestoreRequest behält die endgültige Rechte-/Point-/Zielprüfung und atomaren Job/Intent/Audit. Alternative wäre Ableitung in einzelnen HTTP-/UI-Handlern; dies würde Sicherheitslogik duplizieren. Eine weitere native Katalog-/Secretpipeline wird nicht eingeführt.

## Sicherheitsprüfung

Schutzgüter sind Kopien, Restoreinhalt, Rechte, Schlüssel und Steuerzustand. Untrusted sind IDs und Pfade, nicht das opake private Binding. CanonicalPaths begrenzt Anzahl/Länge und verweigert Traversal; aktuelle Identität wird im gemeinsamen Vault-Transaktionsowner authentifiziert. Erfolgreicher Backupstatus ist nur Metadatenvoraussetzung; native Point-/Auswahlprüfung bleibt beim tatsächlichen Runner. Kein Ziel, kein Lock, keine Queue, keine Secretausgabe aus Vorschau. Recovery verweigert den Pfad vor jeder Auditmutation. Bei Fehler wird kein partielles Ergebnis zurückgegeben. Akzeptierte Metadatenvorschau verbraucht wie bestehende Metadatenleser keinen Änderungsledger; Ablehnungen werden durch denselben Owner protokolliert, ohne Dateipfade. Geräte/Mounts, volle Medien, Plattform-/ACLprofile und unabhängige Abnahme bleiben Releasegates.

## Ausführung, Nachweis und Rückfall

Punktprüfung mit vorhandener Restoreanlage teilen. Vorschau/Anlage anhand synthetischer Statefixtures prüfen: kanonische Auswahl, kein Job/Intent/Lock/Ziel, keine internen Daten in serialisierter Vorschau, falsche Rollen/Scopes, Revocation zwischen Vorschau und Anlage, veränderter Point, ausgetauschter Zielroot, Recovery und identische Retryanlage. Go/Vet/Race. Keine Schema-/Formatänderung und keine Migration. Fehler behalten vorhandene Kopien/Intents/Locks. Öffentliche HTTP-/Browseranbindung sowie echte durchgehende Bedienprobe folgen separat, keine Produktfreigabe aus dem Statebaustein.
