# Rocky-Testumgebung: erste Bestandsaufnahme

Stand: 25. Oktober 2026. Vom Nutzer als Testumgebung benannt: `ur-backupos-dev`, `192.168.1.173`. Der erste Abschnitt dokumentiert die historische lesende Bestandsaufnahme vor der Einrichtung. Den aktuellen SSH-/Paket-/Exporterzustand beschreibt die Fortschreibung am Ende; Datenträger wurden weiterhin nicht formatiert oder verändert.

## Bestätigte Beobachtungen

| Merkmal | Beobachtung / Beleg |
| --- | --- |
| VM/Name | QEMU/noVNC-Tab und bestehender Shellprompt `admin@ur-backupos-dev`. |
| System | Loginbanner: Rocky Linux 10.2 (Red Quartz), Kernel `6.12.0-211.68.1.el10_2.x86_64`, x86_64. Paket-/Releaseprüfung für den Laufzeitplan steht zusätzlich aus. |
| Adresse | `ip address`: `192.168.1.173/24` dynamisch auf `enp1s0`, MTU 1500. Keine Reservierung/statische Konfiguration geändert. |
| CPU | `nproc`: 4. |
| RAM/Swap | `free`: 7.857.856 KiB RAM, rund 7,5 GiB; 6.713.340 KiB Swap. Verschlüsselung des Swap nicht geprüft; kein qualifiziertes Produktprofil. |
| Systemplatte | `lsblk`: `vda`, 64 GiB, EFI/Boot und LVM für `/`, Swap und `/home`. |
| Weitere Platten | `vdb` bis `vdi`, jeweils 20 GiB; in dieser Übersicht keine untergeordneten Partitionen/Mounts angezeigt. Das beweist weder Leere noch Freigabe zum Löschen. |
| SELinux | `getenforce`: `Enforcing`. |
| SSH/Firewall | `systemctl is-active sshd firewalld`: beide `active`. Keine SSH-Anmeldung von der Entwicklungsmaschine geprüft, keine Zugangsdaten oder Schlüssel eingerichtet. |
| Werkzeuge | `type podman restic go`: im aktuellen Benutzerpfad nicht gefunden. Node-Exporter-/PBS-/Paketbestand noch nicht geprüft. |

Die Befehle `free`, `lsblk`, `getenforce`, `nproc`, `type podman restic go`, `systemctl is-active sshd firewalld` und `ip address` wurden an der Konsole ausgeführt und ihre Ausgabe visuell gelesen. Zwei anfängliche Versionseingaben wurden durch noVNC nicht korrekt übertragen und ergaben nur Shell-/Dateifehler; aus ihnen wird kein Versionsnachweis abgeleitet. Keine Secrets wurden eingegeben oder exportiert.

## Grenzen und nächster Laufzeitplan

Die VM ist eine kleinere Funktions-/Integrationsumgebung. Sie ersetzt keine spätere Referenzhardwaremessung mit physischen HDDs, NICs, Stromaufnahme oder echten LACP-Switchpfaden. Rocky 10.2 weicht vom bisherigen ersten 10.1-Qualifikationsziel ab; 10.2 wird als konkrete Testkombination aufgenommen, ohne eine 10.1-Abnahme zu behaupten.

Vor Installations-/Speichertests: Paket-/Quell- und Rechteinventar, bestehende SSH-Nutzbarkeit, freie Dateisystemkapazität, Host-/Gastversionen, Gerätenachweise und eingegrenzte Testressourcen aufnehmen. Systemplatte und bestehende Daten sind zu erhalten. Wenn Speicheraufbau nötig wird, zunächst eindeutig selbst angelegte Testdateien/Loopgeräte mit begrenztem Platzbedarf vorsehen; physische/virtuelle Zusatzplatten erst nach geklärter Identität und konkreter destruktiver Testfreigabe verwenden.

Danach reproduzierbarer Bootstrap aus offiziellen Quellen: Podman, qualifizierter Node Exporter und benötigte Werkzeuge, systemd-/SELinux-konforme Konfiguration, zunächst lokale geschützte Metriktests. Externe Exporterfreigabe benötigt festgelegte Scraperadresse und Monitoringidentität. PBS-Container erst mit geprüftem Mount-/Rechte-/Konfigurationsplan starten. Produktive Daten, Backups oder bestehende Container werden dafür nicht als Testmaterial verwendet.

