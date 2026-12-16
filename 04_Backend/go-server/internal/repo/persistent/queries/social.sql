-- Comments, likes, reminders and tickets: the Kotlin statements.

-- name: CommentsByEvent :many
SELECT c.*, COALESCE(u.name, '')::varchar AS author_name
FROM event_comments c LEFT JOIN users u ON c.author_id = u.id
WHERE c.event_id = $1 ORDER BY c.created_at_ms DESC;

-- name: LikedCommentIDs :many
SELECT comment_id FROM comment_likes WHERE user_id = $1;

-- name: AddComment :exec
INSERT INTO event_comments (id, event_id, author_id, parent_id, body, created_at_ms) VALUES ($1, $2, $3, $4, $5, $6);

-- name: UserName :one
SELECT name FROM users WHERE id = $1;

-- name: CommentLikeCountForUpdate :one
SELECT like_count FROM event_comments WHERE id = $1 FOR UPDATE;

-- name: Unlike :execrows
DELETE FROM comment_likes WHERE comment_id = $1 AND user_id = $2;

-- name: Like :exec
INSERT INTO comment_likes (comment_id, user_id) VALUES ($1, $2);

-- name: AddLikeCount :exec
UPDATE event_comments SET like_count = like_count + $2 WHERE id = $1;

-- name: ReminderExists :one
SELECT EXISTS (SELECT 1 FROM reminders WHERE user_id = $1 AND event_id = $2);

-- name: DeleteReminder :execrows
DELETE FROM reminders WHERE user_id = $1 AND event_id = $2;

-- name: AddReminder :exec
INSERT INTO reminders (user_id, event_id, source) VALUES ($1, $2, $3);

-- name: CreateOrder :exec
INSERT INTO ticket_orders (id, event_id, buyer_id, qty, amount, currency, provider, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'paid');

-- name: CreateTicket :exec
INSERT INTO tickets (id, order_id, event_id, owner_user_id, qr_secret) VALUES ($1, $2, $3, $4, $5);

-- name: TicketsOf :many
SELECT t.*, COALESCE(e.title, '')::varchar AS event_title
FROM tickets t LEFT JOIN events e ON t.event_id = e.id WHERE t.owner_user_id = $1;

-- name: TicketByID :one
SELECT t.*, COALESCE(e.title, '')::varchar AS event_title
FROM tickets t LEFT JOIN events e ON t.event_id = e.id WHERE t.id = $1;

-- name: UseTicket :execrows
-- One statement: two scanners of one QR cannot both let a guest in.
UPDATE tickets SET status = 'used' WHERE id = $1 AND qr_secret = $2 AND status = 'active';
