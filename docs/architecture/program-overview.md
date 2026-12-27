# Ur-BackupOS: Was läuft wo und wer entwickelt es?

![Architektur und tatsächlicher Entwicklungsstand](program-overview.svg)

Stand: 14. November 2026. Die Grafiken werden direkt gerendert. **Blau = unsere Entwicklung**, **Orange = externe Software**, **Grau = Geräte, Speicher oder Quellsysteme**. Der Text in jedem Kasten nennt den Stand. Durchgezogene Pfeile zeigen Nutzdatenwege, gestrichelte Pfeile Steuerung, Status oder Monitoring. Die erste Grafik zeigt die Zielarchitektur; vorhandene Programme sind in der zweiten Grafik getrennt dargestellt.

## Zielarchitektur der Backup-Appliance

```mermaid
flowchart TB
  subgraph USERS[Bedienung]
    BROWSER[Browser]
  end
  subgraph NAS[QNAP-NAS: QTS oder QuTS hero]
    QDATA[Freigaben und qualifizierte Snapshots]
    QAPP[Eigene QPKG-App: geplant<br/>Go-Agent und dünne Paketintegration]
    QR[restic: extern<br/>auf NAS geplant]
    QDATA --> QAPP --> QR
  end
  subgraph SOURCES[Weitere Quellsysteme]
    FILES[Linux / Windows / später macOS]
    UNRAID[Unraid: Dateien / VMs / Apps]
    AGENT[Unser Go-Agent und Helper: geplant<br/>Unraid mit eigenem dünnem Plugin]
    RESTIC[restic und native Quelltools: extern<br/>Produktintegration geplant]
    FILES --> AGENT
    UNRAID --> AGENT
    AGENT --> RESTIC
  end
  subgraph APPLIANCE[Ur-BackupOS-Appliance auf Rocky Linux]
    UI[Unser gemeinsames Web-UI: geplant<br/>Go-Templates, HTML und CSS]
    CTRL[Unser Controller und Jobdienst: geplant<br/>Zeitpläne, Rechte, Zustände, Retention]
    HELPER[Unser Host-Helper: geplant<br/>eng begrenzte privilegierte Aktionen]
    SQL[SQLite: externe Engine<br/>Metadaten und Onlinekopie implementiert]
    SERVER[restic über S3 (RustFS-EC:2-Set): extern<br/>Dateibackup-Integration geplant]
    COPY[Unsere Archivsteuerung: geplant<br/>native restic-Kopie]
    METRICS[Unser Go-Metrikbaustein: implementiert<br/>Anbindung an echte Jobs geplant]
    NODE[Node Exporter: extern<br/>im Rocky-Labor eingerichtet]
    STORE[Verschlüsselter Datenpool: geplant<br/>RustFS EC:2-Set über JBOD / LUKS2 / XFS: extern]
    UI -.-> CTRL
    CTRL -.-> SQL
    CTRL -.-> HELPER
    CTRL -.-> SERVER
    CTRL -.-> COPY
    CTRL -.-> METRICS
    HELPER -.-> STORE
    SERVER --> STORE
    SERVER --> COPY
  end
  subgraph TARGETS[Unabhängige Archivziele]
    USB[USB A und USB B<br/>eigene verschlüsselte Archive: geplant]
    S3[S3-Speicher: extern<br/>eigene verschlüsselte Archive: geplant]
  end
  subgraph MON[Außerhalb der Appliance]
    PROM[Prometheus / optional Grafana: extern<br/>echte Gesamtintegration offen]
  end
  BROWSER -. HTTPS .-> UI
  CTRL -. Aufträge und Status über mTLS .-> AGENT
  CTRL -. Aufträge und Status über mTLS .-> QAPP
  RESTIC -->|verschlüsselte Backupdaten über TLS| SERVER
  QR -->|verschlüsselte Backupdaten über TLS| SERVER
  COPY --> USB
  COPY --> S3
  PROM -. mTLS-Scrape .-> NODE
  PROM -. mTLS-Scrape geplant .-> METRICS
  classDef own fill:#dbeafe,stroke:#1d4ed8,color:#111827
  classDef external fill:#ffedd5,stroke:#c2410c,color:#111827
  classDef resource fill:#f3f4f6,stroke:#6b7280,color:#111827
  class QAPP,AGENT,UI,CTRL,HELPER,COPY,METRICS own
  class QR,RESTIC,SQL,SERVER,NODE,PROM external
  class BROWSER,QDATA,FILES,UNRAID,STORE,USB,S3 resource
```

