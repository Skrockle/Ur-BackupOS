# Agentenlauf auf der Labor-VM

6. Dezember 2026. Ein vollständiger Backup-Lauf des Agenten `agent-test-buildhost` (Quelle `test-buildhost`, Ziel `test-lokal`) lief auf der Labor-VM .173 mit dem Server aus `main` durch: Dispatch bot den Job an, der Agent holte den Grant, der Launcher schrieb zuerst das Manifest und dann die Daten, der Server schloss den Job selbst ab. Das Repository lag lokal; `restic check --read-data` ohne Fehler, Test-Restore bytegleich, der Ausschluss `cache/` wurde nicht gesichert.

## Befunde

1. **Profilaktivierung ist nicht gesperrt.** Die Aussagen "Profilaktivierung bleibt gesperrt" (Evidence-Vertrag vom 30. November) und "unter dem echten Dispatch-Owner kann kein Backup laufen" (Dispatch-Dokument vom 3. Dezember) sind überholt: Der Server startet mit `agent_dispatch` und `agent_completion` und schließt Jobs ab.
2. **Engine, Launcher und Repository müssen dem Prozessbenutzer gehören** (`privatefs.PrivateOwned`, Rechte 0500/0700). Eine root-eigene Engine unter `/usr/local/libexec` wird abgelehnt, die Startmeldung "provisioned agent completion verification unavailable" nennt den Grund nicht. Mit lokalem Repository müssen Server und Agent deshalb dieselbe Benutzerkennung haben (Laborkompromiss); ein Mehrrechner-Aufbau braucht REST oder S3.
3. **`manifest` muss in der `agent.json` `true` sein**, sonst verweigert der Server den Abschluss. Die Web-Vorlage setzt es seit diesem Stand. Die Agent-ID der Registry muss der Identität entsprechen.
4. **Es fehlt ein Provisionierungsweg** für Agent-Registry, Quellprofil, natives Repository (`native_repository_id`, Config-Prüfsumme) und das Einreihen eines Backup-Jobs. Der Lauf nutzte ein Wegwerfprogramm außerhalb des Repos; das Web hat keinen "Jetzt sichern"-Knopf.
5. **SELinux:** Ein systemd-Dienst konnte das Agent-Binary mit Label `var_lib_t` nicht starten. Für die Agent-Unit braucht das Binary ein ausführbares Label (`bin_t`).
