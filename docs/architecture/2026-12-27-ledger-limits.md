# Protokolle und Aufträge reichen zehn Jahre (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: umgesetzt und in einer virtuellen Appliance gemessen.
- Betrifft SEC-019, REQ-OPS-003, `internal/state`, `internal/restic`, `internal/jobs`. Ändert die Grenzen aus [Tresor](2026-10-27-vault.md), [Identitäten](2026-10-27-persistent-identities.md) und [SQLite-Zustand](../superpowers/plans/2026-10-26-sqlite-state.md).

**Problem:** Mehrere Tabellen haben feste Grenzen und werden nie bereinigt. Bei acht Rechnern mit einer Sicherung am Tag wären sie voll nach:

| Tabelle | Grenze bisher | voll nach | Folge |
| --- | --- | --- | --- |
| Einladungen, Ausweise | je 1024 | etwa 85 Tagen | keine Erneuerung, Rechner fallen aus |
| Tresorereignisse | 8192 | etwa 4 Monaten | keine Schlüsselausgabe, keine Anmeldung |
| Identitätsereignisse | 8192 | etwa 11 Monaten | keine Erneuerung |
| Aufträge, Vergaben, Fenster | je 4096 | etwa 17 Monaten | keine neuen Aufträge |
| Snapshots je Repository | 4096 (4 MiB) | etwa 5,5 Jahren | kein bestätigter Abschluss |

Außerdem schrieb jede abgelehnte Anfrage ein Tresorereignis. Fehlerhafte oder unerlaubte Anfragen in Schleife hätten das Protokoll allein füllen können. Die normale Auftragsabfrage eines gesperrten Rechners gehört nicht dazu: Sie endet mit 401 und schrieb nie einen Eintrag.

## Entscheidung

1. **Nichts wird gelöscht.** Die Prüfkette bleibt vollständig. Nur die Grenzen steigen:

   | Tabelle | neu | nach zehn Jahren belegt |
   | --- | --- | --- |
   | Tresorereignisse | 1 048 576 | 25 % |
   | Identitätsereignisse | 131 072 | 44 % |
   | Ausweise, Einladungen | je 65 536 | 44 % |
   | Aufträge, Vergaben, Fenster, native Belege, Inventur des Routers | je 65 536 | 44 % |
   | Snapshots je Repository | 16 384 (24 MiB) | 45 % |
   | Zustandsdatei | 240 MiB | 49 % |

2. **Größe:** 12,8 MB nach einem Jahr, 62 MB nach fünf, 124 MB nach zehn, alle wachsenden Tabellen zusammen. 240 MiB liegen unter den 256 MiB, die eine Konfigurationskopie je Datei annimmt.
3. **Kein Zugriff liest alles.** Die Zahl der Ereignisse folgt aus erster und letzter Nummer, weil die Folge lückenlos ist; das prüft der Start. Nachweisseiten lesen nur ihre 25 Zeilen. Drei Indizes beantworten die Fragen, die sonst das ganze Protokoll läsen. Suche und die eingeschränkte Sicht eines Prüfers gehen weiter durch das ganze Protokoll. Die Messung fand zwei Stellen, die mit der Zahl der Aufträge langsamer wurden:
   - Die Vergabe suchte mehrmals je Sekunde in allen Aufträgen nach offenen. Mit zehn Jahren Inhalt kostete das dauerhaft etwa ein Viertel eines Rechenkerns. Der Index `job_runs_state` beantwortet es ohne messbare Last.
   - Der Start las für jede fertige Wiederherstellung alle Aufträge, um einen zu finden. `Store.JobRecord` liest nur diesen einen; geprüft wird dasselbe.
   - Das Lesen aller Aufträge fragte für jeden einzeln nach seiner Zulassung und hat dafür fünf Sekunden Zeit. Eine gemeinsame Abfrage braucht 0,1 statt 0,4 s und lässt langsamen Geräten Luft.
4. **Der Start prüft jeden Eintrag einmal** statt zweimal und hat dafür zwei Minuten statt zehn Sekunden. Zwischen beiden Prüfungen lag die Sperre ohnehin beim selben Prozess. Eine Kopie des Zustands hält den Dienst nur noch während des Kopierens an, nicht während ihrer Prüfung.
5. **Reserve für Menschen:** Die letzten 4096 Tresorereignisse und 8 MiB der Datei bekommen nur Anmeldung, Abmeldung und Verwaltung. Schlüsselausgabe, Wiederherstellungsaufträge und Ablehnungen enden vorher. Ist auch die Reserve verbraucht, nennt die Anmeldeseite den Grund. Das Notfallmenü am Bildschirm der Appliance zeigt „Protokoll voll“, sobald der erste Eintrag abgelehnt wurde. Es liest dafür nur, ob die leere Datei `ledger-full` im Zustandsordner liegt. Sie verschwindet mit der nächsten Änderung, sobald wieder Platz ist.
6. **Ablehnungen:** Jede wird gezählt. Je Anfragendem und Grund bekommen höchstens vier je Stunde einen eigenen Eintrag.
   - Anfragender ist die Identität zum Zertifikat, das TLS geprüft hat, auch wenn es ersetzt oder gesperrt ist. Alle Unbekannten teilen sich `unverified`. Höchstens 16 Identitäten haben je Stunde eigene Einträge, weitere teilen sich `further-identities`.
   - Gründe: keine Berechtigung, ungültige Anfrage, beendete Sitzung. Inhalte der Anfrage stehen nie im Eintrag.
   - Der nächste Eintrag derselben Gruppe nennt, wie viele zurückgehalten wurden, mit erstem und letztem Zeitpunkt. Die Zahlen stehen in `identity_denial_groups` und überstehen einen Neustart.
   - Kommt keine weitere Ablehnung, bleibt die Zahl nur in dieser Tabelle und erscheint in keinem Eintrag. Die Gesamtzahl zählt sie mit.
   - Erfolgreiche Zugriffe werden weiter einzeln protokolliert.
