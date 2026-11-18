#!/usr/bin/env bash
# Server smoke check against a real PostgreSQL (CI, job "backend").
# An empty database gets every Flyway migration, the guest channels accept a submission,
# the moderation queues show it only with the admin key, and nothing pending leaks into /events.
# Usage: BASE=http://127.0.0.1:8080 ADMIN_KEY=... PGURL=postgresql://user:pass@host/db server-smoke.sh
set -euo pipefail
BASE="${BASE:-http://127.0.0.1:8080}"
: "${ADMIN_KEY:?ADMIN_KEY is required}"
BODY_FILE="$(mktemp)"
fail() { echo "SMOKE FAIL: $*" >&2; [ -s "$BODY_FILE" ] && head -c 2000 "$BODY_FILE" >&2; echo >&2; exit 1; }
status() { curl -s -o "$BODY_FILE" -w '%{http_code}' "$@"; }

for _ in $(seq 1 90); do curl -fsS "$BASE/health" >/dev/null 2>&1 && break; sleep 2; done
[ "$(curl -fsS "$BASE/health" || true)" = "OK" ] || fail "server did not answer /health"

if [ -n "${PGURL:-}" ]; then
  expected="$(ls 04_Backend/server/src/main/resources/db/migration | sed -n 's/^V\([0-9]*\)__.*/\1/p' | sort -n | tail -1)"
  applied="$(psql "$PGURL" -tAc "SELECT max(version::int) FROM flyway_schema_history WHERE success")"
  failed="$(psql "$PGURL" -tAc "SELECT count(*) FROM flyway_schema_history WHERE NOT success")"
  [ "$applied" = "$expected" ] && [ "$failed" = "0" ] || fail "migrations: applied V$applied of V$expected, failed $failed"
  echo "PostgreSQL: migrations V1..V$applied applied"
fi

[ "$(status "$BASE/world/manifest.json")" = 200 ] || fail "GET /world/manifest.json"
grep -q 'assets/' "$BODY_FILE" || fail "world manifest names no assets"

BBOX="bbox=50.9,71.1,51.4,71.9"
[ "$(status "$BASE/events?$BBOX")" = 200 ] || fail "GET /events"

day="$(date -u -d '+2 days' +%Y-%m-%d)"
title="CI smoke $(date +%s)"
suggestion="$(printf '{"title":"%s","description":"Проверка CI","category":"music","startAt":"%sT10:00:00Z","endAt":"%sT13:00:00Z","location":{"lat":51.128,"lng":71.43,"name":"CI"},"price":{"type":"free"}}' "$title" "$day" "$day")"
[ "$(status -X POST -H 'Content-Type: application/json' -d "$suggestion" "$BASE/events/suggestions")" = 202 ] || fail "POST /events/suggestions"
[ "$(status "$BASE/admin/api/events?status=pending")" = 403 ] || fail "moderation queue opened without the admin key"
[ "$(status -H "X-Admin-Key: $ADMIN_KEY" "$BASE/admin/api/events?status=pending")" = 200 ] || fail "GET /admin/api/events"
grep -q "$title" "$BODY_FILE" || fail "suggestion is not in the moderation queue"
[ "$(status "$BASE/events?$BBOX")" = 200 ] || fail "GET /events after suggestion"
! grep -q "$title" "$BODY_FILE" || fail "a pending suggestion is public in /events"

report='{"kind":"wrong_address","lat":51.128,"lng":71.43,"placeTitle":"CI","shownAddress":"ул. Тестовая, 1","comment":"Правильно: ул. Проверочная, 2","dataRelease":"ci"}'
[ "$(status -X POST -H 'Content-Type: application/json' -d "$report" "$BASE/map/reports")" = 202 ] || fail "POST /map/reports"
[ "$(status "$BASE/admin/api/map-reports")" = 403 ] || fail "map report queue opened without the admin key"
[ "$(status -H "X-Admin-Key: $ADMIN_KEY" "$BASE/admin/api/map-reports")" = 200 ] || fail "GET /admin/api/map-reports"
grep -q 'Проверочная' "$BODY_FILE" || fail "map report is not in the queue"

echo "Server smoke OK"
