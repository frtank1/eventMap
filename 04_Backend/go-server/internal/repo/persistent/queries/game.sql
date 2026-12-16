-- Game profile, missions, districts, leaderboards and time capsules.

-- name: XPTotal :one
SELECT COALESCE(sum(amount), 0)::bigint FROM xp_events WHERE user_id = $1;

-- name: XPTotals :many
SELECT user_id, COALESCE(sum(amount), 0)::bigint AS total FROM xp_events
WHERE user_id = ANY(@ids::varchar[]) GROUP BY user_id;

-- name: XPTop :many
-- user_id breaks ties: Kotlin left their order to the planner.
SELECT x.user_id, u.name, COALESCE(sum(x.amount), 0)::bigint AS total
FROM xp_events x JOIN users u ON u.id = x.user_id
GROUP BY x.user_id, u.name
ORDER BY total DESC, x.user_id
LIMIT $1;

-- name: BadgesOf :many
SELECT b.code, b.title, b.emoji FROM user_badges ub JOIN badges b ON b.id = ub.badge_id WHERE ub.user_id = $1;

-- name: ActiveMissions :many
SELECT id, kind, progress, target, reward_xp, multiplier FROM missions WHERE user_id = $1 AND status = 'active';

-- name: CountDistricts :one
SELECT count(*) FROM districts;

-- name: VisitedDistrictIDs :many
SELECT district_id FROM district_visits WHERE user_id = $1;

-- name: DistrictLeaderboard :many
SELECT d.id, d.name, count(v.user_id) AS visits
FROM district_visits v JOIN districts d ON d.id = v.district_id
GROUP BY d.id, d.name
ORDER BY visits DESC, d.id
LIMIT 10;

-- name: InsertCapsule :exec
INSERT INTO time_capsules (id, owner_id, lat, lng, media_url, body_text, recipient_type, recipient_id, opens_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: CapsuleByID :one
SELECT * FROM time_capsules WHERE id = $1;

-- name: CapsulesFor :many
SELECT * FROM time_capsules
WHERE (recipient_id = @user_id::varchar OR owner_id = @user_id::varchar OR recipient_type = 'public')
  AND (NOT @boxed::bool OR (lat >= @sw_lat AND lat <= @ne_lat AND lng >= @sw_lng AND lng <= @ne_lng));

-- name: MarkCapsuleOpened :exec
UPDATE time_capsules SET opened_at = now(), opened_by = $2 WHERE id = $1 AND opened_at IS NULL;
