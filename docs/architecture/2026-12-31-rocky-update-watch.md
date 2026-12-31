# Tägliche Suche nach neuen Rocky-Paketen

31. Dezember 2026. Issues #33, #54, #72; SEC-018. Status: vorläufig entschieden, gilt mit dem Merge. Baut auf dem [kleineren Paketsatz](2026-12-31-image-package-set.md) auf.

## Warum

Das Image enthält einen festgelegten Satz Rocky-Pakete. Bisher bemerkte niemand von selbst, wenn Rocky eine Lücke darin schließt. Die Suche schlägt neue Stände vor und testet sie. Ob und wann daraus eine Version für Geräte wird, entscheidet weiter ein Mensch.

## Ablauf

`.github/workflows/rocky-update-watch.yml` läuft täglich um 01:23 UTC und von Hand, nur auf `main`:

1. **Vergleichen.** `scripts/rocky_update_watch.py` löst den Satz aus `packages.txt` und `packages-omit.txt` gegen das aktuelle Rocky-Verzeichnis neu auf und vergleicht ihn mit der Lockdatei. Schwere und CVE-Nummern kommen aus dem ebenfalls signierten `updateinfo`. Ist alles aktuell, endet der Lauf hier.
2. **Prüfen.** Neue Pakete werden geladen, gegen das signierte Verzeichnis geprüft und zusätzlich einzeln auf ihre Rocky-Signatur, in einem Container ohne Netz.
3. **Doppelte vermeiden.** Steht derselbe Stand schon auf dem Branch und gab es dazu einen Pull Request, auch einen geschlossenen, endet der Lauf.
4. **Hochladen.** Fehlende Pakete kommen unverändert in das Release `rocky-packages`, sonst findet sie der Bau nicht.
5. **Bauen und starten.** `scripts/image/candidate-test.sh` holt die Bauteile wie ein Freigabebau, baut das Image im Container und startet es zweimal in einer VM, ohne und mit Secure Boot.
6. **Vorschlagen.** `scripts/rocky_update_propose.py` schiebt einen Commit auf `automation/rocky-packages` und öffnet oder erneuert den einen Pull Request. Der Titel nennt die höchste Schwere, „KRITISCH“ steht vorn. Ist der Test gescheitert, kommt der Pull Request trotzdem, als Entwurf mit „Test fehlgeschlagen“ und dem Schritt, und der Lauf wird rot.

Der Lauf führt nie zusammen, setzt keinen Versions-Tag und unterschreibt nichts. Liegt auf dem Branch ein Commit von jemand anderem, bricht er ab und lässt ihn stehen.

Von Hand gibt es zwei Schalter: `dry_run` vergleicht und prüft nur Signaturen, ohne hochzuladen, zu bauen oder etwas vorzuschlagen. `again` baut und testet auch einen schon vorgeschlagenen Stand noch einmal.

## Neue Rocky-Unterversion

Die Unterversion steht nur in `deploy/appliance/rocky.json`. Die Lockdatei heißt deshalb jetzt `bundle-lock-rocky.json`, ohne Nummer. Gibt es die nächste Unterversion (10.4), löst die Suche den Satz dort auf und nennt den Wechsel im Titel. Der Text weist auf den fest eingetragenen Digest des Baucontainers in `container-build.sh` hin; den ändert ein Mensch.

Der Vergleich nutzt die feste Adresse der Unterversion statt „10“. So kann ein Wechsel nie unbemerkt als kleines Update durchgehen.

## Fehler in der Versionsauswahl

Beim Bau der Suche fiel auf: Die bisherige Auswahl hielt `56.el10_3.rocky` für neuer als `56.el10_3.1.rocky`. Dadurch fehlt im heutigen Satz ein **wichtiges GRUB-Update** vom 23. Dezember (RLSA-2026:119878, CVE-2026-136524, CVE-2026-136678, CVE-2026-138620). Die Auswahl vergleicht jetzt nach den Regeln von RPM, mit Epoch, `~` und `^`; 441 Paare stimmen mit dem echten `rpm` überein. Der erste Lauf schlägt das Update vor.

GRUB liegt zweimal vor: Werkzeuge im Slot, der Startlader auf der EFI-Partition. Ein Update schreibt den Slot. Den Startlader erneuert danach der Helfer, siehe [shim und GRUB erneuern](2026-12-31-efi-loader-update.md).

## Boottest

