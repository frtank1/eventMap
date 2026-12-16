-- Friends, shared locations and invitations: the Kotlin statements.

-- name: RequestFriend :execrows
-- ON CONFLICT: a request racing another one is "already" (Kotlin: a primary-key 500).
INSERT INTO friendships (user_a, user_b, requested_by) VALUES ($1, $2, $3)
ON CONFLICT (user_a, user_b) DO NOTHING;

-- name: AcceptFriend :execrows
UPDATE friendships SET status = 'accepted', accepted_at = now()
WHERE user_a = $1 AND user_b = $2 AND status = 'pending' AND requested_by <> @responder::varchar;

-- name: DeclineFriend :execrows
DELETE FROM friendships
WHERE user_a = $1 AND user_b = $2 AND status = 'pending' AND requested_by <> @responder::varchar;

-- name: FriendshipsOf :many
SELECT * FROM friendships WHERE user_a = @user_id::varchar OR user_b = @user_id::varchar;

-- name: AreFriends :one
SELECT EXISTS (SELECT 1 FROM friendships WHERE user_a = $1 AND user_b = $2 AND status = 'accepted');

-- name: ShareLocation :exec
INSERT INTO friend_locations (user_id, lat, lng, updated_at_ms) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET lat = EXCLUDED.lat, lng = EXCLUDED.lng, updated_at_ms = EXCLUDED.updated_at_ms;

-- name: StopSharing :exec
DELETE FROM friend_locations WHERE user_id = $1;

-- name: FriendLocations :many
SELECT l.user_id, COALESCE(u.name, '')::varchar AS name, l.lat, l.lng, l.updated_at_ms
FROM friend_locations l LEFT JOIN users u ON u.id = l.user_id
WHERE l.user_id = ANY(@ids::varchar[]) AND l.updated_at_ms >= @fresh_after;

-- name: InvitationIDsByEvent :many
SELECT id FROM invitations WHERE event_id = $1;

-- name: InvitationIDByToken :one
SELECT id FROM invitations WHERE link_token = $1;

-- name: InvitationByID :one
SELECT i.*, COALESCE(e.title, '')::varchar AS event_title
FROM invitations i LEFT JOIN events e ON e.id = i.event_id
WHERE i.id = $1;

-- name: InvitationGuests :many
SELECT * FROM invitation_guests WHERE invitation_id = $1;

-- name: InsertInvitation :exec
INSERT INTO invitations (id, event_id, template_id, link_token) VALUES ($1, $2, $3, $4);

-- name: InsertInvitationGuest :exec
INSERT INTO invitation_guests (id, invitation_id, user_id, guest_name, rsvp, plus_one, responded_at_ms)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: RsvpByUser :execrows
UPDATE invitation_guests SET rsvp = $3, plus_one = $4, responded_at_ms = $5
WHERE invitation_id = $1 AND user_id = $2;
