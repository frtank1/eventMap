-- Map pulse: pings, per-event aggregates and anomalies.

-- name: InsertPing :exec
INSERT INTO location_pings (user_hash, lat, lng, created_at_ms) VALUES ($1, $2, $3, $4);

-- name: PulseAggregates :many
SELECT event_id, glow, crowd_10m, viewers FROM pulse_aggregates;

-- name: OpenAnomalies :many
SELECT id, lat, lng, user_count, started_at_ms FROM pulse_anomalies WHERE ended_at_ms IS NULL;

-- name: TryPulseLock :one
-- One aggregation pass at a time across instances; released with the transaction.
SELECT pg_try_advisory_xact_lock(7314001);

-- name: DeleteOldPings :exec
DELETE FROM location_pings WHERE created_at_ms < $1;

-- name: RecentPings :many
SELECT user_hash, lat, lng FROM location_pings WHERE created_at_ms >= $1;

-- name: PulseEvents :many
SELECT id, lat, lng, going_count, live_viewers FROM events WHERE status = 'live' OR status = 'soon';

-- name: UpsertPulseAggregate :exec
INSERT INTO pulse_aggregates (event_id, glow, crowd_10m, viewers, updated_at_ms) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (event_id) DO UPDATE SET glow = EXCLUDED.glow, crowd_10m = EXCLUDED.crowd_10m,
  viewers = EXCLUDED.viewers, updated_at_ms = EXCLUDED.updated_at_ms;

-- name: InsertAnomaly :exec
INSERT INTO pulse_anomalies (id, lat, lng, user_count, started_at_ms) VALUES ($1, $2, $3, $4, $5);

-- name: CloseAnomaly :exec
UPDATE pulse_anomalies SET ended_at_ms = $2 WHERE id = $1;
