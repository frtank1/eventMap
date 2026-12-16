-- Accounts, sessions, profile, feed, subscriptions, notifications, search, ratings, organizers.
-- Same statements as the Kotlin repositories; no ORDER BY where Kotlin had none.

-- name: UserByEmail :many
SELECT * FROM users WHERE email = $1;

-- name: UserByID :one
SELECT * FROM users WHERE id = $1;

-- name: UsersByIDs :many
SELECT * FROM users WHERE id = ANY(@ids::varchar[]);

-- name: CreateUser :exec
INSERT INTO users (id, email, name, password_hash, username) VALUES ($1, $2, $3, $4, $5);

-- name: SearchUsers :many
SELECT * FROM users WHERE lower(name) LIKE @pattern OR lower(username) LIKE @pattern LIMIT @lim;

-- name: UpdateUserProfile :execrows
UPDATE users SET
  name = CASE WHEN sqlc.narg(name)::varchar IS NULL THEN name ELSE sqlc.narg(name)::varchar END,
  bio  = CASE WHEN sqlc.narg(bio)::text IS NULL THEN bio ELSE sqlc.narg(bio)::text END
WHERE id = @id;

-- name: SaveInterests :execrows
UPDATE users SET interests = $2 WHERE id = $1;

-- name: SaveRefreshToken :exec
INSERT INTO refresh_tokens (token_hash, user_id, expires_at_ms) VALUES ($1, $2, $3);

-- name: FindRefreshToken :one
SELECT * FROM refresh_tokens WHERE token_hash = $1;

-- name: RevokeRefreshToken :exec
UPDATE refresh_tokens SET revoked = TRUE WHERE token_hash = $1;

-- name: OrganizerByID :one
SELECT * FROM organizers WHERE id = $1;

-- name: CountOrganizerEvents :one
SELECT count(*) FROM events WHERE organizer_id = $1;

-- name: SearchOrganizers :many
SELECT * FROM organizers WHERE lower(name) LIKE $1 LIMIT $2;

-- name: Subscribe :execrows
-- ON CONFLICT: a double tap is one subscription, never a 500 (Kotlin checked, then inserted).
INSERT INTO organizer_subscriptions (user_id, organizer_id, created_at_ms) VALUES ($1, $2, $3)
ON CONFLICT (user_id, organizer_id) DO NOTHING;

-- name: Unsubscribe :exec
DELETE FROM organizer_subscriptions WHERE user_id = $1 AND organizer_id = $2;

-- name: SyncSubscriberCount :exec
UPDATE organizers SET subscribers = (SELECT count(*) FROM organizer_subscriptions s WHERE s.organizer_id = $1)
WHERE organizers.id = $1;

-- name: SubscribedOrganizers :many
SELECT o.* FROM organizer_subscriptions s JOIN organizers o ON s.organizer_id = o.id WHERE s.user_id = $1;

-- name: CountSubscriptions :one
SELECT count(*) FROM organizer_subscriptions WHERE user_id = $1;

-- name: SubscribedOrganizerIDs :many
SELECT organizer_id FROM organizer_subscriptions WHERE user_id = $1;

-- name: SubscriptionRequestsFor :many
SELECT r.id, r.from_user_id, COALESCE(u.name, '')::varchar AS from_name, r.created_at_ms
FROM subscription_requests r LEFT JOIN users u ON r.from_user_id = u.id
WHERE r.target_user_id = $1 AND r.status = 'pending'
ORDER BY r.created_at_ms DESC;

-- name: RespondSubscriptionRequest :execrows
UPDATE subscription_requests SET status = $3 WHERE id = $1 AND target_user_id = $2 AND status = 'pending';

-- name: AddNotification :exec
INSERT INTO notifications (id, user_id, type, text, created_at_ms) VALUES ($1, $2, $3, $4, $5);

-- name: NotificationsFor :many
SELECT * FROM notifications WHERE user_id = $1 ORDER BY created_at_ms DESC LIMIT $2;

-- name: MarkNotificationsRead :exec
UPDATE notifications SET read = TRUE WHERE user_id = $1;

-- name: UpdateRating :execrows
UPDATE event_ratings SET value = $3, review = $4, tags = $5, created_at_ms = $6 WHERE event_id = $1 AND user_id = $2;

-- name: InsertRating :exec
INSERT INTO event_ratings (id, event_id, user_id, value, review, tags, created_at_ms) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: RatingID :one
SELECT id FROM event_ratings WHERE event_id = $1 AND user_id = $2;

-- name: RatingValues :many
SELECT value FROM event_ratings WHERE event_id = $1;

-- name: SetRatingCache :exec
UPDATE events SET rating_avg = $2, rating_count = $3 WHERE id = $1;

-- name: RatingsByEvent :many
SELECT r.*, COALESCE(u.name, '')::varchar AS author_name
FROM event_ratings r LEFT JOIN users u ON r.user_id = u.id
WHERE r.event_id = $1 ORDER BY r.created_at_ms DESC LIMIT $2;

-- name: SetAttendanceType :execrows
UPDATE attendance SET type = $3 WHERE user_id = $1 AND event_id = $2;

-- name: InsertAttendance :exec
INSERT INTO attendance (user_id, event_id, type) VALUES ($1, $2, $3);

-- name: RemoveAttendance :exec
DELETE FROM attendance WHERE user_id = $1 AND event_id = $2;

-- name: GetAttendance :one
SELECT user_id, event_id, type FROM attendance WHERE user_id = $1 AND event_id = $2;

-- name: AttendanceEventIDs :many
SELECT event_id FROM attendance WHERE user_id = $1 AND type = $2;

-- name: AttendanceUserIDs :many
SELECT user_id FROM attendance WHERE event_id = $1 AND type = $2;

-- name: CountGoing :one
SELECT (SELECT count(*) FROM attendance a WHERE a.event_id = $1 AND a.type = 'going')
     + (SELECT count(*) FROM tickets t WHERE t.event_id = $1 AND t.owner_user_id IS NULL AND t.status = 'active');

-- name: SetGoingCount :exec
UPDATE events SET going_count = $2 WHERE id = $1;

-- name: BusinessStatusByUser :one
SELECT status FROM business_accounts WHERE user_id = $1;
