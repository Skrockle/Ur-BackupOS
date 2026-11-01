# Restorevorschau und Anlage über mTLS

1. November 2026, #17/#14. [Teilplan und Sicherheitsprüfung](../architecture/2026-11-01-restore-http-owner.md).

## Entwicklungsschnittstelle

Nur ein bereits provisioniertes automatisches privates Serverrestoreprofil aktiviert die beiden Routen. Ohne Profil oder bei `automatic:false`: 503. Unverändert Loopbacklistener und verpflichtendes mTLS, aktuelle Identitätsprüfung und frischer gemeinsamer Stateowner. Keine Produktfreigabe daraus.

`POST /api/v1/restores/preview` mit exakt `application/json`:

```json
{"point_job_id":"backup-point","destination_id":"restore-volume","paths":["documents"]}
```

200 liefert Point-/Policy-/Source-/Repository-/Ziel-IDs und kanonische literale Pfade. Dies bestätigt weder die native Existenz der Auswahl noch die Gesundheit des Backups. Es entsteht kein Ziel/Job/Lock. Keine Secrets, Rootpfade, Snapshotreferenzen oder Digests in der Antwort.

`POST /api/v1/restores`:

```json
{"id":"restore-request-1","point_job_id":"backup-point","destination_id":"restore-volume","paths":["documents"]}
```

202 und `Location: /api/v1/jobs/restore-request-1` nach dauerhaftem gemeinsamen Job-/Intent-/Auditcommit. Antwort enthält `id` und `status_url`. Die ID bei Antwortverlust für denselben Inhalt beibehalten; identische Wiederholung bleibt derselbe Auftrag, geänderter Inhalt unter derselben ID wird verweigert. Die Annahme bestätigt keinen bereits abgeschlossenen Restore. Der bestehende Runner qualifiziert Punkt/Auswahl erneut und hält Ziel-/Prozess-/Ergebnisbarrieren ein.

Keine Query-/RawPathvarianten, Browser-Origin-/Fetchkontexte, doppelten Content-Types, unbekannten oder doppelten JSON-Felder. Body maximal 32 KiB; bestehende Auswahlgrenzen zusätzlich. Whole-Root-Profil erlaubt ausschließlich eine zu `.` kanonisierende ausdrückliche Auswahl; kein Rückfall bei Teilpfaden. Fehlende/fremde/ungeeignete Auswahl oder fehlendes RestoreNew-Recht ergibt einheitlich 404. Fehler vor Jobcommit erzeugen keinen Auftrag. Browserformulare werden separat über ihren bestehenden Session-/CSRFowner angeschlossen; API nimmt keine Formulare/CORSfreigaben an.

## Tatsächliche Nachweise

- Server-HTTP-Tests: bereinigte Vorschau ohne Auftrag, idempotente Anlage und geänderte Replayablehnung. 21 Negativvarianten für Methode, Query/ForceQuery/RawPath, Origin/Fetch, Content-Type/doppelten Header, doppelte/unerlaubte JSON-Felder, Oversize, fremdes Ziel, Traversal, deaktiviertes/manuelles/Whole-Root-Profil und falschen Scope/Auditor; keine angelegte Arbeit.
- Vorhandener strenger JSONtransportparser wird mit Identitätsrouten geteilt. Deren eigene Denial-/Auditbehandlung bleibt erhalten; vollständige Server-/Go-Tests und Vet bestanden.
- Vollständiger Server-Race zunächst PASS 11,798 s; finale Wiederholung nach Prüfung aller Fetchkontextheader PASS 12,010 s. Windows/amd64- und Darwin/arm64-Crossbuilds bestanden (kein plattformspezifischer Restorebeleg).
- Opt-in `TestNativeServerOwnsPinnedLiteralRestoreWithoutSource`: tatsächlicher gemeinsamer Runnerbackup, Store/Owner geschlossen, Originalquelle entfernt; Server mit ausdrücklich gepinntem Literalprofil gestartet. Vorschau und Anlage plus identische Wiederholung jetzt tatsächlich über HTTPS/mTLS, leerer Targetparent nach Vorschau, gemeinsamer Runnerrestore und Status über mTLS. Unabhängiger Vergleich aller 257 ausgewählten Einträge; genau ein Restoreversuch. Vollständiger Serverneustart mit Recoverybarriere und erneutem erfolgreichen mTLS-Status. Native Race PASS 37,505 s (Test 36,47 s), `/readyz` weiter 503. Gleiche Engine-/Racehelperpins wie im [Serverprofilnachweis](2026-11-01-server-restore-profiles.md).

Nur synthetische private Ressourcen auf Rocky10, keine Host-/Cloud-/Power-/Produktionsänderung. Separate Labor-VM 192.168.1.173, weitere Plattformen/ACLs/Volumeidentitäten, volle Medien/Ausfallmatrix und unabhängige Sicherheits-/Betriebsprüfung bleiben offen. Native Dateibaumvorschau und Browserablauf sind noch nicht implementiert. AP08 bleibt offen; keine v1-Abnahme.
