# Die Appliance unter ihrem Namen im Heimnetz

## Kontext und Status

- Datum: 2026-12-28. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt.
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-006, SEC-011, SEC-019; `internal/mdns`, `cmd/urbackupos-mdns`, `internal/access`, `internal/server`, `internal/pki`, `scripts/image`. Issues #33 und #54.
- Ein Gerät ohne Bildschirm hat eine Adresse aus DHCP, die niemand kennt. Bisher war nur diese Adresse gültig.

## Optionen und Entscheidung

1. *Nur im Router nachsehen:* geht weiter, ist aber umständlich. Verworfen als einziger Weg.
2. *avahi aus Rocky:* bringt D-Bus, einen Dienst mit viel mehr Funktionen und weitere Pakete mit. Verworfen.
3. *Kleiner eigener Antwortdienst (gewählt).* Er beantwortet genau eine Frage: Welche Adresse hat `<name>.local`? Das Zerlegen der Pakete übernimmt `golang.org/x/net/dns/dnsmessage`.

Ablauf:

- NetworkManager meldet den Namen beim Bezug der DHCP-Adresse. Viele Router lösen ihn dann auf und zeigen ihn in ihrer Liste.
- `urbackupos-mdns` prüft, ob der Name frei ist, kündigt ihn an und antwortet auf Fragen nach A, AAAA und ANY. Ohne IPv6-Adresse sagt er das dazu, damit niemand darauf wartet. Einem neuen Namen und einer neuen Adresse folgt er in Sekunden.
- Antwortet schon ein anderes Gerät auf den Namen, schweigt er und versucht es jede Minute erneut. Bei zwei Appliances gibt man einer unter System → Name und Zeit einen anderen Namen.
- Die Weboberfläche nimmt neben der Adresse zwei Namen an: `<name>:9301` und `<name>.local:9301`. Beide stehen im Serverzertifikat. Fehlt dort der aktuelle Name, stellt der nächste Start ein neues aus.
- Ein frisches Gerät heißt `ubos-appliance`. Die Einrichtung öffnet `https://ubos-appliance.local:9301`. Das Notfallmenü zeigt beide Wege.
- Mit einem eigenen Zertifikatsnamen (ACME) bleibt nur dieser gültig.

## Sicherheitsbewertung

1. **Schutzgüter:** Sitzungen und Anmeldung, Ersteinrichtung, Verfügbarkeit.
2. **Vertrauensgrenzen:** Jedes Gerät im selben Netz kann Fragen und Antworten schicken. Der Hostname im Aufruf kommt vom Browser und gilt als fremd.
3. **Angreifer und Fehler:**

| Gefahr | Schutz |
| --- | --- |
| DNS-Rebinding: fremde Seite zeigt ihren Namen auf die Appliance | Nur ein Name ohne Punkt oder unter `.local`. Beide kann niemand im Internet registrieren. `<name>.irgendwas` wird abgelehnt |
| Fremde Seite schickt Formulare | `Origin` muss genau der Name sein, unter dem der Aufruf ankommt |
| Jemand im Netz beansprucht den Namen | Die Appliance schweigt, die Adresse funktioniert weiter. Das eigene Zertifikat entlarvt ein falsches Gerät nur, wer die Server-CA übernommen hat |
| Kaputte Pakete | Grenzen für Größe und Zahl der Fragen, eigener Benutzer ohne Rechte, Fuzzing |
| Verstärkung oder Flut | Antworten nur an Absender im eigenen Subnetz, an alle höchstens einmal pro Sekunde |

4. **Rechte und Secrets:** Der Dienst hat einen eigenen flüchtigen Benutzer, keine Rechte und keinen Zugriff auf `/srv/ubos`. Er kennt nur Namen und Adressen.
5. **Firewall:** Offen ist nur UDP 5353 an `224.0.0.251`, eine Adresse, die Router nicht weiterleiten.
6. **Härtung des Servers:** `ProtectHostname` entfällt in seiner Unit, sonst sähe er einen neuen Namen erst nach einem Neustart. Ändern könnte er ihn nur mit Rechten, die er nicht hat.
7. **Datenerhalt und Wiederherstellung:** nicht betroffen. Agenten benutzen weiter die Adresse und die Server-CA.
8. **Restrisiken:** Wer im selben Netz antwortet, kann den Namen stören oder auf sich lenken. Das gilt für jedes Gerät mit `.local`. Sicher ist, wer die Server-CA geprüft hat.

## Nachweis

- `internal/mdns`, `cmd/urbackupos-mdns`: Antworten nur auf den eigenen Namen, andere Typen, fremdes Netz, kaputte Pakete, vergebener Name, Wechsel von Name und Adresse; Fuzzing.
- `internal/server`, `internal/access`, `internal/pki`: fremder Host, fremder Ursprung unter dem eigenen Namen, Wechsel zwischen Name und Adresse, Zertifikat nur für lokale Namen.
- qemu (28. Dezember 2026, Laborimage, SELinux an, zweiter Rechner im selben Netz): Name in der DHCP-Anfrage und per mDNS, Einrichtung und Anmeldung über `https://ubos-appliance.local:9301`, fremder Host abgelehnt. Nach dem Umbenennen gilt sofort nur der neue Name, nach dem Neustart steht er im Zertifikat. War der Name schon vergeben, blieb die Appliance still und über die Adresse erreichbar; ebenso, wenn der andere Rechner sich erst später meldete.
- Der Knopf zum neuen Namen auf der Seite „Name und Zeit“ kam danach dazu und ist nur mit Tests geprüft.