Stand der ersten Bestandsaufnahme: keine mTLS-, Exporter-, PBS-, Ressourcen-, Plattenausfall- oder Restoretests. Der folgende Abschnitt schreibt diesen Zustand anhand der tatsächlichen Einrichtung fort.

## Fortschreibung: SSH, Podman und Node Exporter

Der Nutzer hat die VM ausschließlich für die Entwicklung bereitgestellt und deren Einrichtung einschließlich SSH ausdrücklich autorisiert. Das eigene Konto `backupdev` ist per Ed25519-Key von der Entwicklungsquelle `192.168.1.129` erreichbar; Hostkey über VNC/SSH abgeglichen, Weiterleitungen ausgeschlossen. Es hat kein passwortloses sudo. Die einmalig vom Nutzer geöffnete Rootkonsole wurde für begrenzte Paket-/Diensteinrichtung verwendet.

Rocky 10.2 ist jetzt auch anhand `/etc/os-release` bestätigt. Podman 5.8.2, OpenSSL 3.5.0, tar und SELinux-Verwaltungswerkzeuge wurden aus offiziellen Rocky-Quellen mit aktiver GPG-Prüfung installiert. Rootless-Podman mit cgroup v2, overlay und SELinux ist geprüft. Node Exporter 1.12.1 läuft als separater Benutzer `urbackupos-node-exporter` mit eingeschränkten Rechten auf `192.168.1.173:9100`.

Der TLS-Serverkey wurde auf der VM erzeugt, nur seine öffentliche CSR extern signiert. mTLS mit separater Monitoring-CA und expliziter Clientprüfung ist aktiv. Die neue Firewallregel erlaubt ausschließlich `192.168.2.121/32` auf TCP 9100. Gültiger mTLS-Scrape, Abweisung ohne Clientzertifikat/mit falschem Zertifikatszweck und Klartextabweisung sind getestet; gemeldete Read-only-Mountzustände von `/` und `/home` stimmen mit dem Host überein. Erster beobachteter Prozess-RSS rund 23 MiB ist keine vollständige Last-/Leerlaufqualifikation.

Für den externen Prometheus 3.15.0 wurde auf ausdrücklichen Wunsch nur ein geschütztes Integrationspaket vorbereitet; seine bestehende Konfiguration wurde nicht verändert. Details und noch offene Nachweise stehen im [Bootstrap-Protokoll](../superpowers/plans/2026-10-25-m0b-bootstrap-progress.md). PBS, Speicherpool, Plattenfehlertoleranz, unabhängige Archivrestores und die vollständige Ressourcenabnahme bleiben offen. Alle Datenträger sind unverändert.

## Zugang und Widerruf

Auf dem Entwicklungs-Mac verwendet das separate Profil den eigenen Key, feste Hostidentität, ausschließlich Publickey-Authentifizierung und keine Weiterleitungen/TTY:

```sh
ssh -F "$HOME/.ssh/ur-backupos-dev/ssh_config" ur-backupos-dev id
```

Es ändert keine globale SSH-Konfiguration. `backupdev` ist ein unprivilegierter Laborbenutzer und kein Produktagent. Rootarbeiten erfolgen bei Bedarf über den vorhandenen Admin-/VNC-Weg mit dessen bestehendem Passwort; dieses wurde nicht gespeichert. Die Root-Sitzung ist nach dem Bootstrap geschlossen. Widerruf des Laborzugangs: seinen Eintrag in `/home/backupdev/.ssh/authorized_keys` als vorhandener Administrator entfernen bzw. das Laborkonto deaktivieren; bestehende Adminzugänge und Sicherungen dabei erhalten. Bei geänderter Entwicklungs-IP ist die bewusst feste Quellbeschränkung anzupassen, nicht die Hostprüfung abzuschalten.

Prometheus-Dateien einschließlich Clientkey liegen geschützt außerhalb des Repositorys. Der Serverkey wurde ausschließlich auf der VM erzeugt; seine temporäre Stagingkopie und der kurzlebige Testclientkey sind nach den Tests entfernt. Vor Zertifikatsablauf am 23. Januar 2027 ist manuelle Erneuerung nötig. Vollständige Rotation/Widerruf und Containerisolationsdetails werden im nächsten Laufzeitabschnitt qualifiziert; der Bootstrap ist keine Produktionsfreigabe.
