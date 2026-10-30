# Gemeinsame Adapterzuordnung vor Jobausführung

30. Oktober 2026; AP04 #14 / AP05 #15, REQ-ARCH-002, REQ-JOB-001/003 und SEC-011/012/020/021. Vorläufig für Entwicklung entschieden; keine Plattform- oder Produktfreigabe. Verantwortlich: Projektentwicklung; unabhängige Betriebsabnahme offen.

## Entscheidung und Arbeitsvertrag

Der gemeinsame Runner erhält einen optionalen Router für maximal acht interne, endlich gescopte Adapter. Ein zweiter Runner pro Agent würde getrennte Startinventuren und Parallelitätsgrenzen schaffen. Stattdessen bleiben Claim, Lastprüfung, Poolstartfenster, Leaseerneuerung und Resolve beim bestehenden Runner/Store. Ein Einzeladapter bleibt unverändert möglich.

Jeder Policy gehört genau einem Adapter. Alle Adapter müssen dieselbe Menge von Jobarten anbieten: Der bestehende ClaimScope beschreibt ein kartesisches Produkt; eine beliebige Vereinigung verschiedener Arten könnte zusätzliche ununterstützte Claims erzeugen. Die gemeinsame Scopegröße bleibt auf 32 Policies begrenzt. Konfiguration wird beim Bau kopiert und danach nicht aus veränderlichen Adapterangaben neu gelesen.

Vor irgendeinem Inspect/Execute muss eine vollständige Router-Recovery erfolgreich sein. Die komplette Storeinventur wird einmal geprüft und jedem Adapter seine vollständige Policy-/Arthistorie übergeben, einschließlich abgeschlossener und fehlgeschlagener Versuche. Unzugeordnete running/reconciling-Aufträge sperren alle Adapter vor deren Aufruf. Unzugeordnete wartende/historische Aufträge werden nicht beansprucht. Jeder Adapter muss weiterhin sein vollständiges natives Inventar einschließlich unbekannter Operationen prüfen. Die Filterung ist keine Erlaubnis, fremde native Punkte zu ignorieren.

## Sicherheitsbewertung

1. Schutzgüter sind dauerhafte Claims, Ressourcenlocks und native Abschlussbelege; keine neuen Daten-/Schlüsselzugriffe.
2. Nur interne vertrauenswürdige Adapter werden konfiguriert. Kein HTTP-Eingang, keine automatische Agentregistrierung oder Secretfreigabe entsteht.
3. Überlappung, leere/zu große Fähigkeiten, verschiedene Arten und unbekannte aktive Jobs werden abgewiesen. Fehler oder Abbruch während einer Adapterinventur lassen die globale Barriere geschlossen. Recovery ist einmalig; kein stiller zweiter Versuch nach Teilfehler.
4. Keine neuen Rechte, Secrets, Prozesse, Mounts oder Löschoperationen. Childadapter behalten ihre bestehenden Rechte und Prüfpflichten.
5. Der Router verändert keine Outcomes und bestätigt keine Quieszenz. Unbekannte Zuordnung gibt Fehler/kein Execute; Runner und Store bewahren den Abgleichschutz. Einzelne Inventurfehler geben keine vorher erfolgreich geprüften Adapter frei.
6. Backupformate und isolierter Restore bleiben unverändert; bestehende Schlüssel-/Recoveryanforderungen gelten weiter.
7. Einzelrunner bleiben rückwärts kompatibel; getrennte Runner und dynamische Nachregistrierung werden wegen unvollständiger globaler Admission verworfen.
8. Der Router ist keine Qualifikation eines Remoteagenten. Sourcehelper-/Dispatch-/Secretadmission, tatsächliche Prozessquieszenz und geschützte Abschlussbelege bleiben vor dessen Registrierung erforderlich. Gemeinsame Unixrechte/physische Trennung bleiben ungeprüft.

## Nachweise und Rückfall

Tests zuerst: mehrfache Adapterzuordnung, kopierte Fähigkeiten, uneindeutige Konfiguration, vollständige Historie, fremde aktive Jobs, zweite Recovery, konkurrierender Aufruf während Recovery, Teilfehler und Cancellation. Anschließend gemeinsame Runnerintegration und vorhandene native Backup-/Restoreprobe über den Router, Go/Race/Vet. Kein Schema-/Formatwechsel und kein automatischer Betriebsschalter; Rückfall auf Einzeladapter bleibt möglich. Reale separate Labor-VM, plattformspezifische Abnahme und CI müssen getrennt belegt werden.
