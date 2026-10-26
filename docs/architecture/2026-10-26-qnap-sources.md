# QNAP-NAS als Sicherungsquellen

Stand: 26. Oktober 2026. Verantwortlich: Projektentwicklung. Status: QNAP-Unterstützung und eigener App-Pfad auf Nutzerauftrag festgelegt; technische Qualifikation offen. Noch kein QNAP-Laufzeitnachweis oder unabhängiger Sicherheitsreview.

## Kontext und Entscheidung

A19 und REQ-QNAP-001–003 ergänzen den bestehenden Quellumfang. Eine eigene installierbare QNAP-App ist vom Nutzer ausdrücklich als möglicher Vertrauenspfad benannt. Gewählt wird eine dünne QPKG-Paketintegration für den gemeinsamen Go-Agenten und versioniertes restic. Eigene produktive Fachlogik bleibt im gemeinsamen Go-Modul (REQ-ARCH-002/003). QTS und QuTS hero, CPU, Firmware und Paketabhängigkeiten werden separat qualifiziert. Ein Installationspaket bedeutet noch keine offiziell von QNAP zugelassene App.

Der Agent liest ausgewählte Freigaben aus einem nachgewiesenen Snapshot oder einem ausdrücklich gewählten Live-Dateiprofil. restic verarbeitet Daten auf dem NAS und überträgt sie verschlüsselt zum quellbezogenen Repository auf der Appliance. Dadurch bleibt die geforderte quellseitige Datenreduktion das Entwicklungsziel. Steuerung und Ergebnisse verwenden den gemeinsamen mTLS-Agentenvertrag; Quellen, Jobs, Archive, Retention und UI werden gemeinsam implementiert. Das QPKG enthält ausschließlich Paket-/Startintegration, keine eigene Verwaltungsoberfläche oder zweite Backupsteuerung.

Verglichene Alternativen: verschlüsseltes SMB3-Pull wäre ohne lokale App möglich, kann jedoch erhebliche NAS-Lesetransfers und abweichende Metadaten verursachen. SMB3 ist kein TLS; ein solcher Produktpfad würde vor Implementierung eine ausdrückliche Anpassung und Prüfung von REQ-DATA-001/SEC-004 erfordern. Er ist hier nicht freigegeben. QNAP-Snapshotreplikation ersetzt kein unabhängiges restic-Archiv; unveränderten Umfang ohne QNAP fortzuführen erfüllt A19 nicht. NFS/rsync und freie SSH-Rootkommandos werden nicht als unbeprüfte Ersatzwege eingeführt.

## Sicherheitsbewertung

Betroffen: REQ-QNAP-001–003, REQ-DATA-001–003, REQ-CLIENT-001, REQ-RESTORE-001/002, REQ-OPS-001/002/004; SEC-001–004, SEC-006–021.

