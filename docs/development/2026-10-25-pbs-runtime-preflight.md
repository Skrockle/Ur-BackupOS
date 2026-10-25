# PBS-/systemd-Laufzeitvorprüfung

Stand: 25. Oktober 2026. [Plan](../superpowers/plans/2026-10-25-pbs-runtime-preflight.md), A12 und SEC-006/020/021. Nur Weg zur isolierten Machbarkeitsprüfung, keine PBS-/Produktionsfreigabe.

## Ausgangslage und tatsächlich ausgeführte Prüfung

`ur-backupos-dev`, Rocky 10.2, Podman 5.8.2, rootless `backupdev`, cgroup v2 mit systemd-Manager, SELinux und Seccomp aktiv. SELinux-Boolean `container_manage_cgroup=off`. /home hat rund 18 GiB frei, VM rund 7,5 GiB RAM. Keine Hostdatenträger oder fremden Container verändert.

Offizielles `docker.io/library/debian:13-slim` geladen und **vor Ausführung** auf Digest `sha256:4876fdea29cac1a33a3195f1eb1952feb1fca7dd6dd00be3e2f1879cf20d34d2` fixiert. Content/Image-ID: `133aec7ab1411181567fef7fc3f4512123e1f9660090b49851de4b698b4ff772`. Das ist ein über TLS aus dem offiziellen Library-Repository bezogener Laborpin, kein unabhängig signaturqualifiziertes Produktimage.

Eigenen temporären rootless Paketprobecontainer ohne Hostmounts mit NoNewPrivileges und Limits gestartet, nach Abschluss automatisch entfernt. Tatsächlich im Container gelesen:

| Controllerdatei | Wert | Bedeutung |
| --- | --- | --- |
| `memory.max` | `536870912` | 512 MiB |
| `cpu.max` | `100000 100000` | ein CPU-Kern |
| `pids.max` | `256` | maximal 256 Prozesse/Threads |

Native Debian-APT-Signaturprüfung beim Metadatenabruf aktiv. Ermittelt: `systemd` und `systemd-sysv` **257.13-1~deb13u1**, `ca-certificates` **20250419+deb13u1**. Diese Pakete werden im [Labor-Containerfile](../../deploy/pbs/lab/Containerfile.systemd) festgelegt; gesamte tatsächlich installierte Paketliste wird zusätzlich im Probeimage erfasst. Keine Aussage, dass transitive Paketversionen bereits vollständig snapshot-reproduzierbar sind.

## Sicherheitsgrenzen des folgenden Versuchs

Keine Ports, keine Host-/Daten-/Socketmounts, kein Hostnetz/PIDnamespace, read-only Root und begrenzte Runtime-tmpfs. Ausschließlich rootless Standardcapabilities, keine zusätzliche Capability, kein `--privileged`, keine SELinux-/Seccomp-Abschaltung und keine globale Booleanänderung. Systemd-Stop mit dessen nativem Signal; Boot-/Shutdownzustand ist eigens zu prüfen.

Der Containerfile enthält eine ausdrücklich synthetische feste Machine-ID, um keine zusätzliche First-Boot-Schreibanforderung unter /etc zu testen. Dieses Bild ist nur eine wegwerfbare PID1-Probe und darf nicht als PBS- oder Produktimage übernommen werden.

## Tatsächlicher Boot-/Shutdown- und Schutztest

Rootless Probeimage erfolgreich gebaut: `2d973cd9f61518187e36b57efdfa2c769ca13b7910c016faa4fbb9826e276d7a`. Nur signaturgeprüfte native Debianpakete, keine PBS-Pakete oder Fremdpatches. Image enthält `/usr/share/urbackupos-lab-packages.txt` mit den tatsächlichen installierten Versionen; die [gesicherte öffentliche Paketliste](../../deploy/pbs/lab/systemd-packages.txt) enthält 84 Pakete und wurde aus genau diesem Image mit netzlosem, read-only, capabilityfreiem Cat-Container abgerufen.

