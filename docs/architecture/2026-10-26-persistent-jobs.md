# AP02 / #12: Dauerhafte Jobs, Sperren und Wiederanlauf

Stand: 27. Oktober 2026 (Entwurf vom 26. Oktober). Status: begrenzte Entwicklungsentscheidung und interne Implementierung; reale Backend-/Freeze-/Restorefreigabe folgt mit den Adaptern. Verantwortlich: Projektentwicklung; unabhängiger Sicherheitsreview bleibt Folgeabnahme. REQ-JOB-001/002, REQ-NET-002; SEC-001/002/006/008/011/012/013/017/020/021.

## Entscheidung und Datenfluss

Die vorhandene SQLite-Basis erhält Schema 2 mit additiven Tabellen für Ausführungszustand, Ressourcenlocks und tägliche Zeitpläne. Metadaten und bestehende wartende Jobs bleiben erhalten. Die Migration 1→2 wird explizit nach geprüfter Onlinekopie ausgeführt, niemals beim normalen Serverstart. Unbekannte/neue Schemata bleiben blockiert. SQLite bleibt WAL/FULL; alle fachlichen Übergänge samt Locks sind kurze atomare Transaktionen im gemeinsamen Store.

Zustände: `queued` → `running` → `succeeded` / `failed` oder `reconciling`. Unbekannte Ergebnisse, Abbruch und Leaseablauf führen in `reconciling`; Locks bleiben bestehen. Nur ein als ruhig und vollständig bestätigt qualifiziertes Backendresultat kann abschließen. Nach sicher bestätigtem Nichtabschluss sind höchstens drei Versuche mit begrenzter Verzögerung zulässig. Unterschiedliche Auftragstypen `backup`, `archive`, `restore`, `prune` verwenden dieselbe Maschine; Datenaufbewahrungs-/Prunepolicy selbst bleibt AP07.

Quelle und beteiligte Zielrepositories werden zunächst konservativ exklusiv gesperrt. Archivkopien binden Quell- und Zielrepository. Restore erhält Vorrang vor neuen übrigen Aufträgen, hebt vorhandene Locks aber nicht auf. Diese konservative Parallelität begrenzt Durchsatz; spätere feinere Leselocks benötigen eigene Nachweise. Grenzen: 4096 Jobs, 64 Zeitpläne, maximal acht gleichzeitig beanspruchte Ausführungen, drei Versuche. Keine frei wählbaren Ressourcenpfade oder Befehle.

Jeder Versuch hat eine dauerhafte zufällige Ausführungskennung. Jeder Workerclaim hat einen eigenen wechselnden Token und eine Controller-Epoche. Neuöffnung erzeugt eine neue Epoche und versetzt aktive Jobs mit erhaltenen Ressourcenlocks in Abgleich. Verspätete Rückmeldungen früherer Claims/Epochen werden abgewiesen. Eine alte Datenbankkopie allein berechtigt nicht zu weiterer Arbeit: Der Runner verlangt zuerst einen vollständigen vertrauenswürdigen Adapter-Abgleich aller betroffenen Backends; unbekannte fremde Backendoperationen blockieren. Jeder Auftrag wird vor Ausführung nochmals inspiziert. Reale Inventarisierung und native Engine-/Quelllocks werden erst in AP04/AP05 qualifiziert.

`internal/jobs` stellt begrenzte Worker über eine interne Adaptergrenze bereit. Der Adapter führt aus und überprüft den nativen Backendzustand. Rückgabewerte aus Agenten-/Netzwerkberichten werden dadurch nicht unmittelbar als Erfolg akzeptiert. In diesem Paket werden ausschließlich synthetische Adapter verwendet; am Server ist noch kein produktiver Backendrunner aktiviert und `/readyz` bleibt 503. Verweigerung von Kontextabbrüchen durch einen Adapter lässt sich in Go nicht durch Töten einer Goroutine beheben: parallele Callbackplätze bleiben belegt, neue Arbeit wird nicht unbeschränkt gestartet. Native Prozess-/Helperbeendigung ist Voraussetzung der Adapterfreigabe.

