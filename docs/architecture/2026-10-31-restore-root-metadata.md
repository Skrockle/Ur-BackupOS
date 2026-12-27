# Gesicherte Rootmetadaten für den Restoreabschluss

31. Oktober 2026, #17/#14. Ergänzt [Prozessowner](2026-10-31-managed-restore-process.md). Entwicklungsentscheidung; keine Produktfreigabe. REQ-RESTORE-001/002, REQ-ARCH-002; SEC-006/010/011/012/016/019/020/021.

## Entscheidung

Erwartete Wurzelattribute werden ausschließlich durch die gepinnte native Engine aus dem bereits qualifizierten Punkt gelesen: `cat tree <snapshot>:<parent>` liefert den tatsächlichen Rootnode. Originalquelle, Exitcode oder Testmanifest der Kinder ersetzen diesen Beleg nicht. Native JSONnamen korrekt entquotieren, auf einzelne sichere Komponenten prüfen und doppelte/ungültige/überlange Metadaten verweigern. Keine eigene Backupformat-/Kryptoimplementierung; Parser interpretiert die versionierte CLI-Antwort, native Engine entschlüsselt und authentifiziert.

Ein aktueller Claim/Vault/Point-/Zielowner darf Rootmetadaten erst nach gültigem geschütztem Start-/Prozessbeleg und bestätigter Prozessruhe behandeln. Private Executionfähigkeit, Startdigest, Boxidentität und aktuelles Zielprofil müssen zusammenpassen. Keine frei übergebenen Hostpfade. Der private Elternroot bleibt geschützt; eine konsumierte Zielbox wird nie wieder frisch.

Erstes natives Linuxprofil: numerischer Eigentümer/Gruppe müssen zum tatsächlich qualifizierten unprivilegierten Zielowner passen. Rootmodus, mtime/atime und erwartete User-xattrs werden am gehaltenen Ziel-FD behandelt und exakt nachgeprüft. Fremde Eigentümer, generische Plattformattribute und noch nicht unterstützte Rootrechte blockieren statt still abzuschwächen. Nicht vom Owner setzbare Attribute wie Security-/ACLattribute dürfen nur als unverändert exakt vorhandene Attribute bestätigt werden; keine privilegierte Label-/Rechteerhöhung. Unerwartete Attribute werden nicht still entfernt. Vollständige ACL-/Plattformprofile bleiben v1-Pflicht.

Die Frischeprüfung vor dem Prozess behält 0700/leeren Root. Historische Prüfung darf korrekte restaurierte Rechte unter privatem Elternroot lesen. Alle Änderungen ausschließlich innerhalb dieser neu angelegten gebundenen Zielbox. Bestätigte Rootattribute sind weiterhin kein vollständiger Datei-/Inhaltsabschluss oder Jobcommit; unabhängiger vollständiger Verifier und Recovery folgen auf demselben Owner.

## Sicherheitsprüfung und Arbeitsvertrag

Schutzgüter: vorhandene Punkte, Root-/Kinddaten und Schlüssel-/Jobgrenzen. Untrusted Eingaben sind native Nodefelder/quotierte Namen, Attribute und Zielinhalt. Begrenzte strikte Schemata, Snapshot-/Cipher-/Executionbindung und gehaltene FDs verhindern freie Pfad-/Scopeübernahme. Zwischenzustand und Fehler behalten Ziel/Claim; kein Autoretry oder Hooks/Autostarts. Keine Entschlüsselungswerte in Args/Logs/Journale.

Nachweise: native Namensquotierung, fehlende/gefälschte/duplizierte IDs/Metadaten und Auswahl; Rootdaten aus echtem Snapshot ohne Original; 0755/Zeiten/User-xattr korrekt am isolierten Ziel, unerwartetes Attribut/fremder Owner/fehlende Prozessruhe/stale Claim verweigert. Go/Vet/Race/Crossbuild und reale native Fehler-/Wiederanlaufproben getrennt von Releaseabnahme. Grenzen/Budgets und noch offene Root-/ACLprofile ausdrücklich dokumentieren. Ausschließlich neue synthetische private Ziele; keine Produktions-/Geräte-/Hostmount-/Energie-/Cloud-/Kostenaktion.

## Optionen, Umsetzung und Grenzen

