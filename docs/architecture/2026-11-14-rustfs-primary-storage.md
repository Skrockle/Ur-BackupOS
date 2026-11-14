# RustFS-Primärspeicher für restic über S3: Entscheidungsvorlage und Teilplan

14. November 2026, #35 (AP04/AP14). REQ-DATA-001/002, REQ-JOB-001; SEC-004/007/008/012/013. Vor Implementierung geprüfte Entwicklungsentscheidung. Status: vorläufig entschieden; die Implementierungs- und Betriebsfreigabe bleiben gesperrt, bis die unter „Nachweis und Freigabe" gelisteten offenen Nachweise stehen.

## Kontext und Status

Bisher sieht AP04 die native restic-/rest-server-Integration als lokalen Primärspeicher vor; die gepinnten Engines sind restic 0.19.1 und rest-server 0.14.0 (`deploy/backends/profiles.json`), S3 ist als Archivziel (#19/AP16) eingeplant. Neu: AP #35 definiert RustFS — S3-kompatibler Objektspeicher in Rust, Apache-2.0-lizenziert — als lokalen Primärspeicher; restic läuft über sein S3-Backend statt über das rest-server-Protokoll. Auslöser ist die Nutzerentscheidung vom 14.11.2026 mit den Arbeitspaketen #35/#36. RustFS ist seit 16.09.2026 GA (1.0.0) und aktuell 1.0.5 (10.11.2026); der S3-Edge befindet sich in aktiver Umstellung (s3s → rustfs/gateway, Auswahl über `RUSTFS_S3_STACK=legacy|gateway`).

Betroffene Komponenten: Speicherpfad (neuer S3-Backendadapter neben dem bestehenden Datei-/Archivpfad), Job-/Vault-/Commitlogik, Engine-Pins in `deploy/backends`. Laborumgebung: VM „ur-backupos-dev" auf dem Tower mit acht virtuellen HDDs — sie trägt später das 8er-EC:2-Set der #36-Kette; die #35-Laborphase beginnt mit einem reduzierten Set.

## Optionen und Entscheidung

- **Gewählt: RustFS als lokaler Primärspeicher, restic über das S3-Backend.** Ein Protokoll deckt Primär- und Archivziel ab; Repository und Rechte werden pro Quelle gebunden (SEC-007). TLS ist Pflicht (SEC-004 nennt S3 ausdrücklich); eine TLS-Abschaltung ist keine Problemlösung.
- **Gewählt: Exakter Release-Pin mit geprüfter Herkunft.** Das RustFS-Release wird exakt fixiert (Kandidat: 1.0.5), die Summen gegen den Manifestdigest verifiziert — dasselbe Muster wie `deploy/backends/profiles.json`. Offen ist, ob RustFS-Releases GPG-signierte SHA256SUMS publizieren; falls nicht, folgt der Build aus gepinnter Quelle mit fixierter Rust-Toolchain (Muster der Go-Engines). Die Schwachstellenprüfung wird vor jeder Lieferung wiederholt; 1.0.4 war im Oktober ein Sicherheitspatch.
- **Gewählt: Append-only über serverseitige Policy.** Überschreiben oder Löschen vorhandener Backupobjekte wird am S3-Pfad abgewiesen (Kandidaten: Object-Lock/Versionierung; zu qualifizieren), quellenfremde Zugriffe scheitern. Die nativen restic-Lockdateien bleiben nutzbar; das Mapping von restic-Locks auf S3-Objekte ist ein Laborthema.
- **Gewählt: Getrennte Wartungsidentität.** Die RustFS-Admin-API gehört ausschließlich einer eigenen Wartungsidentität; Backup-Identitäten erhalten je Quelle minimale Rechte auf ihr eigenes Bucket/Prefix. S3-Credentials laufen ausschließlich über den Vault (SEC-008), nie über argv, URLs oder Logs.
- **Verworfen: Fortführung mit rest-server als Primärspeicher.** Er bleibt als gepinnter Fallback erhalten, bis #35 abgenommen ist; die Nutzerentscheidung und die gemeinsame S3-Abdeckung von Primär- und Archivziel sprechen für den Wechsel.
- **Verworfen: MinIO.** AGPL-Wechsel und eingestellte Annahme von Community-Änderungen widersprechen der Wartbarkeitsbewertung; RustFS ist Apache-2.0-lizenziert.
- **Verworfen: Ceph/Garage.** Betriebsgewicht (Ceph) bzw. fehlende Object-Lock- und Verschlüsselungsabdeckung (Garage) passen nicht zum Backup-Primärpfad.
- **Multipart und Konkurrenz:** Multipart-Uploads und konkurrierende Schreibvorgänge werden separat geprüft (Abnahme #35); die gemeinsamen Ressourcen- und Lockmuster gelten unverändert.
- **Schnittstellen:** Der S3-Pfad wird als Backendadapter am gemeinsamen Speicherpfadmodell angebunden (REQ-ARCH-002); die Commitlogik bleibt unverändert (SEC-012: Erfolg erst nach dauerhaft bestätigtem Backendabschluss, REQ-JOB-001); Secrets nur über den Vault.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Nutzdaten bleiben restic-verschlüsselt; Metadaten, Schlüssel (Vault), Identitäten und Steuerzustand sind unverändert betroffen; unabhängige Kopien (rotierende USB-Archive, AP15/#18) bleiben Pflicht und werden durch den S3-Primärspeicher nicht ersetzt.
2. **Vertrauensgrenzen:** Quelle → Agent → Appliance → RustFS (S3 über TLS) → USB. Der Client erhält ausschließlich append-only Rechte auf sein eigenes Repository; die Wartungsidentität ist getrennt; wer die Admin-API hält, kann Objekte entfernen — sie gehört deshalb nicht der Backup-Identität.
3. **Angreifer/Fehler:** Kompromittierter Client: kann weder fremde Repositories lesen noch alte Punkte entfernen (SEC-007-Nachweis). Manipulierte Engine- oder Updatequelle: Digest-Pin plus Herkunftsprüfung. Abbruch und Neustart: kein falscher Erfolg, Abgleich vorhandener Ausgänge (SEC-012). Platzmangel: Quoten begrenzen; Schutzfristen werden nicht angehoben (SEC-013). Veralteter Steuerzustand: Locks und Reconciliation unverändert. Nicht betroffen: Browsergrenzen (keine neuen Browserpfade in diesem Teilplan) und der USB-Pfad (unverändert).
4. **Rechte und Secrets:** Minimale Rechte je Quelle; Credentials ausschließlich im geschützten Vault-Pfad; Widerruf über die vorhandenen Identitäten; Rettungsweg bleibt USB-Archiv plus restic-Schlüsselrettung (AP20/#23).
5. **Datenerhalt:** Commitgrenze ist der dauerhaft bestätigte Backendabschluss; die restic-Lockdateien bleiben nativ nutzbar; Retention beachtet Abhängigkeitshüllen und ausstehende Kopien (SEC-013); Wiederholung und Teilabschluss laufen über die vorhandenen Journal- und Reconciliationmuster.
6. **Wiederherstellung:** Restore ohne Originalquelle und Appliance erfordert restic-Binary, Schlüssel und das gepinnte RustFS-Release; aus dem 8er-EC:2-Set zusätzlich nach zwei Plattenausfällen (#36). Isolierung im Labor; gesunde Kopien bleiben unberührt.
7. **Gegenmaßnahmen und Alternativen:** Release-Pin mit Herkunftsprüfung, TLS-Pflicht, append-only Policy, getrennte Wartungsidentität, Quoten, Labor-Opt-in. Die Alternative rest-server bleibt gepinnt und wird erst nach der #35-Abnahme ersetzt.
8. **Restrisiken:** RustFS ist jung (GA 09/2026, laufender S3-Edge-Umbau) — Engine-Wechsel- und Updatequalifikation sowie S3-Semantikdifferenzen (Listenkonsistenz, Lock-Semantik) bleiben offene Qualifikationspunkte; die physische Ausfallmatrix (#36) steht aus. Diese Punkte sperren die Betriebsfreigabe, nicht die Laborarbeit.

## Nachweis und Freigabe

Teilplan im Muster der #16-Kette (Vorlage → Labornachweis → produktive Integration):

1. **Herkunfts-/Pin-Qualifikation:** RustFS-Release gegen veröffentlichte Summen und Signaturen prüfen, Pin in `deploy/backends` anlegen, Schwachstellenprüfung dokumentieren. Falls keine signierten Summen: Build aus gepinnter Quelle mit fixierter Toolchain.
2. **Labor #35-Kriterium 1:** RustFS und restic versioniert und herkunftgeprüft im isolierten Labor betreiben; TLS und getrennte Wartungsidentität nachweisen.
3. **Labor #35-Kriterium 2:** Backup und Restore über S3 nachweisen; Negativfälle: Überschreiben vorhandener Backupobjekte, deren Entfernung und quellenfremde Zugriffe werden abgewiesen; native Sperren bleiben nutzbar; Multipart und konkurrierende Schreibvorgänge separat.
4. **Anbindung #35-Kriterium 3:** Qualifizierten S3-Pfad an die vorhandene Job-, Vault- und Commitlogik anbinden; Schema- und Persistenzfolgen nur, wenn der S3-Pfad neue Zustandsfelder braucht.
5. **Erst danach die #36-Kette:** 8er-EC:2-Set aus LUKS2- und XFS-Geräten mit verifizierter Mountidentität auf „ur-backupos-dev" einrichten, Kaltstart-, Heal- und Stromausfallmatrix, physische Ausfalltests getrennt auf einem isolierten Testhost belegen.

- **Ausgeführt:** bisher keine Tests; diese Entscheidung ist eine Planungsgrundlage.
- **Offen (sperrt Implementierungs- und Betriebsfreigabe):** Herkunfts- und Pin-Qualifikation, S3-Policy- und Append-only-Nachweis, Multipart- und Konkurrenzprüfung, Produktintegration, physische Ausfallmatrix (#36).
- **Migration und Rückfall:** Der rest-server-Pin bleibt gepinnt; vorhandene Repositories werden nicht konvertiert — S3-Repositories sind neue Repositories. Rückfall ist der Weiterbetrieb über den rest-server-Pfad bis zur #35-Abnahme.
- **Abgleich:** Die Roadmap nennt für AP04 den rest-server als Primärspeicher; die Abweichung ist hier sichtbar gemacht und wird mit der #35-Abnahme konsistent korrigiert. `deploy/backends/README` wird erst mit dem tatsächlichen Pin erweitert.