Erster Detached-Start war als Dauerdienstnachweis ungeeignet: SSH endete, der Benutzer hatte `Linger=no`, der Container beendete sich etwa zehn Sekunden nach Start mit Exitcode 0. Bei Folgeverbindungen erschienen Podman-Lock-Refreshwarnungen für die eigenen noch verzeichneten Container. Kein falscher Boot-/SELinuxfehler daraus abgeleitet und keine globale Enginebereinigung ausgeführt.

Kontrollversuch vollständig innerhalb einer Verbindung, anschließend eigenständige Sicherheitsprobe: `systemctl is-system-running --wait` liefert jeweils **running**, `systemctl --failed` meldet **0** fehlgeschlagene Units. Nativer Stop mit SIGRTMIN+3 führt innerhalb der Zehn-Sekunden-Frist zu **exited / 0**, kein OOM. Im zweiten Versuch wurde zusätzlich geprüft:

| Schutz/Nachweis | Tatsächlich beobachtet |
| --- | --- |
| Rootdateisystem | Schreibversuch auf `/urbackupos-readonly-probe` scheitert mit `Read-only file system`. |
| Runtime-tmpfs | Schreiben in eigenen `/tmp`-Testpfad möglich. |
| NoNewPrivileges | PID1 meldet `NoNewPrivs: 1`. |
| Seccomp | PID1 meldet `Seccomp: 2`. |
| Privilegierung | Containerinspect: `Privileged=false`, `ReadonlyRootfs=true`. |
| Usernamespace | Container-UID 0 auf Host-UID 1001 gemappt; übrige IDs auf delegierten Subuidbereich. Keine Host-root-Zuordnung. |
| Namespacewerte | Eigene User-/PID-/Netznamespace-IDs erfasst; keine Hostnamespace-Option verwendet. Ein separater tatsächlicher Vergleich sämtlicher Namespace-IDs ist noch nicht behauptet. |
| SELinux | Host weiterhin `Enforcing`, Containerlabel `container_init_t` mit eigener MCS-Kategorie. Keine globale Booleanänderung; `container_manage_cgroup` bleibt aus. |
| cgroup-Limits | Im laufenden systemd-Container erneut 512 MiB, ein CPU-Kern und 256 Prozesse bestätigt. |
| Speichersample | `memory.current=14688256` Byte in der kleinen PID1-Probe. Einzelmessung, kein PBS-/Leerlaufbudgetnachweis. |

Alle drei eigenen Boot-/Sicherheitsprobecontainer nach Stop gezielt entfernt. Keine fremden Container, Hostdatenträger oder Sicherheitspolicies verändert. Lokales Probeimage bleibt zur Reproduktion erhalten, nicht veröffentlicht.

## Nachgewiesene Sitzungsunabhängigkeit

Aktueller Nachweis: **Linger=yes** und erfolgreicher getrennt geprüfter Betrieb nach Ende der startenden SSH-Sitzung. Marker `/var/lib/systemd/linger/backupdev` vorhanden. Keine allgemeine sudo-Freigabe, kein Root-SSH und keine Passwortübernahme.

Historischer Ausgangsfehler: Zunächst war `Linger=no`; der Versuch als `backupdev` scheiterte mit **Access denied**. Die erste Nutzeraktion nannte `backupdev` nicht ausdrücklich als Ziel und aktivierte die benötigte Einstellung daher nicht. Den vollständigen gezielten Befehl über die freigegebene Chrome-noVNC-Konsole vorbereitet; der Nutzer gab ausschließlich das sudo-Passwort dort ein. Anschließend Einstellung und Marker tatsächlich per SSH bestätigt.