Der Controller steuert; Nutzdaten laufen durch die nativen Backupwerkzeuge. Eigene Go-Adapter verbinden deren Ergebnisse mit unseren gemeinsamen Jobs und der Oberfläche. restic übernimmt Backupformat, Verschlüsselung, Deduplizierung und Kompression. Die Fähigkeiten werden je Backend geprüft; wir schreiben diese Engines nicht neu. Proxmox ist aus v1 entfernt und folgt später ausschließlich als Clientteil. Ein PBS-Server gehört nicht zur Appliance.

Restore ist der Rückweg vom Repository oder einem eigenständigen Archiv in ein **neues isoliertes Ziel**. Unsere geplante Restoresteuerung wählt Punkt, Ziel und Rechte; die native Engine liest und prüft die Daten. Original-NAS oder ursprüngliche Appliance dürfen für die Archivrettung nicht zwingend erforderlich sein. Die Grafik stellt diesen Pfad zur Lesbarkeit nicht als zusätzliche rückwärts laufende Pfeile dar.

## Bereits vorhandene eigene Programme und Bibliotheken

Zusätzlich ist `urbackupos-witness` als eigener nativer Go-Auditdienst implementiert: [Datenfluss, unabhängige Hostgrenze und Entwicklungsnachweise](../development/2026-10-27-audit-witness.md). SQLite/TLS bleiben Fremdengine bzw. Standardbibliothek. Der Dienst gehört außerhalb der Appliance-Backupgrenze; auf derselben VM sind nur isolierte Entwicklungstests nachgewiesen. Kein automatisches Deployment oder Backendfreigabe.


```mermaid
flowchart LR
  SRC[Gemeinsames Go-Modul<br/>Ur-BackupOS-Quellcode]
  CHECK[urbackupos-check<br/>implementiert: lokale Modellprüfung]
  MODEL[Eigene Modelle: implementiert<br/>Clientqualifikation, Speicherplanung,<br/>Archivabhängigkeiten, striktes JSON]
  RELEASE[urbackupos-release<br/>implementiert: Entwicklungskanal signieren]
  SYSRELEASE[urbackupos-sysrelease<br/>implementiert: Updatepaket der Appliance packen und signieren]
  SYSUPDATE[urbackupos-sysupdate<br/>implementiert: Root-Helfer für Updates über zwei Slots]
  CI[GitHub Actions: extern<br/>unsere Workflows implementiert]
  GH[GitHub Releases: extern<br/>signiertes Entwicklungsrelease]
  UPDATE[urbackupos-update<br/>implementiert: verifizieren,<br/>aktivieren und lokal zurückfallen]
  TUF[go-tuf / Sigstore: externe Bibliotheken<br/>kryptografische Updateprüfung]
  INST[Installierter Entwicklungssatz<br/>check und update]
  SV[urbackupos-server<br/>mTLS-Status und Monitoringgrundlage]
  MON[Eigener Monitoringbaustein<br/>implementiert: interner Handler,<br/>bisher synthetische Zustände]
  PC[Prometheus-Go-Client<br/>externe Bibliothek]
  SRC --> CHECK
  CHECK --> MODEL
  SRC --> RELEASE
  SRC --> UPDATE
  SRC --> MON
  SRC --> SV
  SV --> MON
  CI -. ruft Publisher auf .-> RELEASE
  RELEASE --> GH
  GH --> UPDATE
  TUF -. Bibliothek .-> RELEASE
  TUF -. Bibliothek .-> UPDATE
  UPDATE --> INST
  PC -. Bibliothek .-> MON
  classDef own fill:#dbeafe,stroke:#1d4ed8,color:#111827
  classDef external fill:#ffedd5,stroke:#c2410c,color:#111827
  classDef resource fill:#f3f4f6,stroke:#6b7280,color:#111827
  class SRC,CHECK,MODEL,RELEASE,UPDATE,MON,SV own
  class CI,GH,TUF,PC external
  class INST resource
```