7. **Warnung:** `Store.LedgerUsage` nennt je Tabelle Name, Füllstand und Grenze, ab 80 % `Warn`. Das Datum, an dem sie voll ist, folgt aus den letzten 90 Tagen und fehlt bei weniger als 30 Tagen Verlauf. Die Übersicht zeigt es Administratoren als offenen Punkt, ab 95 % als Fehler, und dieselben Marken lösen je eine Benachrichtigung aus.
8. **Schema 25.** Die Umstellung legt nur die Indizes und die leere Tabelle für Ablehnungen an. Ältere Programme lehnen den Zustand ab, statt an der alten Grenze zu scheitern.

Verworfen: alte Einträge löschen oder zusammenfassen (Verlust an Nachweis); ein externer Zeuge als Pflicht (die Appliance hat keinen; mit Zeugen wird wie bisher archiviert).

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Nachweise über Schlüsselausgaben und Rechte, Verfügbarkeit der Sicherungen.
2. Vertrauensgrenzen: unverändert.
3. Angreifer/Fehler: Abgelehnte Anfragen füllen das Protokoll nicht mehr, und ein lauter Anfragender verdeckt keinen anderen. Bei einer Flut fehlen einzelne Zeitpunkte; Anzahl, erster und letzter bleiben. Manipulierte Einträge und Lücken lehnt der Start weiter ab.
4. Rechte und Secrets: keine neuen. Ein Prüfer sieht weiter nur seinen Bereich, auch bei Suche und Seitenzahl.
5. Datenerhalt: Kein Eintrag wird geändert. Ohne Eintrag gibt es weiter keine Schlüsselausgabe. Vor der Umstellung entsteht die geprüfte Kopie.
6. Wiederherstellung: Alte Rettungsarchive ab Schema 4 werden weiter angenommen. Das Rettungsarchiv nimmt die größere Datei auf; Export und Rückspielen halten sie im Arbeitsspeicher.
7. Alternativen: siehe oben.
8. Restrisiken: Ein Administrator kann mit sehr vielen Anmeldungen die Reserve verbrauchen. Die Seiten der Aufträge laden alle Aufträge; nach zehn Jahren sind das 29 200. Mehr als acht Rechner oder mehrere Sicherungen am Tag verkürzen die Zeit entsprechend, die Warnung kommt dann früher. Belege im lokalen Journal einer Wiederherstellung wachsen weiter mit.

## Nachweis und Freigabe

- `TestTenYearsOfEightComputersFit`: 29 200 Sicherungen und 262 800 Tresorereignisse öffnen, lesen, kopieren (mit Race-Detektor nur ein Jahr). Auf dem Entwicklungsrechner: Öffnen 2 s, neuer Eintrag 6 ms, Nachweisseite unter 1 ms, Suche 0,2 s, Kopie 3 s.
- `TestFullLedgerKeepsRoomForPeople`, `TestRejectedCallersCannotFillTheLedger`, `TestLoudRequesterHidesNobody`, `TestHeldDenialsSurviveARestart`, `TestManyRequestersShareEntries`, `TestScreenNamesAFullLog`, `TestAuditPagesReachEveryEntry`, `TestLedgerUsageWarnsAndEstimates`, `TestStateFileGrowsWithinItsLimit`, `TestRecentSchemasMigrateToCurrent` (jetzt mit 24), `TestSnapshotListOfTenYears`.
- Die Zeilen sind nachgestellt, ihre Zahl je Sicherung stammt aus 97 Aufträgen im Labor (neun Ereignisse).
- Virtuelle Appliance (zwei Kerne, 3 GB, acht Platten), echte Pläne und Wiederherstellungen, dazu zehn Jahre nachgestellter Inhalt:

  | | ohne | mit zehn Jahren |
  | --- | --- | --- |
  | Start bis zur Weboberfläche | 0,7 s | 4 s |
  | Start bis zum ersten Auftrag | 15 s | 20 s (vorher 30 s) |
  | Last im Leerlauf | nicht messbar | nicht messbar (vorher 24 %) |

  Anmeldung mit Code 1,7 s, Übersicht 0,4 s, Aufträge 0,3 s, Protokollseite 0,05 s, Suche darin 0,3 s. Auf dem Entwicklungsrechner: Auftrag vergeben 2 ms (vorher 20 ms), Schlüssel ausgeben 3 ms.
- Dafür wurde nur das Serverprogramm in ein älteres Image gesetzt, kein neues Image gebaut. Keine Betriebsfreigabe.
- Rückfall: nur mit der Kopie von vor der Umstellung.
