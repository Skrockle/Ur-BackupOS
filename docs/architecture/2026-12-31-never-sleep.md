# Die Appliance schläft nie

## Kontext und Status

- 31. Dezember 2026. Status: vorgeschlagen, wartet auf die Freigabe von Justus. Arbeitspakete #33 und #54, `REQ-POWER-*`.
- Das Image 0.9.2 übernimmt für die Schlaftaste die Vorgabe von systemd. In qemu reicht ein Druck auf diese Taste: Die Appliance geht in s2idle, Netz und Konsole antworten nicht mehr, QEMU meldet weiter „running“.
- Mausbewegung und Klick wecken sie nicht. Eine Taste oder das ACPI-Signal zum Ausschalten weckt sie; dieses erste Signal schaltet sie aber nicht aus.
- Automatischer Schlaf ist im Image nicht aktiv (`IdleAction=ignore`).
- Ob das der Grund für den Hänger der Test-VM am 31. Dezember war, ist nicht belegt.

## Optionen und Entscheidung

1. Nichts ändern: Ein Tastendruck am Bildschirm oder in der VM-Konsole legt den Backupserver still.
2. Nur die Tasten abschalten: Ein Befehl oder ein anderes Programm könnte weiter Schlaf auslösen.
3. **Gewählt:** Tasten und Deckel ohne Wirkung, Schlafarten in `sleep.conf` abgeschaltet, die fünf Schlafziele maskiert.

Ausschalten und Neustarten bleiben unverändert, auch über die Einschalttaste. Die [Stromsparrichtlinie](2026-10-28-energy-policy.md) sieht Dauerbetrieb als Standard und sicheren Rückfall vor. Ein späteres, ausdrücklich aktiviertes Schlafprofil muss diese Sperre bewusst aufheben und seine eigene Prüfung bestehen.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Verfügbarkeit des Servers und laufende Sicherungen. Daten, Schlüssel und Identitäten sind nicht berührt.
2. Vertrauensgrenzen: Tastatur und VM-Konsole verlieren eine Wirkung. Keine neue Schnittstelle.
3. Angreifer und Fehler: Ein versehentlicher Tastendruck hält Sicherungen nicht mehr an. Root kann weiter direkt nach `/sys/power/state` schreiben. Ausschalten am Gerät bleibt möglich.
4. Rechte und Secrets: keine neuen Rechte, keine Secrets.
5. Datenerhalt: keine Änderung an Commit, Sperren oder Fristen.
6. Wiederherstellung: unverändert. Beim Rückfall auf den alten Slot gilt wieder dessen Verhalten.
7. Gegenmaßnahmen und Alternativen: drei Ebenen, damit eine geänderte Vorgabe von systemd allein nichts öffnet.
8. Restrisiken: Ein Kernel, der aus anderem Grund stehen bleibt, wird dadurch nicht geweckt.

## Nachweis und Freigabe

- `TestImageNeverSleeps` prüft das Bauskript und schlägt mit dem Stand von 0.9.2 fehl.
- Die Startmarke des Images nennt den Zustand der Schlafziele (`sleep=masked`).
- qemu, 31. Dezember: Die Befehle aus dem Bauskript auf eine Kopie von 0.9.2 angewandt. Schlaftaste ohne Wirkung, `systemctl suspend` und `suspend.target` werden verweigert, logind meldet `CanSuspend` und `CanHibernate` mit „no“. Das ACPI-Signal zum Ausschalten beendet die VM nach 3 s.
- Gebautes Laborimage mit #223 und #228: Die Startmarke meldet `sleep=masked`, Ausschalten über ACPI nach 1 s, auch nach gedrückter Schlaftaste.
- Rückfall: vorheriger Slot. Backupformate, Schema und Schnittstellen sind nicht betroffen.