Vorläufig entschieden für das ausdrücklich private Linux/amd64-Entwicklungsprofil; Umsetzung durch Codex, unabhängige Sicherheits-/Betriebsabnahme weiterhin offen. Den bisherigen Rootzustand einfach zu übernehmen würde gesicherte Attribute verlieren. Eine eigene Repositoryentschlüsselung verletzt SEC-003. Ein privilegierter allgemeiner Metadatenhelper wäre eine zusätzliche bislang nicht qualifizierte Rechte-/Betriebsgrenze. Gewählt ist die vorhandene native Engine mit eng begrenzter Anwendung am tatsächlich gehaltenen FD der neuen Box. Schlüssel bleiben beim gemeinsamen Vault; weder Baumdaten noch Attributwerte gelangen in Diagnosen oder Ergebnisjournale. Native Leser verwenden dieselben Pins/Guards wie der bestehende Adapter.

`VerifyRestoreRootMetadata` erhält eine private Live-Execution aus demselben Adapter. Start-/Prozessbundle, aktuelle Job-/Execution-/Versuchs-/Intentbindung, tatsächliche Boxidentität und unverändertes Zielprofil werden geprüft. Eine separate globale Adapteradmission verhindert parallele Callbackübernahme. Vor Secretgebrauch bestehende Rootpräfixe verweigern. Unter erneutem gemeinsamen Claim-/Vaultgebrauch tatsächlichen Point und Cipherbeleg qualifizieren und erwarteten Rootnode über `cat tree` lesen. Die CLI-Antwort wird auf maximal 4 MiB, 4096 Elternkinder, 256 Attribute, 64 KiB Einzelwert und 256 KiB Attributwerte begrenzt; Namen höchstens 255 Bytes. Größere/andersartige Profile bleiben ausdrücklich unqualifiziert und werden nicht abgeschnitten oder still akzeptiert. Diese Entwicklungsgrenzen sind keine Reduktion der v1-Skalierungsanforderung.

Die native doppelte Namensquotierung wird genau einmal dekodiert, dann sichere einzelne Komponente und Eindeutigkeit geprüft. Pflichtwerte wie UID/GID/Modus/mtime/atime/Subtree dürfen weder fehlen noch null sein. Ungültiges UTF-8 im JSON, doppelte oder unbekannte Felder, fehlerhafte Snapshots, nicht unterstützte generische Attribute und spezielle Rootmodusbits verweigern. Numerische Eigentümer sind maßgeblich, Benutzer-/Gruppennamen keine Autorität. Das erste Profil verlangt vorhandenen numerischen Eigentümer/Gruppe und Owner-Lese-/Suchrecht; keine chown-, Setuid-/Setgid-/Sticky- oder Rechteskalation. Gesicherte Inode-/Gerätenummer und ctime sind Quellinformationen, keine auf einem neuen Ziel rekonstruierbaren Identitäten/Zeitwerte. Der Prozess-/Zielowner verwendet stattdessen die tatsächliche neue Boxidentität. Vollständige Metadatenverträge weiterer Profile bleiben erforderlich.

Vor jeder Rootänderung entsteht ein unveränderliches `root-check`-Bundle mit Start-/Prozess-/Metadatendigest. Anwendung und Prüfung verwenden ausschließlich Fstat/Fchmod/Flistxattr/Fgetxattr/Fsetxattr und `UtimesNanoAt(fd, "", ..., AT_EMPTY_PATH)` am gehaltenen FD; Nanosekunden werden aus Unixsekunden und separatem Nanosekundenanteil aufgebaut, ohne UnixNano-Überlauf für historische Zeiten. Fremde/unbekannte Attribute werden nicht entfernt. Geschützte Attribute müssen schon exakt passen; erwartete `user.*`-Werte dürfen in der neuen Box gesetzt werden. Danach fsync und exakter FDvergleich einschließlich vollständiger Attributmenge, Owner/Gruppe, Modus und Zeiten. Erneute Claim-/Profil-/Box-/Repository-/Lockprüfung vor dauerhaftem `root-metadata`-Bundle. Leser synchronisieren Mitglieder, Vollständigkeitsmarker und Verzeichnisse erneut. Journal enthält ausschließlich Digests/Format, keine Schlüssel oder Attributinhalte.

Auch indirekte Schutzattributänderungen sind ausgeschlossen: chmod kann die POSIX-Zugriffs-ACLmaske ändern. Ein vorhandenes, schon exakt passendes `system.posix_acl_access` erlaubt deshalb keine Modusänderung in diesem Profil. Vor jeder Mutation verweigern, wenn aktueller und gesicherter Modus abweichen; bei schon korrektem Modus chmod vollständig überspringen. Die reale synthetische ACLregression zeigte vor dieser Korrektur eine trotz anschließender Ablehnung veränderte ACLmaske und besteht nach dem vorgeschalteten Guard ohne Änderung. Das ist keine vollständige ACL-Restorefreigabe.

