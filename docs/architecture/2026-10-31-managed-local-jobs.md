# Lokaler Jobowner im Server-Lebenszyklus

31. Oktober 2026; AP04 #14 / AP05 #15, REQ-ARCH-002, REQ-JOB-001/003 und SEC-006/008/011/012/019/020/021. Vorläufig für Entwicklung entschieden, Produkt-/Betriebsfreigabe offen.

## Entscheidung und Datenfluss

Die bestehende private Serverkonfiguration erhält einen optionalen konkreten LocalJobs-Vertrag. Er öffnet ausschließlich einen bereits ausdrücklich initialisierten, gepinnten SourceProcess-restic-Adapter am selben Store des Servers. Keine automatische Schema-/Runtimeanlage, kein freies Programm oder HTTP-Startendpunkt. Privat provisionierte Bindungen bleiben im bisherigen nativen Runtimejournal gepinnt. Der gleiche Runner besitzt Planung, Pool-/Lastadmission, Claims, Leases und Resolve.

Vor HTTP-Annahme muss die Runner-Startinventur einschließlich PlanDue erfolgreich sein. Ein internes Ready-Signal des Runners ist nur diese Lebenszyklusbarriere, niemals backup_ready oder Releasefreigabe. Recoveryfehler schließen Listener/Owner und verhindern Arbeit. Endet der Runner unerwartet, wird HTTP geordnet beendet; keine stumme Weiterführung eines Servers ohne beauftragten Jobowner.

Serverabbruch und Close canceln und joinen den Runner, schließen dann den nativen Adapter und erst nach bestätigtem Adapter-Closeabschluss den gemeinsamen Store. Ein bounded Closefehler darf den Store nicht unter noch laufenden Adaptercallbacks schließen. Der Adapter veröffentlicht dafür ausschließlich seinen tatsächlichen Closeabschluss, unabhängig vom Fehlerwert. Überlebende native Prozesse bleiben durch geerbte Guards und dauerhafte Unknown-/Lockzustände gefencet.

## Sicherheitsbewertung

1. Schutzgüter: Server-TLS-/Witnessdateien, Vault, Job-/Lockzustand, native Belege und Repositories. Keine Secretwerte in JSONkonfiguration oder Serverantworten.
2. Nur private owner-only Serverkonfiguration wählt das lokale Profil. Browser/Agenten erhalten keine Prozess-/Pfad-/Lastautorität. Managed state ist erforderlich; Recoveryadministration verbietet Jobstart.
3. Source-, Repo-, Journal-, Scratch- und Profildirectories dürfen Server-/Witnesstrustdateien nicht enthalten oder überschreiben. Gleichzeitiger nativer Empfang ist nur mit disjunkten Verzeichnissen und Source-/Repositorybereichen zulässig. Sonst Start verweigern.
4. Keine neuen Privilegien, Rechte, Netzwerklistener oder Installationsaktionen. Kein SourceProcess-loser direkter Executor im Serverprofil. Root-/Mount-/Rechte-/Installationsqualifikation bleibt offen.
5. Der gleiche Store wird einmal geöffnet, keine zweite Epoche/Steuerung. Inventurbarriere vor Arbeit, Ownerfehler stoppen statt neu zu starten. Kein Erfolg aus Readiness oder Serverprozess. Unklare Prozessenden behalten Unknown/Locks.
6. Restore-/Repositoryformat unverändert. Open-only Runtime verlangt erhaltene passende Belege; fehlendes/fremdes Journal oder alte Metadaten werden nicht still angenommen. Isolierter Restore bleibt eigener Owner.
7. Verworfen: zweiter Store, automatisches Runtime-init, Hintergrundrunner ohne Fehleraufsicht und Storeclose vor Callbackjoin.
8. Offen bleiben Remoteagentendienst, plattform-/NAS-/Mount-/Hardware-/unabhängige Sicherheits-/Betriebsfreigaben und separate Labor-VM. Kein v1-Abschluss aus lokalem Serverprofil.

## Prüfvertrag

Ready erst nach tatsächlichem Recover/PlanDue; Fehlpfade schließen die Barriere. Modelltests für Aufsicht, Kontextabbruch, einmaligen Start, Close vor/bei/nach Serve, gehaltenen Store bei unbestätigtem Callbackende, Invalidkonfiguration und Trust-/Receiverüberlappung. Reale mTLS-Serverprobe mit demselben Store, tatsächlichem Source-Runnercommit und isoliertem Restore; Receiver-/Ownerfehler sowie Wiederanlauf prüfen. Go/Vet/Race/Crossbuild und native Matrix; keine echten Produktions-/Geräte-/Power-/Kostenänderungen.