`scripts/image/boot-test.sh <image.raw> <ergebnisverzeichnis> [std|secureboot]` lässt sich auch von Hand aufrufen. qemu und OVMF kommen mit geprüfter Rocky-Signatur in denselben festgelegten Container wie der Bau; auf dem Runner wird nichts installiert. Gesund heißt: alle Bootmarken, SELinux erzwingend, Firewall aktiv, Server aktiv, keine fehlgeschlagene Unit, keine unbekannte SELinux-Ablehnung, und die Ersteinrichtung antwortet auf Port 9301. Bekannt und erlaubt ist nur die eine Ablehnung für `systemd-tmpfile`.

Ist `/dev/kvm` da, nutzt der Test es, sonst rechnet qemu selbst.

Gemessen auf dem Laborhost mit 2 virtuellen Prozessoren, samt Einrichten von qemu, während andere VMs liefen: **73 s mit KVM, 135 s ohne**. Auf dem Runner fehlt dem Benutzer die Gruppe `kvm`; der Container bekommt `/dev/kvm` trotzdem über Docker. Die Zeitgrenze ist 5 Minuten mit und 25 Minuten ohne KVM.

## Sicherheitsbewertung

1. **Schutzgüter:** Integrität des Images, der Branch `main`, der Signaturschlüssel. Backupdaten sind nicht berührt.
2. **Vertrauensgrenzen:** Rocky-Spiegel und das eigene Release gelten als nicht vertrauenswürdig. Es zählen der gepinnte Rocky-Schlüssel und die SHA-256 aus dem Commit.
3. **Angreifer und Fehler:** Falsche Signatur, falsche Prüfsumme oder ein unvollständiges Verzeichnis brechen den Lauf ab, bevor etwas hochgeladen wird. Ein Spiegel könnte einen alten, echten Stand liefern; dann zeigt der Vorschlag niedrigere Versionen, und ältere Versionen als in der Lockdatei lehnt die Suche ab.
4. **Rechte und Secrets:** Das Job-Token darf Branches und Releases schreiben. Den Pull Request legt `AUTOMATION_TOKEN` an. Beide kommen nur in die Schritte, die sie brauchen, nie in einen Container. Der Signaturschlüssel ist in diesem Workflow nicht vorhanden.
5. **Datenerhalt:** Pakete im Release überschreibt und löscht der Lauf nie. Fremde Commits bleiben.
6. **Verworfen:** Automatisch zusammenführen oder veröffentlichen; `dnf` auf den Geräten (kein sauberer Rückfall).
7. **Restrisiko:** Wer den Runner kontrolliert, kontrolliert auch den Vorschlag. Deshalb bleibt die Freigabe bei einem Menschen. Das Hochladen geschieht vor dem Merge; es sind unveränderte, öffentlich verfügbare Rocky-Pakete.

## Nachweis

Auf dem Laborhost, mit einem nachgestellten Release und einem nachgestellten Gitea:

- **Ganzer Ablauf mit dem echten GRUB-Update:** gefunden, Signaturen aller 171 Pakete bestätigt, Commit angelegt, Bauteile geholt, Image im Container gebaut, ohne und mit Secure Boot gesund gestartet, Vorschlag mit Tabelle, CVE-Nummern und Testergebnis erzeugt. Bauen und zwei Starts dauerten zusammen knapp 7 Minuten auf einem stark belasteten Rechner.
- **Fehlerfall:** Scheitert das Holen der Bauteile oder der Bau, nennt die Zusammenfassung den Schritt.
- **Automatische Tests:** älterer Paketstand, nachgestelltes 10.4, falsche Signatur, falsche Prüfsumme, veraltete Metadaten, zurückgenommene Pakete; ein Vorschlag je Stand, Entwurf bei Fehler, erneuerter Branch, fremder Commit vor und während des Tests; jede Bootmarke einzeln.
- Echtes Rocky-Verzeichnis: 10.3 lesbar, 10.4 gibt es noch nicht (404).

**Nicht geprüft:** ein Lauf auf dem echten Runner (4 Prozessoren, 3,4 GB RAM), das Hochladen nach `rocky-packages`, ein echter Pull Request vom Workflow und ein echter Wechsel der Unterversion. Der Boottest ersetzt keinen Gerätetest: Update, Pool, Backup und Wiederherstellung prüft er nicht. Das steht auch in jedem Vorschlag.
