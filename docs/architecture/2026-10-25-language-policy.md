# Verbindliche Sprach- und Wartungsentscheidung

Stand: 25. Oktober 2026. Status: festgelegt auf Nutzerauftrag zur frühzeitigen Vereinheitlichung. Diese Entscheidung präzisiert das technische Gesamtkonzept und ersetzt dessen bisherige React-/TypeScript-Festlegung. Sie implementiert noch keine Oberfläche oder zusätzlichen Clients.

## Entscheidung

Go ist die gemeinsame Programmiersprache für sämtliche selbst entwickelten produktiven Dienste, Clientkerne und Fachlogik: Controller, Jobsteuerung, HTTP-/UI-Handler, Agenten, privilegierte Helper, Backendadapter, Update-/Recoverywerkzeuge und CLI. Das gilt auch für den späteren Mac-Client auf Apple Silicon und Intel. Betriebssystemabhängige Implementierungen liegen in Go-Plattformadaptern mit Build-Tags; gemeinsame Regeln bleiben in gemeinsam getesteten Paketen.

Ein gemeinsames Go-Modul und eine pro Produktrelease festgelegte Werkzeugkette bilden zunächst die Codebasis. Mehrere ausführbare Programme sind erlaubt und bleiben wegen ihrer unterschiedlichen Rechte getrennte Prozesse. Gleiche Sprache bedeutet weder einen einzigen privilegierten Prozess noch für alle Plattformen identische Betriebssystemaufrufe.

## Oberfläche

