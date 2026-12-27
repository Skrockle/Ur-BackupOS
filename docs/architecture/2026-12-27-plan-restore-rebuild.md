# Restore-Ordner eines Plans auf neuer Systemplatte neu anlegen

## Kontext und Status

- 27. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden, umgesetzt.
- Problem: Das Wiederherstellungsziel eines Plans ist an Gerät und Inode seines Ordners gebunden. Nach dem [Zurückspielen der Konfiguration](2026-12-27-config-backup.md) auf eine neue Systemplatte passt es nicht mehr, der Plan bliebe gesperrt.
- Anforderungen: #33, #12, #17; SEC-Bereiche Datenerhalt und Wiederherstellung.
- Bisher: Die vier Restore-Ordner entstehen nur zusammen mit einem neuen Plan (`createAgentPlan`).

## Optionen und Entscheidung

1. Ordner kopieren und die Bindung anpassen. Verworfen: Aus alten Belegen würde eine Freigabe für einen neuen Ordner.
2. Plan löschen und neu einrichten. Verworfen: verliert Registrierung, Zeitplan und die Zuordnung der vorhandenen Sicherungen.
3. **Die vier Ordner aus `plan/` und `registry/` neu anlegen** (gewählt): `server.RebuildPlanRestore(ctx, cfg, policyID)`.

Ablauf:

- Der Server muss stehen; `state.Open` hält die exklusive Sperre.
- Planbündel, Registrierung und Zustand müssen zusammenpassen. `plan/` und `registry/` werden nur gelesen.
- Existiert `restore-registry`, `restore-target`, `restore-runtime` oder `restore-scratch`, wird abgelehnt.
- Der im Plan festgelegte Launcher muss vorhanden sein: unter seiner Prüfsumme in `plan-runtime/tools` (so liefert ihn die Konfigurationsdatei) oder als gleiches Programm im Image. Sonst `ErrPlanLauncher`, ohne etwas anzulegen. Der Plan wird nie auf ein anderes Programm umgestellt.
- Startbeleg `restore-rebuild` schreiben, Ordner anlegen, Beleg in `restore-rebuilt-<Zeit>` umbenennen. Solange der Startbeleg da ist, öffnet der Server den Plan nicht.
- Nach einem Abbruch läuft die Funktion erneut. Reste des Abbruchs wandern nach `restore-interrupted-<Zeit>`; gelöscht wird nichts.
- Die Ziel-ID bleibt `restore-<Plan>`.

Das Ergebnis nennt je Plan offene und wartende Wiederherstellungen:

| Zustand beim Sichern | Danach |
| --- | --- |
| Läuft oder „Abgleich erforderlich“ | In `Open`. Der Plan bleibt gesperrt, bis `server.AbandonRestore` den Auftrag beendet. Das geht auch ohne Journal und Zielordner; Ergebnis nie „Erfolgreich“ |
| Wartend | In `Waiting`. Nennt den alten Zielordner und startet nie. Eine neue Wiederherstellung läuft daran vorbei |
| Erfolgreich, Zielordner weg | Hält den Start nicht auf. Der Auftrag bleibt „Erfolgreich“, die Einzelheiten sind nicht mehr abrufbar |
| Vor dem Start endgültig abgelehnt | Bleibt abgelehnt. Siehe unten |
| Offen mit bekanntem Ergebnis (`backend_ref`) | Kann nicht entstehen: Ergebnis und Endzustand werden in einer Transaktion geschrieben. `AbandonRestore` lehnt einen solchen Auftrag weiter ab |

Zu jeder endgültigen Ablehnung verlangt der Start ein Journal, das auf der neuen Platte fehlt. `restic.InitializeRebuilt` legt deshalb das Bündel `rebuilt` in die neue Laufzeit: die Liste der Ablehnungen, die zu diesem Zeitpunkt schon im Zustand standen (Auftrag, Plan, Ausführung, Prüfsumme). Nur genau diese kommen ohne Journal aus. Jede spätere Ablehnung ohne Journal sperrt wie bisher.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: vorhandene Sicherungen, ehrlicher Zustand der Aufträge, Bindung der Ziele.
2. Vertrauensgrenzen: nur lokaler Aufruf als Dienstbenutzer bei stehendem Server. Kein Netzwerk- oder Browserweg.
3. Angreifer/Fehler: Fremde Registrierung, geändertes Bündel, laufender Server, vorhandener Ordner, fehlender Launcher → Ablehnung ohne Änderung. Abbruch → Plan bleibt geschlossen, Wiederholung möglich. Wer als Dienstbenutzer schreiben darf, könnte das Bündel `rebuilt` fälschen; er könnte dann auch die Journale selbst ändern.
4. Rechte und Secrets: keine neuen. Es wird kein Schlüssel gelesen oder ausgegeben, nur geprüft, dass die Verweise im Tresor stehen.
5. Datenerhalt: Repository und Sicherungspunkte werden nicht berührt. Vorhandene Ordner werden nie überschrieben oder gelöscht.
6. Wiederherstellung: Danach sind alte Sicherungspunkte in den neuen Ordner wiederherstellbar.
7. Gegenmaßnahmen und Alternativen: siehe Optionen.
8. Restrisiken: Wartende alte Wiederherstellungen bleiben als „Wartend“ stehen und sind nur im Ergebnis genannt. Schon wiederhergestellte Dateien lagen auf der alten Systemplatte und sind mit ihr verloren. Keine Betriebsfreigabe.

Berührte Regel: Der [Ablehnungsledger](2026-11-01-rejection-evidence-ledger.md) verlangt zu jeder Ablehnung ihr Journal. Die Ausnahme gilt nur für die beim Neuanlegen festgehaltenen Einträge.

## Nachweis und Freigabe

- `internal/server/plan_rebuild_test.go`: Neuanlage, laufender Server, vorhandener Ordner, fremde und fehlende Registrierung, geändertes Bündel, fehlender Launcher, Abbruch und Wiederholung, offene Wiederherstellung beenden, wartende alte neben neuer.
- `internal/restic/rebuilt_runtime_test.go`: Ablehnung vor der Neuanlage gilt, spätere und fremde sperren, beschädigte Liste sperrt.
- `TestComputerSetupVomFormularBisZumRestore` mit echtem RustFS, restic und Launcher: nach Sicherung und Wiederherstellung die vier Ordner und den Prüfordner entfernt, eine Wiederherstellung offen gelassen, neu angelegt, offene beendet, Server gestartet, denselben Sicherungspunkt wiederhergestellt, Dateien gleich.
- Offen: Lauf auf einer Appliance mit wirklich neuer Systemplatte; er gehört zum Zurückspielen der Konfiguration.
