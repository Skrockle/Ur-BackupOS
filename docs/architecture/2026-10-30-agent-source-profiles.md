# Lokale Agentenquellprofile

AP05/#15, REQ-CLIENT-002, SEC-006/008/011/016/017. Vorläufiger Entwicklungsvertrag, keine Plattformfreigabe. Angebote des Controllers enthalten keine Pfade oder Kommandos. Geschützte lokale Profile binden Policy/Source/Repository, kanonisches Quellroot, begrenzte relative Dateiauswahl und Ausschlüsse sowie explizites Konsistenzprofil.

Erster Prüfpfad: ausdrücklich gewähltes Live-Dateiprofil, ohne transaktionale oder Anwendungskonsistenzzusage. Leeres/default Konsistenzprofil und nicht qualifizierte Snapshotbehauptungen sperren. Snapshot-/VSS-/QNAPprofile benötigen anschließend ihren eigenen nachgewiesenen Helper-/Snapshotvertrag; nicht durch Livebetrieb ersetzen.

Profile werden über den gemeinsamen privaten Bundleowner geladen. Rootwechsel, Symlinkroot, Traversal, Options-/Globinjektion, ungebundene Policy und Überlappung mit Agentstate/Runtime/Schlüsseln werden abgewiesen. Dateiauswahl und Ausschlüsse sind lokale relative Namen, keine freien CLI-Muster. Umsetzung nativer Ausschlusssemantik sowie FD-/Mount-/Snapshotidentität vor tatsächlichem Start gesondert qualifizieren; ein geprüfter Pfadstring allein beseitigt kein Launchrennen.

Schutzgüter sind Quellgrenze, Agentenschlüssel und Backuppunkte. Controllerantworten dürfen lokale Profile nicht erweitern. Lokale kompromittierte Root-/Serviceidentität bleibt außerhalb privater Dateirechte; das ersetzt keine Hosttrennung. Profilprüfung führt keine Hooks, Freezes oder Backups aus. Start braucht weiter gültige Dispatch-/Lease-/Qualifikations-/Secret-/Helperfreigaben. Unbekanntes bleibt gesperrt. Native Inhalte/Metadaten und echte Restoreprüfung bleiben Pflicht, insbesondere ACLs/Eigentümer/xattrs/Links und Quelländerungen.

Das private Profilbundle speichert zusätzlich einen plattformspezifischen Digest der nativen Geräte-/Inodeidentität der Quellwurzel. Eine spätere Wiederöffnung mit ersetztem Verzeichnis wird damit ebenfalls abgewiesen (zuerst echter fehlschlagender Regressionstest). Dieser Digest ist kein Dateisystem-UUID-/Mount-/Snapshotbeweis; Gerätewiederverwendung, legitime Umnummerierung und fremde Mounts müssen vor produktiver Freigabe vom qualifizierten Mountowner behandelt werden. Kein automatisches Neubinden nach Identitätswechsel.

## Optionen, Entscheidung und Grenzen

Verantwortlich: Projektentwicklung; Status vorläufig entschieden für private Profilmetadaten, native Ausführungsfreigabe weiterhin gesperrt. Freie Controllerpfade erweitern die lokale Leseberechtigung und werden verworfen. Reine Stringprüfung schützt nicht gegen Pfadtausch. Gewählt wird daher die lokale immutable Bindung mit gehaltenem `os.Root`, zusätzlicher aktueller Pfadprüfung und erneutem Geräte-/Inodevergleich beim Wiederöffnen. Das Format berührt weder Controller-Schema 9 noch restic-Repositoryformate. Keine automatisierte Migration alter Profile oder Neubindung; ein neues Bundle wird nur ausdrücklich angelegt.

Das Profil enthält ausschließlich Metadaten, keine Schlüssel, nativen Argumentlisten oder Backendzugangsdaten. Private Bundle-/Elternrechte begrenzen lokale Änderungen. Root- oder kompromittierte Serviceidentitäten können diese Grenze weiterhin überwinden; das Profil wird nicht als Signatur oder Plattformattest behandelt. Alle Eingaben und Listen sind begrenzt. Fehlende Quelle, fremde Bindung, Symlinkroot, unlesbare Auswahl und unklare Identität blockieren. Ein ausgewählter Symlink darf als Linkmetadatum erhalten bleiben; seine Zielberechtigung wird dadurch nicht erteilt. Ausschlusssemantik ist noch nicht an eine Engine angebunden.

## Native Qualifikation und nächste Sperren

`TestNativeBackupThroughHeldSourceDescriptor` auf Rocky10 mit restic 0.19.1/ubos.1 zeigt: Ein nackter `/proc/self/fd/4` erzeugt bei Exit 0 einen Null-Datei-Snapshot des Procfs-Links. Der gemeinsame vollständige Dateiabschlussparser weist ihn zurück. Eine feste Auswahl `.../approved.txt` und `.../outside-link` unter der gehaltenen Wurzel sichert dagegen nach Root-Pfadtausch weiterhin die ursprüngliche Datei und den unverfolgten Link; isolierter Restore stimmt im Manifest überein. Die FD-Nummer gilt nur für das Labor (Passwort FD3), nicht für die produktive Prozessbelegung.

Das beweist weder rekursive Auswahl unter gleichzeitig wechselnden Unterverzeichnissen noch Mount-/Snapshotidentität oder vollständige Rootmetadaten. Native Startintegration bleibt bis zum qualifizierten Auswahl-/Mountowner gesperrt; kein bloßer Path-Check vor Start. Live-Dateikonsistenz ersetzt weder Snapshot- noch Anwendungskonsistenz. Watchdog, Helperrechte und unverwechselbare Secret-/Dispatchbindung sind weitere Pflichtnachweise aus AP03/AP05.

## Datenerhalt, Wiederanlauf und Nachweise

Initialize legt nur ein neues privates Bundle an; vorhandene Profile werden nicht überschrieben. Check/Open lesen Profile und Quellmetadaten, führen weder Backups, Hooks, Freeze noch Löschoperationen aus. Geschützte State-/Runtime-/Schlüsselpfade und Profile müssen von der Quelle getrennt bleiben. Nach Abbruch bleibt kein erfolgreicher Jobabschluss zurück; die spätere Ausführung muss den gemeinsamen Claim-/Receiptowner verwenden. Wiederherstellung bestehender Sicherungen bleibt vom Profil unabhängig und benötigt die bereits vorhandenen Engine-/Schlüssel-/Restorepfade.

Tests prüfen gültige Bindung, ausdrückliches Liveprofil, Traversal-/Glob-/Duplikatgrenzen, private unveränderliche Speicherung, ausbrechende Zwischenlinks, Symlinkroot, Roottausch auch nach Neustart, geschützte Pfade und geschlossenen Handle. [Entwicklungsnachweis](../development/2026-10-30-source-profiles.md). Plattform-/VM-/Metadatenfreigaben bleiben offen; keine Betriebsfreigabe aus diesem Teilblock.