Tägliche Zeitpläne verwenden explizite IANA-Zeitzonen und lokale Kalendertage. Doppelte Herbststunden erzeugen einen Auftrag; die ausgelassene Frühjahrszeit wird zur nächsten verfügbaren lokalen Minute desselben Tags nachgeholt. Zeitzonendaten werden mit Go eingebettet. Nach längerer Pause wird höchstens der letzte fällige Tagesauftrag geplant, keine unbegrenzte historische Nachholserie. Unveränderte Auftragsschlüssel und persistente lokale Tagesmarken verhindern doppelte Zustellung. Geplante Zeit ist kein Quell-Recoveryzeitpunkt.

Eine lokale Watchdoggrundlage begrenzt synthetische Konsistenzaktionen auf maximal 30 Sekunden und verlangt einen unabhängig ausführbaren idempotenten Freigabepfad. Kontextverlust, Fristablauf und reguläres Ende lösen Freigabe aus. Der künftige Helper muss die Sitzung dabei atomar invalidieren und auch verspätetes Freeze verhindern. Keine realen Freeze-/Thawaktionen oder Plattformfreigaben aus diesen Tests ableiten; der lokale privilegierte Helper muss unabhängig vom Controllerprozess laufen und selbst begrenzen.

Die erste interne Runnerfrist ist auf neun Minuten begrenzt, mit maximal zehnminütiger Lease. Das ist kein Betriebsprofil für große Backups; qualifizierte Leaseverlängerung, lange native Operationen und tatsächliche Prozessbeendigung müssen mit AP04 folgen. [Implementierung und Grenzen](../development/2026-10-27-persistent-jobs.md).

## Sicherheitsbewertung

1. **Schutzgüter:** dauerhaft bestätigte Punkte, Schutzlocks, Quelle/Archive, SQLite-Zustand und Integrität der Jobzuordnung. Keine Secrets in Jobparametern oder Fehlermeldungen.
2. **Grenzen:** interner Store/Runner, noch nicht implementierter nativer Backendadapter und späterer lokaler Helper. Keine neue HTTP-Schreibschnittstelle, keine erweiterten TLS-/Operatorrechte.
3. **Fehler/Angriffe:** doppelte/gefälschte Rückmeldung, Neustart vor/nach Commit, alte Datenbank, abgelaufene Lease, verspätete Worker, volles Ziel, ignorierte Cancellation, konkurrierendes Prune und Restore sowie Uhrzeitänderung.
4. **Rechte/Secrets:** vorhandener privater Stateaccount/Prozesslock, typisierte IDs und feste SQL-Operationen. Keine Repositoryschlüssel oder freien Shelltexte im Zustand. Nicht unterstützte Stateplattformen bleiben gesperrt.
5. **Datenerhalt:** explizite Migration nur mit geprüftem Vorherbackup; Locks und Übergänge in derselben Transaktion. Ablauf/Timeout schafft keine Löschfreigabe. Native Locks bleiben zusätzlich erforderlich. Unklare Adapterantworten behalten Schutz und ergeben keinen Erfolg.
6. **Restore:** Kopie wird isoliert wieder geöffnet; neue Epoche und verpflichtender Backendabgleich vor Arbeit. Automatische Rückwärtsmigration oder Rückfall auf alte Datenbank ohne Abgleich sind ausgeschlossen.
7. **Alternativen:** flüchtige Queue, freies Setzen von Erfolgsflags und Leaseablauf als Entsperrung sind wegen verlorener Zustände/ungeklärter Nebenwirkungen verworfen. Zusätzlicher Broker wäre derzeit unnötige Betriebsabhängigkeit; SQLite-Transaktionen genügen dem begrenzten Ein-Controllervertrag.
8. **Restrisiken:** tatsächliche Backend-/Helper-/Prune-/Stromausfall-/XFS-/Langzeitqualifikation und unabhängiger Sicherheitsreview bleiben Folgeabnahmen. AP02 beweist den gemeinsamen Ablauf mit echter SQLite und synthetischen Engines, keine reale Datensicherung.

## Nachweise und Rückfall

Tests für Migration/Abbruch, idempotente Zustellung, Ressourcenüberschneidung, Restorepriorität, begrenzte Versuche, Epochentrennung, unbekannte/falsche Rückmeldungen, Backendcommit vor Controllerabsturz, Zeitumstellung und lokale Freigabe. Go-Test/Vet/Race/CI und tatsächliche Grenzen im [Arbeitsplan](../superpowers/plans/2026-10-26-persistent-jobs.md). Schema-1-Binaries lehnen Schema 2 ab; Vorherkopie bleibt erhalten. Eine solche Kopie ist kein Ersatz für den echten Backendabgleich.
