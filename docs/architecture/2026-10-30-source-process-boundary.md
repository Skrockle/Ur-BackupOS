# Dateizugriffsgrenze vor nativem Quellenstart

AP05/#15, REQ-CLIENT-002, SEC-006/008/011/016/017. 30. Oktober 2026, Projektentwicklung; vorläufige Entscheidung für einen isoliert qualifizierten Linux-Prozessbaustein. Kein Freeze-/Snapshotprofil und noch keine öffentliche Agentstartfreigabe.

## Kontext, Optionen und Entscheidung

Die reine Quellpfadprüfung verhindert kein Rennen zwischen Prüfung und Dateizugriff. Der native FD-Versuch bindet die Wurzel, beweist aber noch keine Sicherheit bei wechselnden Unterverzeichnissen. Snapshot-/Mountowner bleiben notwendig. Ergänzend wird eine kernelgestützte Zugriffsschicht vor dem nativen exec qualifiziert. Verworfen: ungeprüfter Pfadstring oder ein pauschal lesbares Home-/Systemverzeichnis. Chroot-/Mountänderungen am Entwicklungsrechner und Gerätezugriffe sind nicht Teil dieses Versuchs.

`sourceguard.SealForExec` erhält ausschließlich bereits gehaltene Deskriptoren für Quelle, Repository, private Runtime und geprüftes Programm. Linux/amd64, Landlock ABI mindestens 6; fehlende Unterstützung sperrt diesen Pfad ohne stillen Rückfall. Quelle erhält Datei-/Verzeichnislesezugriff, Repository und Runtime begrenzten Datei-/Verzeichnis-Schreibzugriff, das konkrete Programm Lese-/Ausführungsrecht. Kein globales `/`, Home, `/usr` oder `/proc` als Leseausnahme. TCP-Bind/Connect werden für diesen ersten lokalen Backendversuch verweigert. Kein REST-Profil daraus ableiten.

Die Funktion wird nur im isolierten Launcher verwendet: OS-Thread binden, Regeln aus gehaltenen Deskriptoren erzeugen, `no_new_privs`, Restriktion, danach direkt exec auf demselben Thread oder Prozessende. Kein weiterer Go-Worker und kein `os/exec` nach erfolgreicher Restriktion. Der Controller wird damit niemals im laufenden Prozess beschränkt.

Der vorhandene lokale Profilowner liefert über `DuplicateRootForExec` nach erneuter Prüfung einen getrennt zu schließenden Lesedeskriptor, statt die Quelle erneut per Namen zu öffnen. Der spätere Ausführungsowner muss zusätzlich vor/nach der Operation Profil-/Mount-/Dispatchgültigkeit prüfen: Ein technisch lesbarer gehaltener Baum nach Namenswechsel beweist keinen weiterhin gültigen Jobabschluss.

## Sicherheitsbewertung

Schutzgüter sind Quellinhalte, Schlüssel außerhalb der Quelle, Repositoryintegrität und Controllerverfügbarkeit. Eingaben kommen aus einem vertrauenswürdigen lokalen Prozessowner, nicht aus HTTP-/Agenten-JSON. Rollenverzeichnisse müssen kanonisch, getrennt und identisch mit den gehaltenen Deskriptoren sein; keine Rollenüberlappung. Keine Secrets in Argumenten oder Ausgaben. Das Programm bleibt durch den bestehenden gemeinsamen Binarypin qualifiziert; Landlock ersetzt diesen nicht.

Landlock ergänzt bestehende Unix-/SELinux-Rechte; es beschränkt weder sämtliche Metadatenaktionen noch bereits geöffnete Dateibeschreibungen. Deshalb sind eine vollständige Descriptor-Whitelist vor exec, Rechte-/Hosttrennung und ein qualifizierter Quell-/Mountowner weitere Pflichtgates. Ein böswilliger privilegierter Helper oder kompromittierter Parent ist damit nicht isoliert. Keine Aussage über allgemeine Prozess-, Netzwerk- oder Kernelisolation. [Primärquelle: Linux-Kerneldokumentation](https://docs.kernel.org/userspace-api/landlock.html), insbesondere Thread-/Vererbungs- und Descriptorgrenzen.

Vor der Restriktion geöffnete Source-/Repo-/Runtimeverzeichnisse und das Programm sind bewusste Fähigkeiten. Fremde Inhalts-FDs dürfen nicht mitgegeben werden; Passwort und Guards bleiben gezielt begrenzte Pipes/Locks. Fehler nach Teilinitialisierung führen zum Launcherabbruch, nicht zur unbeschränkten Backupfortsetzung. Sperren, Backendcommit und Recovery bleiben beim bestehenden gemeinsamen Owner.

## Nachweis und Rückfall

Isolierte Kindprozesse prüfen erlaubtes Quelllesen, verweigerten Schreib-/Truncatezugriff, getrennte Repository-/Runtimewrites, abgewiesene fremde Dateizugriffe und Symlinkausbrüche sowie gehaltene Rootidentität nach Pfadtausch. Ein tatsächlicher nativer Backup-/Restoreversuch muss diese Grenze vor exec übernehmen. Keine Hostrestriktion, kein Mount, Freeze oder Produktivdatentest. Bei fehlendem ABI auf regulären Entwicklungsplattformen Test als nicht ausgeführt kennzeichnen; ausdrückliche Linux-Laborqualifikation muss bestehen statt zu überspringen.

Keine Schema-/Formatmigration oder Änderung bestehender Backuppunkte. Rückfall beendet ausschließlich den selbst gestarteten Launcher; keine Lösch-/Reparaturaktion. Unabhängiger Helperwatchdog, atomare Sessioninvalidierung, tatsächliche Freeze/Thaw-/Snapshot-/Mount-/Metadaten-/Plattformprüfungen und vollständige Agentintegration bleiben offen.

[Ausgeführte Entwicklungsnachweise und Grenzen](../development/2026-10-30-source-process-boundary.md).