Nach Reservation führt jeder Fehler zum Adapterfencing. Teilbox/Präfix/Claim bleiben erhalten; weder Überschreiben noch Autoretry oder Reparaturlöschung. Wiederöffnung eines solchen Präfixes setzt keine neue Ausführung fort. Der bisherige globale Target-Recoveryzaun bleibt bewusst bestehen, bis vollständige Inhalts-/Ergebnis-/Recoveryowner angeschlossen sind. Ein bestätigter Rootbeleg ist weiterhin keine dauerhafte Backendcommitreferenz. Die getrennte Prozessbeobachtung bleibt auch bei späterem Metadatenfehler eine reine Prozessfaktensammlung.

Qualifiziert werden ausschließlich neue synthetische Ziele auf Rocky10/Linux 6.12. Fehlendes AT_EMPTY_PATH-/xattr-/Zeitauflösungsprofil scheitert; kein pfadbasierter Ersatz. SELinux auf Rocky10 wird nicht deaktiviert: vorhandene Schutzattribute werden mit den gesicherten Werten verglichen. Davon verschiedene erforderliche Labels/ACLs benötigen einen gesondert qualifizierten Owner. Nur eine native Metadatenantwort pro Root, kein Prozess pro Attribut; allgemeine NAS-/Massendaten-/Watt-/Wh-Eigenschaften sind daraus nicht nachgewiesen. Schema, Backupformat, Enginepin und Default-/Serveraktivierung bleiben unverändert. Rückfall ist das gesperrte Entwicklungsprofil; vorhandene Sicherungen werden nicht migriert oder verändert.

