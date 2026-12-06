# Agent-Provisionierung auf einem Host

`urbackupos-server agent-provision` bereitet den Backup-Pfad eines Agenten auf einem Host vor. Es ersetzt das Wegwerfprogramm aus dem [Agentenlauf](2026-12-06-agent-lab-run.md). Der Server muss dabei gestoppt sein (exklusiver Zugriff auf den Zustand).

```
urbackupos-server agent-provision --dir <Zustand> --base <neues privates Verzeichnis> \
  --engine <gepinnte restic-Engine> --launcher <urbackupos-source-exec> \
  --source-root <zu sichernde Wurzel> --policy <Plan-ID> \
  --controller-url https://<Server>:9301 [--agent-id agent-<quelle>] [--exclude cache,tmp]
```

Der Plan muss existieren; Quelle und Repository ergeben sich aus ihm. Das Werkzeug legt unter `--base` an: Laufzeitverzeichnisse, Schlüssel für Server-Vault und Agent-Grants, den Vault samt neuem zufälligem Repository-Passwort (nur im Vault, nie ausgegeben), das native restic-Repository (Passwort über Descriptor 3), die Agent-Registry und das Quellprofil. Die Engine wird gegen den Pin geprüft, das neue Repository mit `check` verifiziert. Fehler nennen den Schritt (z. B. wenn der Zustand schon einen Vault enthält: dieser Befehl legt einen neuen Vault an und bedient nur Zustände ohne Vault). Ein vorhandenes `--base` wird nie überschrieben.

Ausgabe und `provision.json` (0600) enthalten keine Geheimnisse: Instanz, `native_repository_id`, `native_config_sha256`, Launcher-Digest sowie fertige Abschnitte `agent_dispatch`/`agent_completion` für die Serverkonfiguration und eine `agent.json` (Zertifikatspfade unter `agent-id/`).

Vorbedingungen aus dem Lauf: Engine, Launcher und Repository gehören dem Prozessbenutzer (Rechte ohne Gruppen-/Weltzugriff); Server und Agent brauchen auf einem Host dieselbe Benutzerkennung; `manifest` bleibt `true`.

## Restore-Ziel (Produkt-Restore)

Ohne Wiederherstellung taugt ein Backup nichts, deshalb legt `agent-provision` zusätzlich den Restore-Pfad an: ein Restore-Ziel-Verzeichnis (`--restore-root <vorhandenes privates Verzeichnis>`, Standard ein neues `restore-target` unter `--base`), die Zielregistry `restore-registry` (nur Metadaten, es wird nichts überschrieben), die Pfade für Laufzeit und Scratch des Restore-Owners (nur Namen, die Verzeichnisse legt `local-jobs-init` an) und in `provision.json` den Abschnitt `restore_config.local_jobs` mit einer `restore_only`-Bindung ([Entscheidung](../architecture/2026-12-03-agent-point-product-restore.md)). Dieser Abschnitt wird als `local_jobs` in die Serverkonfiguration übernommen; danach zeigen `/api/v1/restores/preview` und `/api/v1/restores` die Agentenpunkte, und jeder Restore landet in einer frischen exklusiven Box unterhalb des Restore-Ziels.

Die native Laufzeit des Restore-Owners entsteht nicht beim Serverstart (der Start öffnet sie nur). Nach dem Übernehmen von `restore_config.local_jobs` in die Serverkonfiguration und bei gestopptem Server legt

    urbackupos-server local-jobs-init --config <absolute-private-config.json>

Laufzeit- und Scratch-Verzeichnis genau einmal an (Manifest passend zur Konfiguration). Beide Verzeichnisse dürfen vorher nicht existieren; eine vorhandene Laufzeit wird nie verändert. Der Server startet danach mit `local_jobs`. Der Labor-Versuch auf der .173 scheiterte daran, dass `restore-runtime` leer und `restore-scratch` schon vorhanden waren.