Der Entwicklungs-Updater verteilt derzeit nur `urbackupos-check` und `urbackupos-update`. `urbackupos-server` ist als separater lokaler Build implementiert und integriert mTLS-Status sowie den read-only Metrikhandler; es gibt noch keine Job-/Backupausführung. Der Updatekanal installiert noch keine Appliance, QNAP-App oder Backupdienste. Der Publisher ist ein eigenes Build-/Releasewerkzeug und gehört nicht zum installierten Entwicklungssatz. Linux-/macOS-Aktivierung ist implementiert; der dokumentierte echte GitHub-Aktivierungsnachweis stammt von macOS. Der echte Rocky-Update-Timer ist laut Projektprotokoll noch nicht aktiviert.

## Zuordnung und tatsächlicher Stand

| Baustein | Von uns | Von extern | Stand |
| --- | --- | --- | --- |
| Servergrundlage | mTLS-Status-API, getrennte Scraperidentität, begrenzter Listener/Shutdown | Go TLS/HTTP; vorhandener Monitoringkern | Implementiert; read-only, Loopback, noch keine Backupbereitschaft. |
| Zustand | Eigene Schema-/Referenz-/Lock-/Backupintegration | SQLite über modernc.org/sqlite | AP01+AP02: Persistenz, Onlinekopie, Claims/Leases/Ressourcenlocks und begrenzter Runner implementiert (Schema 17); echte Backends folgen. |
| Oberfläche und Steuerung | Go-UI, Controller, Jobs, Rollen, Adapter | Go-Standardbibliothek, SQLite | Implementiert und begrenzt nachgewiesen (Backup-Workspace, Jobpools, Registrierung, Restoreentwürfe); Agent-/Backend-/Restoreanbindung offen. |
| Dateiquellen und QNAP | Gemeinsamer Go-Agent, Plattformhelper, QPKG-/Pluginintegration | restic; native Snapshot-/Dateisystemfunktionen | Agentendpunkte implementiert (mTLS); durchgängiger Agentenlauf und reale Backups offen. QNAP als verbindlicher Quelltyp aufgenommen. |
| Proxmox | Ausschließlich späterer Clientteil | Gegenstelle/Schnittstelle später festzulegen | Außerhalb von v1; keine PBS-Serverkomponenten. |
| Backup und Archiv | Auswahl, Rechte, Aufträge, Retentionkoordination | restic über S3 (RustFS-EC:2-Set, Entscheidung 14.11.2026) | Labor: Backup-/Restore-/Append-only-Nachweise belegt; Produktintegration und echte Backups offen. |
| Speicher | Planung, sichere Operationsvorschau und später Helper | Rocky, RustFS EC:2, LUKS2, XFS | RAID6-Kapazitätsmodell implementiert (historisch); EC:2-Set mit Kaltstart-/Heal-/Stromausfallnachweisen am 14.11.2026 belegt; produktiver Adapter folgt. |
| Datenbank-/VM-Konsistenz | Gemeinsame Adapter und Ablaufsteuerung | PostgreSQL-/MariaDB-/MySQL-Werkzeuge, libvirt, Betriebssystemfunktionen | PITR-Labornachweis (PostgreSQL, Schema 17) belegt; produktive Job-Integration und MariaDB/MySQL offen. |
| Monitoring | Go-Snapshotvertrag, Validierung, Metrikhandler, Laborkonfiguration | Prometheus-Go-Client, Node Exporter, Prometheus, optional Grafana | Interner Handler implementiert; Exporterbootstrap dokumentiert; Produktintegration offen. |
| Entwicklungsupdates | Checker, Publisher, Updater, gemeinsame Verifikation/Aktivierung und CI-Konfiguration | GitHub Actions/Releases (bis 3.12.2026 Gitea), go-tuf, Sigstore | Implementiert und begrenzt nachgewiesen; kein produktives Applianceupdate. |

**Lesereihenfolge:** [README](../../README.md) → [Roadmap](../superpowers/plans/2026-10-25-implementation-roadmap.md) → [Anforderungen](../requirements/software-requirements.md). Der [QNAP-Teilplan](../superpowers/plans/2026-10-26-qnap-source-qualification.md) beschreibt die neue App; die [Updateanleitung](../development/2026-10-25-development-updates.md) dokumentiert den bestehenden Kanal.

Nachweis dieser Übersicht: gegen `cmd/`, `internal/`, `Makefile`, Update-Komponentenvertrag, Roadmap und vorhandene Betriebsprotokolle abgeglichen. Implementiert bedeutet vorhandener Code mit dokumentierten Prüfungen; eine qualifizierte Backup-Appliance ergibt sich daraus noch nicht.