Die Produktoberfläche wird serverseitig mit Go und `html/template` gerendert. Gemeinsame Layouts, Komponenten und CSS definieren alle Produktseiten. Templates und statische Dateien werden mit `embed` in das Controllerartefakt aufgenommen. Diese Kombination wird von der Go-Standardbibliothek unterstützt: [HTML-Templates](https://go.dev/doc/articles/wiki/), [eingebettete Dateien](https://go.dev/pkg/embed/).

HTML und CSS bleiben notwendige Darstellungsformate. Kleines frameworkfreies JavaScript ist ausschließlich für Browserinteraktion und Fortschrittsanzeige zulässig. Es enthält keine eigenen Backup-, Berechtigungs-, Retention-, Validierungs- oder Updateentscheidungen. Maßgebliche Validierung erfolgt in Go; Browserprüfungen dürfen nur ergänzende Bedienhilfe sein. Authentifizierung, CSRF-Schutz und Autorisierung liegen in den Go-Handlern. Templates ersetzen keine Sicherheitsprüfung.

Es gibt keine React-/TypeScript-Anwendung und keine Node-/npm-Anwendungstoolchain für das Produkt. Kernabläufe verwenden serverseitige Formulare; dynamische Ansichten erhalten begrenzte Aktualisierungspfade. Einheitliches Layout, Tastaturbedienung und nachvollziehbare Fehlerzustände bleiben dieselben Abnahmeanforderungen wie bisher. Browser-Abnahmetests dürfen externe Werkzeuge wie Playwright verwenden; sie begründen keine zweite produktive Implementierung.

## Eng begrenzte Ausnahmen

| Bereich | Zulässige Ausnahme | Grenze |
| --- | --- | --- |
| Unraid und Installation | Deklarative Plugin-/Paketdefinitionen und minimale von der Plattform benötigte Start-/Installationsskripte. | Installieren, starten, stoppen und den Go-Agenten anbinden. Keine Auftragssteuerung, Sicherungslogik oder zweite Einstellungsoberfläche in Shell/PHP. |
| Betriebssystemintegration | Native Paketmetadaten, systemd-/launchd-/Windows-Dienstkonfiguration, Signierung und Notarisierung. | Dienst- und Paketintegration; der Agentenkern bleibt Go. Notwendige fremdsprachige SDK-Brücken werden vor Einführung mit Umfang und Tests begründet. |
| Daten und Betrieb | SQL-Migrationen, JSON, YAML, HTML/CSS und Container-/Dienstdefinitionen. | Daten-/Konfigurationsformate; ausführbare Fachlogik bleibt Go. |
| Fremdkomponenten | Unveränderte restic-/SQLite-/System- und Datenbankwerkzeuge. | Versionierte Integration über geprüfte Adapter. Keine Neuentwicklung oder Portierung ihrer Krypto-/Dedup-/Kompressionsengines wegen der Sprachregel. Der frühere PBS-Containerpfad ist gestoppt; PBS-Tools gehören nicht zum v1-Umfang. |

Kein eigener Python-, Rust-, C#-, Swift-, PHP- oder Shell-Dienst wird als paralleler Anwendungskern eingeführt. Auch Wartungs-, Migrations- und Recoverylogik wird in Go umgesetzt; Skripte delegieren nur den notwendigen Plattformstart. Externe Build-/Testwerkzeuge werden im Release-/CI-Verfahren versioniert, ohne daraus neue Produktdienste zu machen.

## Wartungsvertrag

- Gemeinsame API-/Modellpakete, Fehlerkonventionen und versionierte Protokolle; keine kopierten Clientimplementierungen pro Betriebssystem. Plattformadapter melden tatsächliche Fähigkeiten. Native Restoretests bleiben Voraussetzung jeder Clientfreigabe.
- Gemeinsame Prüfungen: `gofmt`, `go vet ./...` und `go test ./...`; zusätzliche Adapter- und Integrationstests passend zur jeweiligen Plattform. Cross-Build allein gilt weiterhin nicht als Laufzeitnachweis.
- Werkzeugkette und Abhängigkeiten werden pro Release festgelegt. Go-Quellen, UI-Vorlagen und Browserassets bilden ein getestetes Produktrelease. Native Bibliotheksbindungen sind explizite Abhängigkeiten; ein Go-Build ist nicht automatisch statisch oder ohne plattformspezifische Voraussetzungen.
- Eine neue produktive Sprache benötigt vor ihrer Einführung eine dokumentierte Architekturänderung mit zwingendem Plattformgrund, Wartungsverantwortung, Build-/Testpfad und Update-/Rückfallstrategie. Bequemlichkeit für einen einzelnen Adapter genügt nicht.

## Abgewogene Alternativen und Folgen

Go mit React/TypeScript würde zwei Anwendungssprachen und getrennte UI-Abhängigkeiten erfordern. Ein Wechsel aller Dienste auf TypeScript würde die vorhandene Go-Basis aufgeben und eine zusätzliche Laufzeit für native Agenten vorsehen. Die gewählte Go-Lösung führt die bestehende Implementierung fort und bündelt die Fachlogik sowie den Anwendungsbuild.

Der Preis ist eine bewusst serverorientierte Oberfläche: Aufwendige Browserinteraktionen müssen mit kleinen Browsermodulen und klaren Handlern umgesetzt werden. Go hebt Unterschiede bei Dateizugriff, Metadaten, Snapshots oder Paketierung nicht auf. Diese bleiben getestete Plattformadapter innerhalb desselben Wartungsmodells.

## Sicherheitsbewertung dieser Entscheidung

Betroffene Anforderungen: REQ-ARCH-002, REQ-ARCH-003, REQ-UI-001, REQ-CLIENT-003 sowie SEC-001–SEC-006, SEC-008, SEC-011, SEC-016 und SEC-018. Die Entscheidung vereinheitlicht die eigene Implementierung, ändert aber weder Repositoryformate noch Rechte- oder Schlüsselbesitz. Untrusted Eingaben bleiben Browseraufrufe, Agentenberichte, Dateipfade, Backupinhalte und Toolausgaben. Kompromittierte Clients/Browser und manipulierte Eingaben bleiben ausdrücklich Teil des Bedrohungsmodells.

| Sicherheitsfolge | Vorgabe und Nachweis |
| --- | --- |
| Gemeinsame Sprache darf Privilegien nicht zusammenlegen. | Controller, Netzwerkagent und privilegierter Helper bleiben getrennt; Helper- und Rollen-Negativtests erforderlich. |
| Serverseitige Templates verarbeiten angezeigte untrusted Werte. | Nur mitgelieferte Templates verwenden; Backup-/Benutzereingaben nicht als Templates oder ungeprüft als vertrauenswürdiges HTML/JS ausführen. XSS-, CSRF- und Autorisierungstests vor UI-Freigabe. |
| Eine gemeinsame Abhängigkeit kann mehrere Programme betreffen. | Gemeinsamer Abhängigkeits-/Releaseüberblick, verifizierte Artefakte und erneute Prüfung aller betroffenen Programme nach Sicherheitsupdates. |
| Native Adapter und externe Prozesse bleiben Angriffsflächen. | Plattformrechte, Argument-/Pfadvalidierung, sichere Secretübergabe und Restoretests pro Plattform/Backend. Go allein beweist keine sichere Integration. |

Alternativen wurden nach zusätzlicher Laufzeit-/Abhängigkeitsfläche und Wartungsumfang bewertet; die Wahl der Sprache ist kein Beleg für geringere tatsächliche Schwachstellenzahlen. Bestehende M0a-Tests und Cross-Builds stützen nur die dortige Modell-/Buildaussage. UI, native Mac-Integration und Produktupdatepfade sind noch nicht implementiert und erhalten bis zu ihren Sicherheits-/Restoreprüfungen keine Betriebsfreigabe.

Rückfall: Die bisherige Go-Modellbasis bleibt unverändert nutzbar; es gibt noch keine zu migrierende React-Oberfläche. Eine spätere Änderung dieser Entscheidung benötigt erneut einen dokumentierten Sicherheits-/Wartungsvergleich. Offene Implementierungsnachweise betreffen die künftigen Komponenten und werden nicht als bereits erledigt bewertet.
