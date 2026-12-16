-- name: SearchEvents :many
-- Public map: only public, published events (guest suggestions wait for moderation).
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.visibility = 'public' AND e.moderation_status = 'published'
  AND (NOT @has_bbox::bool OR (e.lat >= @sw_lat::float8 AND e.lat <= @ne_lat::float8
       AND e.lng >= @sw_lng::float8 AND e.lng <= @ne_lng::float8))
  AND (cardinality(@categories::text[]) = 0 OR e.category = ANY(@categories::text[]))
  AND (sqlc.narg(price_type)::text IS NULL OR e.price_type = sqlc.narg(price_type)::text)
  AND (sqlc.narg(building_id)::text IS NULL OR e.building_id = sqlc.narg(building_id)::text);

-- name: EventByID :one
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.id = $1;

-- name: EventsByOrganizer :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.organizer_id = $1;

-- name: EventsByIDs :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.id = ANY(@ids::text[]);

-- name: EventsByOrganizers :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.organizer_id = ANY(@organizer_ids::text[])
  AND e.visibility = 'public' AND e.moderation_status = 'published'
ORDER BY e.start_at ASC
LIMIT @lim;

-- name: SearchEventsText :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.visibility = 'public' AND e.moderation_status = 'published'
  AND (lower(e.title) LIKE @pattern::text OR lower(e.description) LIKE @pattern::text
       OR lower(e.location_name) LIKE @pattern::text)
LIMIT @lim;

-- name: CategoriesLike :many
SELECT DISTINCT e.category FROM events e
WHERE lower(e.category) LIKE @pattern::text AND e.category <> ''
  AND e.visibility = 'public' AND e.moderation_status = 'published'
LIMIT @lim;

-- name: EventsByModerationAsc :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.moderation_status = $1 ORDER BY e.created_at_ms ASC LIMIT @lim;

-- name: EventsByModerationDesc :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.moderation_status = $1 ORDER BY e.created_at_ms DESC LIMIT @lim;

-- name: EventByExternalID :one
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.external_id = $1;

-- name: LiveSignalCandidates :many
SELECT sqlc.embed(e), COALESCE(o.name, '')::text AS organizer_name
FROM events e LEFT JOIN organizers o ON o.id = e.organizer_id
WHERE e.kind = 'live_signal' AND e.category = @category AND e.status <> 'ended'
  AND e.lat >= @min_lat::float8 AND e.lat <= @max_lat::float8
  AND e.lng >= @min_lng::float8 AND e.lng <= @max_lng::float8;

-- name: AttendanceCounts :many
SELECT event_id, COUNT(*)::bigint AS n FROM attendance WHERE event_id = ANY(@ids::text[]) GROUP BY event_id;

-- name: CommentCounts :many
SELECT event_id, COUNT(*)::bigint AS n FROM event_comments WHERE event_id = ANY(@ids::text[]) GROUP BY event_id;

-- name: InsertEvent :exec
INSERT INTO events (id, title, description, category, status, start_at, end_at, lat, lng, location_name,
  price_type, price_amount, currency, cover, organizer_id, capacity, is_adult, visibility, kind, source_type,
  join_policy, audience, min_age, expires_at_ms, proof_media_id, building_id, floor_id, room_id,
  moderation_status, created_at_ms, contact, external_id,
  recurrence, area, presentation, scene_template, scene_params, source_url, source_name)
VALUES (@id, @title, @description, @category, @status, @start_at, @end_at, @lat, @lng, @location_name,
  @price_type, @price_amount, @currency, @cover, @organizer_id, @capacity, @is_adult, @visibility, @kind, @source_type,
  @join_policy, @audience, @min_age, @expires_at_ms, @proof_media_id, @building_id, @floor_id, @room_id,
  @moderation_status, @created_at_ms, @contact, @external_id,
  @recurrence, @area, @presentation, @scene_template, @scene_params, @source_url, @source_name);

-- name: UpdateEvent :execrows
-- A null cover keeps the stored one: clients send a cover only when it changes.
UPDATE events SET title = @title, description = @description, category = @category,
  start_at = @start_at, end_at = @end_at, lat = @lat, lng = @lng, location_name = @location_name,
  price_type = @price_type, price_amount = @price_amount, currency = @currency,
  cover = COALESCE(sqlc.narg(cover), cover), capacity = @capacity, kind = @kind, source_type = @source_type,
  visibility = @visibility, join_policy = @join_policy, audience = @audience, min_age = @min_age,
  expires_at_ms = @expires_at_ms, proof_media_id = @proof_media_id,
  building_id = @building_id, floor_id = @floor_id, room_id = @room_id,
  recurrence = @recurrence, area = @area, presentation = @presentation, scene_template = @scene_template,
  scene_params = @scene_params, source_url = @source_url, source_name = @source_name
WHERE id = @id;

-- name: ModerateEvent :execrows
-- A decision is taken once: a second click or two moderators racing change nothing.
-- The guest's contact is needed only while the suggestion waits.
UPDATE events SET moderation_status = @moderation_status, reviewed_by = @reviewed_by,
  reviewed_at_ms = @reviewed_at_ms, reject_reason = @reject_reason, contact = NULL
WHERE id = @id AND moderation_status = 'pending';

-- name: DeleteEvent :execrows
DELETE FROM events WHERE id = $1;

-- name: EventExists :one
SELECT EXISTS (SELECT 1 FROM events WHERE id = $1);

-- name: SignalExists :one
SELECT EXISTS (SELECT 1 FROM event_signals WHERE event_id = $1 AND user_id = $2 AND signal_type = $3);

-- name: DeleteSignal :exec
DELETE FROM event_signals WHERE event_id = $1 AND user_id = $2 AND signal_type = $3;

-- name: InsertSignal :exec
INSERT INTO event_signals (event_id, user_id, signal_type, created_at_ms) VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: CountSignals :one
SELECT COUNT(*)::int FROM event_signals WHERE event_id = $1 AND signal_type = $2;

-- name: SetConfirmationCount :exec
UPDATE events SET confirmation_count = $2 WHERE id = $1;

-- name: SetInterestCount :exec
UPDATE events SET interest_count = $2 WHERE id = $1;

-- name: EventJoinPolicy :one
SELECT join_policy FROM events WHERE id = $1;

-- name: UpsertJoinRequest :exec
INSERT INTO event_join_requests (event_id, user_id, status, message, created_at_ms) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (event_id, user_id) DO UPDATE SET status = EXCLUDED.status, message = EXCLUDED.message;

-- name: EventOwnedBy :one
SELECT EXISTS (SELECT 1 FROM events WHERE id = $1 AND organizer_id = $2);

-- name: ReviewJoinRequest :execrows
UPDATE event_join_requests SET status = $3 WHERE event_id = $1 AND user_id = $2;
