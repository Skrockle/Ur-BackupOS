# Restorefähigkeiten in der gemeinsamen Claimadmission

1. November 2026, #17/#14/#15. Vorläufige Entscheidung von Codex; unabhängige Sicherheits-/Betriebsabnahme offen. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/008/011/012/016/020/021.

## Problem, Optionen und Entscheidung

Der neue native Abschluss-/Recoveryowner unterstützt das erste Whole-Root-Profil, während dauerhafte Restoreabsichten bereits selektive oder andere private Ziele benennen können. Nur die Jobart Restore im Runner zu aktivieren würde ungeeignete Absichten claimen und deren Versuche/Sperren konsumieren. Eine zweite Warteschlange oder native Sondersteuerung würde den gemeinsamen Jobowner umgehen.

Gewählt: Der vorhandene interne `ClaimScope` erhält eine begrenzte Liste expliziter Restorefähigkeiten: Policy, opake Ziel-ID/Fingerprint und Auswahlprofil `whole-root`. Der gemeinsame Store prüft die dauerhaft gespeicherte Absicht innerhalb derselben Claimtransaktion vor Versuchserhöhung/Lockvergabe. Nur exakt gebundene Ziele und Auswahl `.` passen. Fehlende historische Absichten und unpassende Auswahl/Ziele bleiben unangetastet wartend; beschädigte vorhandene Metadaten werden nicht als normale Nichtübereinstimmung verschluckt. Kein freier Pfad, Secret, Grant oder Netzwerkeingang in diesen Fähigkeiten.

Bestehende interne Scopes ohne diese Liste behalten ihre bisherige Bedeutung. Eine vorhandene eingeschränkte Liste muss alle als restorefähig beworbenen Policies abdecken und darf keine doppelten/mehrdeutigen Paare enthalten. Native Runtimes aktivieren automatische Restorejobs ausschließlich über zusätzliches privates gepinntes `RestoreJobs`; SourceProcess, Targetopt-in und vollständige passende Zielpins bleiben Pflicht. Standardserver bleibt deaktiviert.

Der gemeinsame Runner übernimmt eine unabhängige Kopie des gesamten Scopes. Der Router verbindet weiterhin nur disjunkte Policies und identische Arten; eingeschränkte Restorefähigkeiten werden pro Policy unverändert vereinigt. Mischungen eingeschränkter und historisch unbeschränkter Restoreadmission werden verweigert, statt durch den kartesischen Scope eine Teilautorität zu erweitern. Zurückgegebene Scopes und Calleränderungen dürfen keine laufende Fähigkeit verändern.

## Schutzgüter und Grenzen

Schutzgüter: dauerhafte Absichten/Claims/Locks, Restoreziele, Backuppunkte, Vault und unveränderte unsupported Warteschlange. Fehler/Angriffe: gültiges fremdes privates Zielprofil, gleiche ID mit anderem Digest, selektive/historische Absicht, manipulierte Capabilitylisten, falsche Policy, spätere Caller-Slicemutation und zu breite Routervereinigung. Typ/Anzahl/IDs/Digests/Profil begrenzen; keine dynamische Fähigkeitsauffrischung und keine Auflösung von Rootpfaden im Scheduler. Fähigkeiten sind ausschließlich Behauptungen eines vertrauenswürdigen internen Adapters, keine Benutzerberechtigung. Frische Rechte/Audit bei Absichtsanlage und alle nativen Claim-/Vault-/Point-/Ziel-/Prozess-/Commitprüfungen bleiben nötig.

Unklarer Ausgang bleibt Reconciling mit Locks. Die Änderung autorisiert keine Wiederholung historischer Boxen, keine Bereinigung, kein Unlock und keine Retention. Physische Geräte/Medien, fremde ACLs/Owner, Plattformen, volle Ziele, Prozessabbrüche mit unvollständigen Präfixen und unabhängige Abnahmen bleiben gesonderte Gates. Selektive Wiederherstellung bleibt v1-Anforderung; das erste Profil reduziert sie nicht.

## Ausführung, Nachweise und Rückfall

Zuerst RED für passende/unpassende dauerhafte Absichten, mehrdeutige Scopes und Router-/Kopiergrenzen; dann gemeinsame transaktionale Auswahl, Scopekopie/Router, natives privates Opt-in und echte Runnerintegration. Reales Runnerbackup, Controllerneustart/Quellenverlust, mehrere ungeeignete Absichten vor einer passenden, automatischer isolierter Restore, erneuter Datenvergleich, erfolgreicher Storecommit und unberührte ungeeignete Queue prüfen. Go/Vet/Race/Crossbuilds und relevante native Matrix getrennt belegen.

Kein Stateschema-/Backupformat-/Engine-/Helperwechsel. Neues Runtimeopt-in ist ausdrücklich gepinnt; abweichende vorhandene Manifeste werden nicht still erweitert oder zurückgestuft. Alte Scopes/Standardruntimes ohne Restorefähigkeiten bleiben unverändert. Nur neue private synthetische Rocky10-Testressourcen, kein VM-Nachweis für 192.168.1.173, keine Produktionsdaten/Hostgeräte/Cloud/Power-/Kostenaktion. Keine v1-Freigabe aus dem Teilnachweis.
