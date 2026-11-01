# Atomare Datenbankbindung endgültiger Ablehnungsbelege

## Kontext und Status

1. November 2026, Codex, #17/#14. Vorläufig entschieden; unabhängige Abnahme offen. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002, REQ-OPS-003; SEC-001/008/011/012/016/018/020/021. Ergänzt die [Vorstartablehnung](2026-11-01-restore-prestart-rejection.md) vor Einführung des [nativen Ablehnungsjournals](2026-11-01-native-selection-preflight.md).

Ein terminal fehlgeschlagener Job hat bewusst keine Backup-/Restore-Erfolgsreferenz. Ein privates Ablehnungsjournal allein bindet deshalb seinen exakten Digest nicht an den dauerhaften Steuerzustand. Auch nach Neustart muss ein umgeschriebener ansonsten syntaktisch gültiger Beleg erkannt werden, ohne einem terminalen Job neue Claim-/Vaultrechte zu erfinden.

## Optionen und Entscheidung

Gewählt: Schema 12 mit eigener kleiner strenger `restore_rejections`-Tabelle, maximal ein Eintrag pro Job, Fremdschlüssel zum gemeinsamen Jobrun, exakte Execution und 64-Hex-Beleg-Digest. Neues internes `Outcome.RejectionDigest` ist ausschließlich bei `RejectedBeforeStart` verpflichtend und sonst verboten. Derselbe `Store.Resolve` schreibt Digestbindung, terminalen Status und Unlock in **einer** Transaktion. Erfolgsreferenz bleibt leer. Kein neuer Wire-/HTTPstatus und kein freier Fehlertext oder Secret.

Native Recovery muss künftig den exakten Belegdigest gegen diesen Ledger vergleichen. Aktive/reconciling Ablehnung vor Storecommit besitzt noch keinen Ledger; sie wird unter neuer gültiger Claim und frischem authentifiziertem Vorlauf erneut qualifiziert, danach atomar aufgelöst. Terminaler fehlgeschlagener Job mit Ablehnungsjournal verlangt passende Ledgerbindung. Ein Ledger ohne passenden fehlgeschlagenen Restore/Execution ist bereits bei Storeöffnung ungültig; Legacyfehlversuche ohne Ledger bleiben zulässig und werden nicht nachträglich als Auswahlablehnung erfunden.

Eine neue Secretfreigabe für terminale Jobs und bloßes Vertrauen auf ein neu gelesenes Journal wurden verworfen. Eigene Krypto-/Merklebeweise oder Missbrauch einer Erfolgsreferenz ebenfalls verworfen. Bestehende private Bundle-/Snapshot-/Metadatenowner bleiben maßgeblich; Ledger ist nur dauerhafte Integritätsbindung, keine zusätzliche Nutzer-/Startautorität.

## Sicherheitsbewertung

Schutzgüter: wahrer Status, unveränderte private Ablehnungsbelege, Claims/Locks, Daten und ursprüngliche Sicherungspunkte. Fehler/Angriffe: gültig umgeschriebener Digest, fremde Execution/Jobart, veralteter Claim, Unterbrechung zwischen Journal/SQLcommit, Restore einer alten DB und unvollständige Migration. Fehlgeschlagener SQLcommit darf weder Ledger noch Unlock hinterlassen. Vollständige Schema-/Datenprüfung, Fremdschlüssel und Mengenlimits gelten bei Öffnung, Migration und Recovery. Digest ist weder Secret noch Backupreferenz. Keine native Ziel-/Hostoperation und keine Rechteerweiterung für historische Jobs.

Schema 12 erfordert ausdrückliche Migration mit vorher verifizierter separater Kopie aus 1–11; `Open` migriert niemals. Schema-11-Tabellendefinitionen separat erhalten, neue Tabelle bei Migration leer statt erfundener historischer Belege. Alte Recoveryarchive isoliert nach 12 migrieren und weiterhin gesperrt bereitstellen. Alte Leser lehnen neue Version eindeutig ab; kein stiller Rollback auf einen Reader ohne Belegbindung. Backupformate und Engine-/Helperpins unverändert.

## Nachweise und Rückfall

Funktionaler RED für Ablehnung ohne Digest vor Implementierung; danach fehlender/ungültiger/fremder Digest und unerlaubter Digest bei anderen Outcomes verweigert. Ledger/Status/Unlock atomar einschließlich SQLfehlerinjektion, Close/Open erhält exakte Bindung, neue Claim darf fremden/alten Digest nicht nutzen. Ledgerkorruption, falsche Jobart/Execution und aktive/verwaiste Einträge verhindern Öffnung. Explizite 11→12-Migration, uncommitted Crash unverändert, verifizierte alte Kopie, fehlende/falsche Kopie ohne Mutation; ältere unterstützte Migrations-/Recoveryketten weiter prüfen. Native vollständige Ablehnungs-/Recoveryintegration separat qualifizieren, keine Freigabe aus reinen SQLtests.

Dies präzisiert die ältere Stategrundlage: deren noch ungebundener interner Ablehnungsstatus hatte keinen produktiven Sender und ist kein freigegebenes Nativeprofil. Vor dessen Aktivierung wird die neue Digestpflicht verbindlich. Kein v1-/Paketabschluss daraus.
