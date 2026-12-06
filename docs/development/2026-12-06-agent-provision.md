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