1. **Schutzgüter:** Freigabedaten, ACLs/Eigentümer, Quell-Snapshots, NAS- und Agentidentität, Repositoryschlüssel, Jobzustand und unabhängige Archivkopien.
2. **Vertrauensgrenzen:** QNAP-Administration installiert das Paket; der Netzwerkagent läuft mit minimalen Leserechten. Privilegierte lokale Snapshotoperationen erhalten eine getrennte typisierte Helpergrenze, sofern technisch notwendig. NAS-Root kann gelesene Daten beeinflussen; das Backend vertraut weder Quellberichten noch Dateipfaden als Sicherheitsbeweis.
3. **Angreifer/Fehler:** Kompromittierte Quelle, manipuliertes Paket, Traversal/Symlinks, ACL-Zugriffslücken, fehlendes Volume, Snapshotlöschung, Linkverlust, Neustart und volles Repository. Erforderliche ungelesene Daten ergeben Teilfehler; ein leeres Mountverzeichnis ist keine erfolgreiche Quelle.
4. **Rechte/Secrets:** Eigene widerrufbare mTLS-Identität und quellbezogenes Append-only-Repository; keine Prune-Rechte des Clients. Secrets geschützt übergeben, nicht in Argumenten/Logs. Restore-Schreibzugang separat und nur für das gewählte Ziel. Installationsrechte sind keine Freigabe für einen dauerhaft privilegierten Netzwerkdienst.
5. **Datenerhalt:** Snapshotidentität und Jobzustand persistent binden. Unbekanntes Backendende abgleichen; kein Erfolg ohne dauerhaften Abschluss. Vorhandene NAS-Snapshotretention nicht global ändern. Nur eindeutig selbst angelegte, nicht mehr benötigte Testartefakte bereinigen. Erforderliche Snapshotpins und Abbruchfreigaben sind vor Implementierung nachzuweisen.
6. **Wiederherstellung:** Inhalt und Metadaten in einem neuen isolierten Ziel vergleichen, danach Ersatz-NAS und unabhängige USB-/S3-Kopie ohne Original-NAS prüfen. Benutzer-/SID-Zuordnung gehört zum Restoreprofil. Systemkonfiguration, Apps, VMs und LUNs haben separate noch offene Recoveryprofile.
7. **Gegenmaßnahmen:** Geprüfte Paketidentität/Signatur und Kompatibilität vor Installation, gemeinsame Updatepolitik, begrenzte Worker/Timeouts, serverseitige Qualifikation und negative Tests. Keine Abschaltung von TLS-/Signaturprüfungen als Installationslösung. QNAP-Paketsignatur und vorhandene TUF-Entwicklungsupdates sind unterschiedliche Vertrauenspfade; automatische QPKG-Updates sind noch nicht implementiert.
8. **Restrisiken:** SDK-/Snapshotrechte, sicherer Paketvertrauensanker, Metadatentreue und sichere lokale Zustandsablage müssen am konkreten NAS bestätigt werden. Diese offenen Fragen sperren die jeweilige Produktfreigabe. Synthetische Offline-Entwicklung und klar begrenzte Laborprüfungen bleiben möglich.

## Nachweise, Migration und Rückfall

Der [Teilplan](../superpowers/plans/2026-10-26-qnap-source-qualification.md) verlangt Installation/Update/Entfernung, falsche Pakete/Identitäten, vollständigen Metadatenrestore, Snapshotverlust, Backendabbruch und Neustart. Bestehende restic-Formate und der aktuelle Entwicklungskanal werden durch diese Dokumentation nicht geändert. App-Entfernung stoppt die eigenen Prozesse und widerruft die Registrierung; vorhandene Backups werden erhalten. Paketrollback erfordert kompatiblen Agentzustand und beibehaltener Snapshot-/Jobzuordnung.

## Herstellergrundlagen

Geprüft am 26. Oktober 2026; Herstellermechanismen, keine Ur-BackupOS-Abnahmen:

- [QNAP: manuelle QPKG-Installation](https://www.qnap.com/hu-hu/how-to/faq/article/how-to-install-qnap-applications-qpkg-files-manually). Die allgemeine Anleitung ersetzt keine Paket-/Signaturqualifikation der konkreten Firmware.
- [QTS 5.2: Snapshot-Freigaben](https://docs.qnap.com/operating-system/qts/5.2.x/en-us/snapshot-shared-folders-8E32E3B5.html): Snapshotfähigkeit hängt unter anderem vom NAS-Modell ab.
- [QTS 5.2: Freigabeeigenschaften](https://docs.qnap.com/operating-system/qts/5.2.x/en-us/editing-shared-folder-properties-BC0493DE.html): SMB3-Verschlüsselung ist eine Freigabeoption, kein Beweis für die Fähigkeiten unseres Adapters.
- [QuTS hero h5.3: Snapshot-Einstellungen](https://docs.qnap.com/operating-system/quts-hero/5.3.x/en-us/snapshot-global-settings-0B15A683.html): zugreifbare Snapshotordner und automatische Löschregeln müssen beim Quellenprofil berücksichtigt werden.
- [QNAP: QTS-/QuTS-hero-Snapshotreplikation](https://www.qnap.com/en-us/how-to/faq/article/can-i-backup-snapshot-from-qts-to-quts-hero): keine plattformübergreifende native Snapshotkompatibilität voraussetzen.
