# Native rest-server-Qualifikation: TLS-Transport und Append-only-Rechteprofil

13. November 2026, #7 (AP04). REQ-DATA-001–003, REQ-JOB-001; SEC-003/007/009/012/020. Ergänzt [Native restic-Labor](2026-10-29-native-restic-lab.md) und den [gemeinsamen nativen Runner](../development/2026-10-30-native-runner.md).

## Kontext und Status

Die native Kette (Backup, Restore, Retention, Datenblock-GC, Pins, Jobs) läuft gegen das lokale Repository. AP04 verlangt den Clientzugang mit qualifiziertem Append-only-Rechteprofil: die Quell-Clients sichern über das Netzwerk an die Appliance und dürfen niemals löschen (SEC-003). Status: vorläufig entschieden; die physische Unabhängigkeit und Produktfreigabe bleiben Freigabegates.

## Optionen und Entscheidung

- **Gewählt: rest-server als zweiter Backendtyp mit serverseitigem TLS und Append-only-Modus.** Die Appliance betreibt den gepinnten rest-server (0.14.0-ubos.1) vor dem Repository; die Quell-Clients sprechen `rest:https://...` mit `--cacert` gegen das serverseitige TLS-Zertifikat. Der Server läuft mit `--append-only`: jede Löschoperation des Netzwerkclients wird serverseitig abgewiesen. Die serverseitige Wartung (Forget, Prune, Repack) läuft weiterhin über den lokalen Repositorypfad auf der Appliance und benötigt keinen Netzwerkzugang.
- **Verworfen: mTLS mit dem Bestand rest-server.** rest-server 0.14.0 verifiziert keine Clientzertifikate (kein `ClientAuth`/`ClientCAs` in der tls.Config); mTLS erforderte einen Reverse-Proxy vor dem rest-server. Das gehört zur produktiven Plattformqualifikation (Rocky-Installation), nicht zu dieser Stufe. Die Transportverschlüsselung läuft über das serverseitige TLS-Zertifikat.
- **Verworfen: Append-only nur clientseitig zu behaupten.** restic-Clientflags erzwingen nichts; die Abweisung muss serverseitig geschehen und wird nativ nachgewiesen (Löschversuch → Fehler, Anhang → Erfolg).
- **Authentifizierung:** Die Laborstufe betreibt den Server ohne HTTP-Auth (--no-auth), weil der Socket nur an localhost gebunden ist und synthetische Daten trägt. Produktiv gehören .htpasswd-/Proxy-Auth und mTLS zur Plattformqualifikation; beides bleibt offene Grenze.
- **Identity-Prüfung:** Die Engine-Identity (`cat config` mit Repository-ID und Version 2) funktioniert unverändert über REST; die lokale Config-Digest-Prüfung (verifyConfig) bleibt dem lokalen Backendtyp vorbehalten. Der Repository-Digest wird bei der Anlage des REST-Backends aus dem lokalen Pfad ermittelt und gebunden.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Der Client kann über REST niemals löschen; das Append-only-Profil ist serverseitig erzwungen.
2. **Vertrauensgrenzen:** Der rest-server wird per Digest gegen das gepinnte Profil verifiziert; das TLS-Zertifikat wird im Labor synthetisch erzeugt und dem Client als --cacert gebunden.
3. **Angreifer/Fehler:** Löschversuch des Clients → serverseitige Abweisung (nativ nachgewiesen); Abbruch während des Backups → kein bestätigter Abschluss (der etablierte Belegfluss); TLS-Fehler → Abweisung, kein Klartext-Fallback.
4. **Rechte/Secrets:** Das Repository-Passwort über die bestehende FD-Pipe; keine Credentials in argv; der Labservice bindet localhost und trägt nur synthetische Daten.
5. **Datenerhalt:** Die serverseitige Wartung bleibt lokal und behält die vollen Rechte; der Netzwerkclient ist append-only.
6. **Wiederanlauf:** Der etablierte Journal-/Inspect-Fluss gilt unverändert; der REST-Client verhält sich wie der lokale (native Belege).
7. **Gegenmaßnahmen:** Append-only serverseitig, TLS mit --cacert-Bindung, Digest-qualifizierter Server, localhost-Bindung im Labor.
8. **Risiken:** Ohne mTLS authentifiziert der Server den Client nicht (nur Transportverschlüsselung) — produktiv durch Plattformqualifikation zu schließen (hinweisend); ohne HTTP-Auth im Labor. Keine Produktfreigabe.

## Nachweis und Freigabe

- Nativer Labortest: Backup über REST mit TLS, Restore über REST, Append-only-Negativ (Löschversuch des Clients schlägt fehl, Anhang erfolgreich), Repository bleibt intakt.
- Unit-Negative: REST-Bindung ohne CA abgewiesen; unbekannter Backendtyp abgewiesen.
- Offen: mTLS/Reverse-Proxy, HTTP-Auth produktiv, Plattform-/ACL-/Eigentümermatrix, physische Ausfälle, echte VM-Ausführung. Keine Produktfreigabe.