Primärquellen, gegen den fixierten lokalen Quellstand geprüft: [restic cat v0.19.1](https://github.com/restic/restic/blob/v0.19.1/cmd/restic/cmd_cat.go), [Native Nodequotierung und Attribute v0.19.1](https://github.com/restic/restic/blob/v0.19.1/internal/data/node.go), [Restorerwurzel v0.19.1](https://github.com/restic/restic/blob/v0.19.1/internal/restorer/restorer.go), [unprivilegierte Metadatenfehler v0.19.1](https://github.com/restic/restic/blob/v0.19.1/internal/fs/node.go), [Go Unix-Zeitadapter v0.49.0](https://github.com/golang/sys/blob/v0.49.0/unix/syscall_linux.go). Context7 bestätigte die native CLI und Go-Syscallsignaturen; die tatsächlichen Linux-/SELinux-/Nanosekundenproben bleiben maßgeblich. [Tatsächlicher Entwicklungsnachweis](../development/2026-10-31-restore-root-metadata.md).

## Nachtrag 27. Dezember 2026: Eigentümer auf der Appliance (#33, #17)

**Status: vorbereitet, nicht freigegeben. Der Nachtrag lockert für ein Profil die Regel „Fremde Eigentümer verweigern“; das entscheidet der Projektinhaber.**

Anlass: Auf der Appliance läuft der Server als eigener Dienstbenutzer, gesicherte Dateien gehören dem Benutzer des Rechners. Im Laborlauf endete deshalb jede Wiederherstellung ohne Ergebnis, obwohl alle 206 Dateien stimmten. Ursache war zuerst die Engine: Der abgeschottete Prozess kennt nur den Dienstbenutzer. Der Kernel beantwortet das Setzen eines unbekannten Eigentümers dort mit EINVAL statt EPERM; restic übergeht nur EPERM und endete mit Code 1. Die Eigentümerprüfung danach hätte ebenfalls abgelehnt.

### Entscheidung

Gilt nur, wenn das unveränderliche Runtimemanifest `service_owner` an einem `restore_only`-Binding festhält. Nur neu eingerichtete Pläne der Appliance setzen es. Jedes andere Profil verhält sich wie bisher.

1. **Prozess:** Der Launcher verweigert dem Worker unmittelbar vor `exec` alle vier chown-Aufrufe mit EPERM (seccomp). Das nimmt ein Recht weg und gibt keines. Code 1 von restic bleibt ein Fehlschlag.
2. **Prüfung:** Jede Datei im Ziel muss genau dem Dienstbenutzer und seiner Gruppe gehören. Nur der gespeicherte Eigentümer darf davon abweichen. Typ, Inhalt, Größe, Rechte, Zeiten, Links und erweiterte Attribute werden unverändert exakt geprüft.
3. **Sonderrechte:** setuid, setgid und sticky galten für den gespeicherten Eigentümer. Ein wiederhergestelltes setuid-Programm liefe sonst mit den Rechten des Dienstbenutzers. Der Prüfer entfernt genau die gespeicherten Sonderrechte vor der Prüfung am gehaltenen Dateideskriptor. Die Server-Unit verbietet das Setzen solcher Rechte ohnehin (`RestrictSUIDSGID`); restic lässt die Einträge dann bei 0600 oder 0700. Genau dieser Zustand wird bei Einträgen mit gespeicherten Sonderrechten auf die übrigen gespeicherten Rechte gesetzt, kein anderer. Ein Sonderrecht, das nicht in der Sicherung steht, bleibt ein Fehler und wird nicht repariert.
4. **Abschluss der Sicherung:** Die Abschlussprüfung eines Plans mit dieser Regel liest Quellen mit Sonderrechten jetzt ebenfalls. Vorher lehnte sie den Katalog ab; der Auftrag blieb auf „Läuft“ und sperrte die Quelle. Das Manifest enthält keine Rechte, der Vergleich von Pfad, Art, Größe und Linkziel ist unverändert. Ohne die Regel bleibt es beim alten Verhalten.
5. **Beleg:** Der Abschlussbeleg nennt `service_owner`, die Zahl der Einträge mit anderem Eigentümer und die Zahl der Einträge mit entfernten Sonderrechten. Die Konsole zeigt beides im Auftrag.

### Sicherheitsbewertung

- Verdeckte Fehler: restic meldet je Datei nur den ersten Metadatenfehler, und dieser ist jetzt immer das verweigerte chown. Ein weiterer Fehler bei Attributen, Zeiten oder Rechten erscheint also nicht mehr als Code 1. Der unabhängige Prüfer vergleicht genau diese Werte und lehnt die Abweichung ab; ohne ihn gibt es keinen Abschluss.
- Vertraulichkeit: Der gespeicherte Eigentümer bleibt im Sicherungspunkt und wird nicht verändert. Das Ziel liegt unter einem privaten Verzeichnis des Dienstbenutzers.
- Kein neues Recht, kein privilegierter Helfer, keine Zuordnung weiterer Benutzer im Namespace.
- Wer die Dateien zurückspielt, muss den Eigentümer am Zielrechner selbst setzen. Die Anzeige sagt, dass er abweicht.

### Grenzen

- Pläne von vorher behalten ihren festgelegten Launcher, der das Feld nicht kennt, und damit das alte Verhalten. Sie müssen neu eingerichtet werden.
- Ein bereits ohne Ergebnis beendeter Auftrag wird nicht nachträglich abgeschlossen: Sein Prozessbeleg nennt Code 1. Dafür gibt es `restore-abandon`.
- Dateien mit `security.capability` oder mit POSIX-ACLs für fremde Benutzer lassen sich weiterhin nicht wiederherstellen.

### Nachweise

`TestDenyOwnerChangeRefusesOnlyChown` (eigener Prozess, auch nach `exec`), `TestOnlyTheServiceUserMayOwnTheTarget`, `TestForeignOwnerIsAcceptedOnlyForTheServiceUserAndNothingElse` (Rechte, Zeit, Größe, Attribut und Typ bleiben rot), `TestSpecialModesOfAnotherOwnerAreClearedAndCounted`, `TestCatalogTakesSpecialModesOnlyForAnotherOwner`, `TestCompletionRecordsTheOwnerDeviation`, `TestRestoreDetailNamesTheOwnerDeviation`, `TestSavedEntriesWithSpecialModes`, `TestPlanOwnerRuleReachesRestoreAndCompletion`.

Labor in qemu am 27. Dezember 2026, Appliance mit acht virtuellen Platten: neuer Rechner mit Benutzer 1235, 214 Einträge, darunter ein setuid-Programm mit erweitertem Attribut und ein setgid-Verzeichnis. Sicherung und Wiederherstellung schlossen ab. Von 421 Vergleichszeilen (Prüfsumme, Art, Rechte, Zeit, Größe, Linkziel) weichen genau zwei ab: 4755 wurde 755, 2770 wurde 770. Das Attribut ist da, alle Einträge gehören dem Dienstbenutzer, und der Auftrag nennt „214 abweichend von der Sicherung“ und 2 entfernte Sonderrechte.
