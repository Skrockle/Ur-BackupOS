#!/usr/bin/env bash
# Haelt den Go-Build-Cache des Runners klein.
#   go-cache-limit.sh [hoechstgroesse in GiB, Standard 10]
# Auf dem Runner laufen mehrere Jobs zugleich mit demselben Cache. "go clean
# -cache" naehme einem laufenden Bau Dateien weg. Deshalb gehen nur Eintraege,
# die laenger nicht benutzt wurden, als ein Job dauern darf: Go erneuert die Zeit
# eines benutzten Eintrags, wenn sie aelter als eine Stunde ist, und kein Job
# laeuft laenger als 90 Minuten. Unter drei Stunden wird nie geloescht.
set -euo pipefail
limit=$((${1:-10} * 1024 * 1024))
cache=$(go env GOCACHE)
[ -d "$cache" ] || { echo "Go-Cache: noch keiner"; exit 0; }
grep -qs 'cached build artifacts' "$cache/README" || { echo "Kein Go-Cache, nichts geloescht: $cache" >&2; exit 0; }
# Andere Jobs legen gleichzeitig Dateien an und raeumen selbst auf.
size() { { du -sk "$cache" 2>/dev/null || true; } | awk '{print $1}'; }
before=$(size); now=$before
for hours in 24 6 3; do
  [ "$now" -gt "$limit" ] || break
  find "$cache" -mindepth 2 -maxdepth 2 -type f -path "$cache/[0-9a-f][0-9a-f]/*" -mmin +$((hours * 60)) -delete 2>/dev/null || true
  now=$(size)
done
echo "Go-Cache: $((before / 1024)) MiB, danach $((now / 1024)) MiB, Grenze $((limit / 1024)) MiB"
[ "$now" -le "$limit" ] || echo "::warning::Go-Cache bleibt ueber der Grenze, alle Eintraege sind frisch benutzt"
