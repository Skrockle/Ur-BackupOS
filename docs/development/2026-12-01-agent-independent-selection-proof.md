# AP05: Nativer Soll/Ist-Abgleich fuer Agentenpunkte

1. Dezember 2026, Hermes, Gitea #8. Umsetzung des [Teilvertrags](../architecture/2026-12-01-agent-independent-selection-proof.md).

- RED auf `ur-backupos-dev`: Ein echter gepinnter restic-Punkt mit passender Ausfuehrungsidentitaet und dauerhaftem `ended` wurde vom alten Kandidatenpfad aufgenommen. Eine separate native Wiederherstellung bestaetigte, dass eine vorab erwartete Datei fehlte. Ein Sollabgleich war nicht vorhanden. Log: `/home/admin/ap05-selection-red.CEiZlnBR/native.log`.
- GREEN auf derselben VM, unprivilegiert als UID 1000 und mit hashgeprueftem Testbinary/RustFS-unabhaengigem lokalem restic-Pfad: `TestNativeAgentCompletionVerifiesSnapshotAndResolvesJob` (15,40 s) bestaetigte den exakten nativen Inhalt, verweigerte einen Fremdclaim, Abbruch und abweichende Dateidaten gleicher Laenge. `TestNativeAgentCompletionRejectsIncompleteSelection` (9,09 s) verweigerte den nativen Teilsnapshot trotz `ended`; der Job blieb `running` ohne Punktreferenz. Log: `/home/admin/ap05-selection-green.QyJUwEYy/native.log`; der bestehende AP03-Dienst blieb aktiv.
- Lokale Go-Gesamtsuite, Build, Vet, Formatpruefung und Dokuaudit bestanden. Die Validierungsprobe deckt nicht kanonische Pfade, doppelte Eintraege, falsche Typen, fehlende Eltern und harte Groessenlimits ab.

Das Soll stammt in diesen Proben aus der synthetischen Testvorgabe, nicht vom Agenten oder Backupartefakt. Der Abgleich ist eine schreibfreie Beobachtung, keine dauerhafte Abschlussquittung. In Produktion fehlen noch die unabhaengige Quellsicht/Sollprovenienz, ein dem Controller zurechenbarer Prozessendbeleg, die dauerhafte atomare Commit-/Recoveryintegration und der Produkt-Restore. Die automatische Profilaktivierung bleibt gesperrt.
