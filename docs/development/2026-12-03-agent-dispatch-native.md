# AP05: Nativer Prozessnachweis des Agenten-Dispatch-Owners (reduziert)

Datum: 3. Dezember 2026. Gitea #8. Entscheidung: [Dispatch-Owner](../architecture/2026-12-03-agent-dispatch-owner.md) (vorlaeufig). Test: `TestNativeAgentDispatchOwnerServerProcess` in `internal/nativelab/agent_dispatch_owner_test.go`.

## Ziel und Umfang

Der Test belegt den produktiven Dispatch-Owner im echten privaten Serverprozess (`server.New` mit `agent_dispatch`-Profil). Der Agent sieht seine Arbeit ausschliesslich ueber den Produktendpunkt `/api/v1/agent/offers` per mTLS und den strikten Wire-Decoder; der Test claimt, bindet, erneuert und loest keinen Job von Hand. Zustand wird nur zwischen den Serverlaeufen ueber `state.OpenInspection` gelesen, waehrend des Laufs nur ueber `/api/v1/jobs/<id>`.

Bewusst nicht abgedeckt: Der Produktionsserver stellte dem Agenten zum Testzeitpunkt kein Repositorysecret zu (inzwischen [Grant-Endpunkt](../architecture/2026-12-04-agent-dispatch-grant.md)), und der Completion-Owner bleibt per Quarantaene abgelehnt. Ein Commit setzt ausserdem eine gehaltene Lease derselben Controllerepoche voraus, waehrend der Server den State exklusiv sperrt. Unter dem echten Dispatch-Owner kann deshalb kein Backup laufen und kein Punkt committet werden. Das ist eine offene Produktluecke, keine Folge dieses Tests.

## Ablauf und Erwartung

Profil: `workers` 3, `poll_millis` 200, `lease_millis` 3000, `max_run_millis` 60000, `reconcile_quiet_millis` 0. Drei registrierte Richtlinien auf getrennten Quellen (`daily`, `weekly`, `monthly` mit widerrufener Identitaet), eine nicht registrierte (`other`).

1. Fehlprofile (Registry fehlt, Lease 500 ms, Laufgrenze 1 s, Ruhefenster 60 s, ohne Managed-Identities) werden vor jeder Stateuebernahme abgelehnt; `state.db` und WAL bleiben byte-identisch.
2. Serverlauf 1: `daily` wird geclaimt, gebunden und genau seinem Agenten angeboten; das Angebot bleibt ueber vier Leasezeiten mit derselben Execution bestehen (Erneuerung). `other` bleibt `queued`, Versuch 0. Die widerrufene Identitaet erreicht den Offer-Endpunkt nicht (401/403); ihr Job endet nach drei unbegonnenen Versuchen `failed`. Nach dem Stopp ist `daily` unveraendert `running`, Versuch 1.
3. Serverlauf 2 (Neustart mitten im Lauf): `daily` wird `reconciling`, nie neu angeboten, Execution-ID und Versuch bleiben.
4. Serverlauf 3: neuer Job `weekly` wird dispatcht; die Erneuerung endet an der Laufgrenze (frueheste erlaubte Beendigung 58 s), danach `reconciling` und kein erneutes Angebot. Kein Job erhaelt eine neue Execution.

## Ausgefuehrt

- Linux-Sandbox (UID 0, kein VM-Nachweis), Go 1.27.0: PASS, 86,74 s; Laufgrenze beendete die Erneuerung nach 62,3 s.
- RED-Kontrolle: ohne `startRenewal` im Owner scheitert der Test nach 3,3 s mit `dispatch lease was not renewed`.
- `go vet ./...`, `make fmt-check`, `go test ./...` ohne Opt-ins gruen.

- Labor-VM `ur-backupos-dev` (192.168.1.173), 4. Dezember 2026, unprivilegiert als UID 1000, Kernel 6.12.0-211.68.1.el10_2.x86_64: PASS, 86,69 s; Laufgrenze beendete die Erneuerung nach 62,2 s. Commit `896b74a`; Testbinary auf `hermescoding-vm` (192.168.1.68) mit go1.27.4 linux/amd64, `GOTOOLCHAIN=local`, `CGO_ENABLED=0 go test -c -trimpath` gebaut, SHA-256 `71d8ed0d5456cf81f946e88a422d4c88e27bc6ceae3ac6cb613d393111332b47` auf Bauhost und VM identisch. Verzeichnis `/home/admin/ap05-dispatch.wFKOkYdS`, Log `native.log`; Laborwurzel `runs/` nach dem Lauf leer. Kein sudo, keine Installation.

Aufruf (keine Engine noetig, privates 0700-Elternverzeichnis):

```bash
umask 077
URBACKUPOS_NATIVE_AGENT_DISPATCH=1 \
URBACKUPOS_NATIVE_LAB_PARENT=/ABS/private-lab-runs \
./nativelab.test -test.run '^TestNativeAgentDispatchOwnerServerProcess$' -test.v -test.count=1 -test.timeout=10m
```

## Offen

- Secret-Zustellung an den Agenten unter dem Produktions-Owner: seit 4. Dezember 2026 per [Grant-Endpunkt](../architecture/2026-12-04-agent-dispatch-grant.md) umgesetzt (Unit-/mTLS-Tests, kein VM-Nachweis). Offen bleibt der Ende-zu-Ende-Lauf mit Agententod, Commit und Produkt-Restore.
- Safe-Retry mit `reconcile_quiet_millis` (mindestens 1 h), Liveness-Beleg, Aktivierung im Labor, Produktfreigabe.