Eigener neuer systemd-Probecontainer am 25. Oktober um 17:46:42 UTC gestartet; nach Ende dieser SSH-Verbindung um 17:47:14 UTC in einer getrennten Verbindung weiterhin **running**, unveränderter Startzeitpunkt, systemd **running** und **0** fehlgeschlagene Units. Die sofortige erste `systemctl`-Abfrage traf zunächst noch vor der Busbereitschaft ein; das war ein Readinessrennen, kein anhaltender Bootfehler. Nach erfolgreicher Nachprüfung nativer Stop mit Exitcode 0, kein OOM; nur diesen eigenen Container entfernt. SELinux bleibt Enforcing. Damit ist der sitzungsunabhängige PID1-Vorlauf nachgewiesen; weiterhin keine PBS-/Restore-/Leerlaufbudgetfreigabe.

## Quellen und offene Nachweise

Podmans [offizielle systemd-Option](https://docs.podman.io/en/latest/markdown/podman-run.1.html) dokumentiert eigene Runtime-tmpfs und schreibbare cgroup-v2-Einbindung. Die Dokumentation nennt außerdem SELinux-cgroup-Zugriff als Voraussetzung; daraus folgt hier **keine** Autorisierung für eine globale Policyänderung. Ein gezielter Fehlernachweis kommt zuerst.

Proxmox unterstützt die [Installation seiner nativen Serverpakete auf Debian](https://pbs.proxmox.com/docs/installation.html); die hier vorgesehene Rocky-Containerintegration ist unsere unqualifizierte Integrationsvariante. Das offizielle No-Subscription-Repository ist für Tests verfügbar und wird von Upstream nicht als Produktionsrepository empfohlen. PBS-Paketbau, signaturqualifizierte komplette Images, Datastore-/Mount-/Flushverhalten, API, Neustart/Restore und Leerlaufbudget sind noch nicht geprüft.

## Abschlussreview und nächste Schritte

Unabhängiger statischer Review: keine kritischen/wichtigen Befunde an Containerfile, Paketliste und begrenztem Versuchsaufbau. Tatsächliche VM-Tests wurden vom Ausführenden durchgeführt; der Reviewer hat sie nicht selbst wiederholt. Ruling: Den Hinweis auf widersprüchlichen aktuellen Linger-Status als wichtig behandelt, weil sonst nachfolgende Agenten unnötige Root-/Zugangsänderungen wiederholen könnten. Alte Blockeraussage als historisch gekennzeichnet und erfolgreiche Nachprüfung in denselben Abschnitt übernommen; Textprüfung RED→GREEN. Kosten einer falschen Einordnung: nur geänderte Darstellung, keine geänderte Laufzeit oder Berechtigung.

Minor (deferred): vollständige bereinigte Start-/Inspektionskommandos zusätzlich versionieren; die bisherigen Ausführungsnachweise enthalten Optionen und Ergebnisse, noch keine eigenständige wiederverwendbare Testausführung. Das gehört in den folgenden Labor-/Paketierungsvertrag.

Beim anschließenden Metadatenvorlauf trat ein neues unabhängiges Zugangsproblem auf: SSH von 192.168.1.129 nach 192.168.1.173:22 meldet `No route to host`. VM-Konsole bestätigt weiterhin aktive IP 192.168.1.173 und Listener 0.0.0.0:22/[::]:22. Mac-Route, Quelladresse und ARP stimmen. Die anschließend autorisierte Root-Diagnose bestätigt eine aktive SSH-Freigabe in firewalld/nftables; ein auf Quell-IP und TCP/22 begrenzter 30-Sekunden-Mitschnitt sieht während des fehlgeschlagenen Werkzeugzugriffs **keine Pakete**. Auch andere LAN-Ziele scheitern im Werkzeugprozess, während Chrome die VM-Konsole erreicht. Der Nutzer bestätigt aktivierte macOS-LAN-Freigabe; eine konkrete macOS-Ursache ist damit noch nicht nachgewiesen. Keine Firewallregel geändert, kein Schutz abgeschaltet. Fortsetzung über die freigegebene Chrome-Konsole. Der bereits bestandene Sitzungsnachweis wird dadurch nicht als ungeschehen oder als weiterhin funktionierender SSH-Zugang umgedeutet. Serverimagebau noch nicht ausgeführt.
