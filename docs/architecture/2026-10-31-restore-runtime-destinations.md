# Private Restoreziele im dauerhaften Runtimebinding

31. Oktober 2026, #17/#14/#15. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-006/008/011/012/016/020/021. Vorläufige Entwicklungsentscheidung von Codex, unabhängige Sicherheits-/Betriebsfreigabe offen.

## Ziel, Alternativen und Entscheidung

Der nächste Ergebnis-/Recoveryowner muss historische Zieljournale gegen ausdrücklich konfigurierte private Ziele prüfen können. Bisher werden opake Bindings erst pro Aufruf übergeben. Pfade aus Journaldaten zu übernehmen oder jedes beliebige gültige private Profil zu akzeptieren würde die unveränderliche Runtimeautorität umgehen. Ein zweiter Registry-/Restorecontroller würde gemeinsame Owner duplizieren.

Gewählt: `Config.RestoreDestinations` enthält höchstens 32 vom vorhandenen `restorebinding.Registry` erzeugte opake Bindings. Bei `RestoreTargets=true` sind SourceProcess und mindestens ein gültiges Ziel zwingend. Bei deaktivierten Targets wird eine Zielliste verweigert. Der bestehende Runtimebeleg pinnt die deterministisch sortierten IDs, Scopes und Fingerprints. Der Fingerprint bindet bereits den privaten Rootpfad und seine gespeicherte Identität. Keine Rootpfade aus Requests/Journaldaten, kein neuer Secretowner und kein neues Backupformat.

## Schutzprüfung und Integration

Vor Initialisierung/Wiederöffnung werden Bindings vollständig geprüft: eindeutiges Paar Ziel/Policy, passender Source-/Repositoryscope einer konfigurierten Policy, aktuell gültiger privater Elternroot, keine Alias-/überlappenden Ziele und keine Überlappung mit tatsächlichen Store-/Runtime-/Vault-/Source-/Repository-/Profil-/Helper-/Scratchpfaden. Derselbe Zielroot darf wie im vorhandenen Registryvertrag mehreren Policies unter derselben Ziel-ID dienen. Eine Ziel-ID darf nicht verschiedene Roots bezeichnen; derselbe Root darf nicht unter anderen IDs erscheinen.

Der Adapter kopiert die opaken Werte und verwendet sie für spätere Admission. Übergebene Bindings müssen exakt einem gepinnten Paar/Fingerprint entsprechen; gültige fremde private Profile sind keine Runtimeautorität. Caller-Slicemutation nach Open verändert den Owner nicht. Tatsächliche Rootprüfung bleibt bei jeder Verwendung erforderlich. Device/Inode ist weiterhin kein Mount-/Volume-/Inodereuse-Nachweis.

Schutzgüter sind Originalkopien, Zielgrenzen und Controller-/Vaultzustand. Zu berücksichtigen sind manipulierte Aufrufwerte, veraltete Runtimebelege, gültige aber nicht konfigurierte Profile, Pfad-/Roottausch und Fehler vor vollständiger Initialisierung. Es entstehen keine zusätzlichen Rechte oder Secretübergaben: Neue Bindings werden ausschließlich über den vorhandenen privaten Profilowner erzeugt, Zielmutationen ausschließlich nach aktueller Claim-/Point-/Vaultadmission. Fremde Backupinhalte können weder diese Konfiguration minten noch Ziele festlegen. Fehler behalten vorhandene Profile/Journale und Kopien. Appliance-Root bleibt außerhalb des Schutzversprechens; Mount-/Volumealias, ACL/Fremdowner und physische Dauerhaftigkeit brauchen gesonderte Qualifikation. USB/S3-, Netzwerk-, Update- und Schlüsselrettungsverfahren werden hier nicht verändert oder freigegeben.

## Ausführung und Nachweise

Gemeinsame Config-/Manifestprüfung erweitern; vorhandene Prepare-/Inspektionsadmission an den privaten Zielowner binden. Native Testfixtures provisionieren Ziele ausdrücklich vor Runtimeinitialisierung. Negativtests zuerst: fehlende/unerlaubte/fremde/duplizierte/überlappende/ausgetauschte Ziele sowie Manifeständerung müssen ohne Target-/Secretstart scheitern. Echte vorhandene Runnerbackup-/Sourceverlust-/Restore-/Target-Recoveryfälle mit gepinnter Liste ausführen; Go/Vet/Race/Crossbuilds getrennt bewerten.

## Wiederanlauf, Rückfall und Grenzen

Ein älterer opt-in Entwicklungsruntime ohne Zielpins wird nicht still hochgestuft: `Open` vergleicht die vollständigen Manifestbytes und verweigert abweichende Konfiguration. Kein Umschreiben, Reprovisionieren oder Löschen historischer Targets. Standardruntimes ohne Targets behalten ihre bestehenden Manifestbytes. Alle historischen Targetpräfixe sperren weiterhin die globale Recoverybarriere, bis der vollständige Ergebnis-/Recoveryowner angeschlossen ist. Diese Änderung allein erteilt weder Restoreabschluss noch Runner-/öffentliche UI-/APIfreigabe.

Tests ausschließlich mit frischen privaten synthetischen Ressourcen auf Rocky10; keine Produktion, Hostgeräte, Cloud-, Power- oder Kostenänderung. Labor-VM 192.168.1.173 und übrige v1-Gates bleiben offen.
