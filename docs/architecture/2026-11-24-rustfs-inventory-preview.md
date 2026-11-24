# AP14: Lesender Abgleich der RustFS-Datenplatten

24. November 2026, Hermes. Vorläufig entschieden. Gitea #17; REQ-STOR-001/002, SEC-006/009/021. Der [RustFS-Primärspeichervertrag](2026-11-14-rustfs-primary-storage.md) ersetzt für diesen Pfad die RAID6-Modellrechnung.

## Entscheidung und Datenfluss

Die bestehende CLI erhält eine getrennte, nur lesende Vorschau. Sie vergleicht eine explizite, separat festgelegte Liste von Slots (Mountpfad, LUKS- und XFS-UUID) mit einer lokalen `lsblk`-JSON-Aufnahme in derselben Eingabedatei. Das erste Profil unterstützt genau acht ganze Linux-Blockgeräte mit je einem direkten, eingehängten LUKS2→XFS-Mapping, kein LVM, kein Partition-Unterprofil, keine Loops, kein RAID und keine Mehrpfadadmission. Einzige stabile Slotbindungen sind die gemeinsam geprüften UUIDs und der erwartete Mountpunkt; Kernel-Gerätenummern sind nur situative Beobachtungen. Vorhandene gleiche WWNs werden als Aliasverdacht abgewiesen; fehlende WWNs auf VMs verhindern den Vergleich beobachteter Kernelgeräte nicht.

Alternative: RAID6-Plan beibehalten und manuell vergleichen (prüft die falsche Architektur); automatische Live-/Helper-Freigabe (Aufnahme nicht frisch, vollständig oder unabhängig genug). Die Vorschau gibt die Slotgrößen und eine EC:2-Obergrenze aus sechs gleich großen Teilstücken des kleinsten Mappings aus. Sie verspricht weder freie Dateisystemkapazität noch RustFS-Effizienz; kein I/O-Durchsatz- oder Verschlüsselungsbenchmark. Ein begrenzter Offlinevergleich kostet keinen produktiven Datenzugriff und verändert kein System.

## Sicherheitsbewertung

1. Schutzgüter: Datenplatten, Zuordnung und vorhandene gesunde Kopien. Keine Nutzdaten, Schlüssel oder Steuerzustände im Eingabeformat; das Inventar kann interne Pfade/Identitäten preisgeben und wird nicht veröffentlicht.
2. Vertrauen: Datei und Aufnahme sind Eingaben des lokalen Operators. Das Kommando liest keine Geräte, öffnet keine Mountpfade, startet keine Tools und gibt keine Schreib- oder Restorefreigabe.
3. Fehler/Angreifer: Widersprüchliche oder mehrfache beobachtete Identitäten, falsche Größe/UUID, Mountalias, fehlender Slot und unerwartete Topologie werden verworfen. Eine gefälschte oder zeitlich überholte Aufnahme kann nicht allein erkannt werden; Ergebnis niemals als frische reale Identität oder Schutzentscheidung wiederverwenden.
4. Rechte: reguläre bounded JSON-Datei über vorhandenen CLI-Parser, ohne administrative Rechte. Keine Shell, keine Schlüssel und keine Aufnahme-Pfadautorität aus Feldern.
5. Datenerhalt: keine Mutation, Sperre, Formatierung, Ersetzung, Kapazitätsreservation oder Commitgrenze. Bei Widerspruch keine Teilausgabe. Fehlgeschlagene oder unterbrochene Vorschau hinterlässt keinen fachlichen Zustand.
6. Restore: Betriebsfreigabe erfordert separat authentifizierte Live-Identitäten, exakte RustFS-/Repositorybindung und echten Restore; der Preview-Output ist kein Installations-/Recoveryplan.
7. Alternativen: kein Auslesen beliebiger Quellen im Produktserver und keine Lockerung bestehender Geräte-/Mount-Verträge. Die Feldliste und das Acht-Slot-Profil werden versioniert. Die dokumentierte Transformation benennt nur `maj:min` für die gemeinsame Feldgrammatik in `device_number` um.
8. Restrisiken: kein Nachweis unabhängiger physischer Medien oder Multipath-Abwesenheit bei fehlender WWN, LUKS-Recovery, XFS-Reserve, I/O, Mount-Root/Namespace-Integrität, Healthy/Heal, Erase oder Geräteersatz.

## Prüfung und Rückfall

Positiv: reale Aufnahme des bestehenden Acht-Mapper-Labors ohne Schreibzugriff und deterministische Kapazitätsvorschau. Negativ: abweichende UUID, doppelte/weiter sichtbare Geräte, Mountalias und fremder Dateisystemtyp; maximal erlaubte Baumgröße/-tiefe und Kapazitätsüberlauf. Kein Schema-/Formatwechsel bestehender Backups; die neue CLI ist optional. Live-Ops und Betrieb bleiben gesperrt.
