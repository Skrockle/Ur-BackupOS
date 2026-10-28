# Betriebsübersicht, Sprachen und Darstellung

Stand: 28. Oktober 2026. Nutzerauftrag, AP09/#19; REQ-UI-001–005, SEC-001/004/005/008/011/019/023. Entscheidung für die Entwicklungsintegration angenommen; keine Betriebsfreigabe. Diese Entscheidung ersetzt die ausschließlich deutsche, helle Darstellung in DESIGN.md und UX-CONTRACT.md.

## Referenzen und Entscheidung

Verglichen wurden die offiziellen Oberflächenbeschreibungen von [Veeam](https://helpcenter.veeam.com/docs/vbr/userguide/vbr_web_console.html), [Proxmox Backup](https://pbs.proxmox.com/docs/gui.html) und [TrueNAS](https://www.truenas.com/docs/scale/26/printview/). Gemeinsame Informationshierarchie: Schutz-/Fehlerzustand, aktuelle Aufträge, Speicher, System und unabhängige Nachweise. Es werden keine Komponenten dieser Produkte übernommen. Keine Demoquoten, Fortschrittskurven oder erfolgreichen Backups ohne reale Daten. Quellen-/Repositoryzahlen und Auftragszustände stammen aus dem bestehenden autorisierten Snapshot. Fehlende Kapazitäts-, Energie- und Restorewerte bleiben unbekannt.

Go-Katalog und gemeinsames Template statt zweiter Oberfläche oder Browserübersetzung. Alle vorhandenen Verwaltungsseiten einschließlich Fehlern, Bestätigung, Tabellen, Zeitformaten und Bedienhilfen sind de/en. Maschinenkennungen bleiben unverändert. Deutsch ist Fallback, unterstützte Accept-Language-Präferenz wird berücksichtigt, explizite Sprachwahl geht vor. Zeitangaben bleiben eindeutig UTC. Dunkles Schieferblau mit türkisfarbenen Bedienakzenten und komplementärem Amber; helles und Systemprofil sind ebenfalls verfügbar. Lokale Systemfonts vermeiden externe Requests.

## Datenfluss und Schutzprüfung

1. Schutzgüter bleiben Zustand, Identitäten, Metadaten und Secrets; keinerlei Schlüssel oder Secretwerte gelangen neu zum Browser.
2. Locale/Theme sind ausschließlich Darstellungsdaten. Zwei hostgebundene Secure/SameSite=Strict-Cookies mit festen erlaubten Werten dürfen vom kleinen Interaktionsskript gesetzt werden. Sie autorisieren keine Aktion, verändern keinen Fachzustand und ersetzen weder Session noch CSRF. Doppelte/ungültige Werte werden ignoriert. Kein LocalStorage und kein freier Redirect.
3. Manipulierte Cookies/Header, fremde Rollen und zu große Eingaben bleiben untrusted. Headerauswahl ist begrenzt; Katalogtexte sind fest, html/template escaped dynamische Inhalte. Keine template.HTML-/innerHTML-Freigabe.
4. Login, Logout, Widerruf, Formgrenzen, aktuelle mTLS-/Scopeprüfung und unabhängiger Audit bleiben bestehende Owner. Keine neuen Domainwrites und keine Privilegienerweiterung.
5. Übersichtsaggregate und aktuelle Aufträge werden erst nach derselben Quellen-/Repositoryprüfung wie die Auftragsliste gebildet. Globale Energieplanung nur Administrator; keine fremden Termine durch Operatorübersicht.
6. Energieinformationen sind lesend aus dem bestehenden Store. Keine Aufnahme von Hostaktionen, Wakeprogrammierung oder echter Leistungsaufnahme. Nicht gemessene Werte sind ausdrücklich unbekannt.
7. Sprachwechsel lädt die aktuell autorisierte Seite erneut. Formulare und sensible Bestätigung werden nicht automatisch eingereicht; Auswahlhilfen auf der Bestätigungsseite werden ausgeblendet, um unbeabsichtigten Eingabeverlust zu vermeiden. Abbruch-/Fehlerzustände bleiben zugänglich. Ein Skriptausfall lässt servergerenderte Sprache und Theme nutzbar.
8. Keine Zustandsmigration. Rückfall ist vorheriges UI-Artefakt; die beiden Präferenzcookies sind dann wirkungslos. Tests prüfen Katalogvollständigkeit, Sprachauswahl, Scopeaggregate, Header/Cookies, CSRF und echten Browser in beiden Sprachen/Themes.

## Teilplan und Abnahmegrenzen

Gemeinsamen Go-Localeowner und typsichere Übersicht erweitern, dann Template/CSS/Interaktionsowner umstellen. Vertrags-/Katalogtests und TLS-Scopeprüfungen, reale synthetische Browserprobe mit Dark/Light/System, Englisch/Deutsch, Navigation, Suche/Zurücksetzen, Fehler, Widerruf, schmale Ansicht, Tastatur und axe-Kontrastprüfung. DESIGN/UX/Anforderungen und GitHubnachweise gemeinsam pflegen. Native Backup-/Restorepfade, Speichertelemetrie und physische Wake-/Wattqualifikation bleiben offen.
