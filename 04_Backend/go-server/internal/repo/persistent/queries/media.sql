-- Media, the database blob fallback, reels and Mux uploads.

-- name: InsertMedia :exec
INSERT INTO media (id, owner_user_id, url, content_type, kind, event_id, created_at_ms, provider, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: MediaByID :one
SELECT id, owner_user_id, url, content_type, kind, event_id, created_at_ms, provider, status, playback_id
FROM media WHERE id = $1;

-- name: MediaByIDForUpdate :one
SELECT id, owner_user_id, url, content_type, kind, event_id, created_at_ms, provider, status, playback_id
FROM media WHERE id = $1 FOR UPDATE;

-- name: MediaOfEvent :many
SELECT id, owner_user_id, url, content_type, kind, event_id, created_at_ms, provider, status, playback_id
FROM media WHERE event_id = $1 ORDER BY created_at_ms DESC, id;

-- name: EventCoverOwner :one
SELECT cover, organizer_id FROM events WHERE id = $1;

-- name: SaveBlob :exec
INSERT INTO media_blobs (key, content_type, bytes, size, created_at_ms) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (key) DO UPDATE SET content_type = EXCLUDED.content_type, bytes = EXCLUDED.bytes,
  size = EXCLUDED.size, created_at_ms = EXCLUDED.created_at_ms;

-- name: GetBlob :one
SELECT content_type, bytes FROM media_blobs WHERE key = $1;

-- name: CanViewEvent :one
-- Public events for everyone; otherwise the organizer, an approved request or an invitation not declined.
SELECT
  (e.visibility = 'public' AND e.kind <> 'private')
  OR (sqlc.arg(user_id)::text <> '' AND (
       e.organizer_id = sqlc.arg(user_id)::text
    OR EXISTS (SELECT 1 FROM event_join_requests r WHERE r.event_id = e.id AND r.user_id = sqlc.arg(user_id)::text AND r.status = 'approved')
    OR EXISTS (SELECT 1 FROM invitations i JOIN invitation_guests g ON g.invitation_id = i.id
               WHERE i.event_id = e.id AND g.user_id = sqlc.arg(user_id)::text AND (g.rsvp IS NULL OR g.rsvp <> 'no'))))
FROM events e WHERE e.id = sqlc.arg(event_id);

-- name: VideoFeed :many
SELECT v.id, v.event_id, COALESCE(e.title, '')::text AS event_title, COALESCE(u.name, '')::text AS author_name,
       v.caption, v.media_url, v.thumb_url, v.viewers, v.like_count,
       (sqlc.arg(viewer_id)::text <> '' AND EXISTS (SELECT 1 FROM video_likes l WHERE l.video_id = v.id AND l.user_id = sqlc.arg(viewer_id)::text)) AS liked,
       CASE WHEN v.category = '' THEN COALESCE(e.category, '') ELSE v.category END::text AS category,
       COALESCE(m.status, 'ready')::text AS status, v.media_id
FROM videos v
LEFT JOIN events e ON e.id = v.event_id
LEFT JOIN users u ON u.id = v.author_user_id
LEFT JOIN media m ON m.id = v.media_id
WHERE (v.event_id IS NULL OR (e.visibility = 'public' AND e.kind <> 'private'))
  AND (v.media_id IS NULL OR m.status = 'ready')
ORDER BY v.created_at_ms DESC, v.id
LIMIT 50;

-- name: InsertVideo :exec
INSERT INTO videos (id, author_user_id, event_id, media_url, thumb_url, caption, category, created_at_ms, media_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (id) DO NOTHING;

-- name: LockVideo :one
SELECT id FROM videos WHERE id = $1 FOR UPDATE;

-- name: VideoCaption :one
SELECT caption FROM videos WHERE id = $1;

-- name: UnlikeVideo :execrows
DELETE FROM video_likes WHERE video_id = $1 AND user_id = $2;

-- name: LikeVideo :execrows
INSERT INTO video_likes (video_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: AddVideoLikes :one
UPDATE videos SET like_count = like_count + $2 WHERE id = $1 RETURNING like_count;

-- name: LockUser :one
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- name: MuxUploadsSince :one
SELECT count(*) FROM media WHERE owner_user_id = $1 AND provider = 'mux' AND created_at_ms >= $2;

-- name: InsertMuxUpload :exec
INSERT INTO mux_uploads (media_id, created_at_ms) VALUES ($1, $2);

-- name: AttachMuxUpload :exec
UPDATE mux_uploads SET upload_id = $2 WHERE media_id = $1;

-- name: ConfirmMuxUpload :exec
UPDATE mux_uploads SET confirmed = TRUE WHERE media_id = $1;

-- name: MarkMediaProcessing :exec
UPDATE media SET status = 'processing' WHERE id = $1 AND status = 'uploading';

-- name: MuxUploadByMedia :one
SELECT media_id, upload_id, asset_id, confirmed FROM mux_uploads WHERE media_id = $1;

-- name: EventTitleCategory :one
SELECT title, category FROM events WHERE id = $1;

-- name: InsertWebhookEvent :execrows
INSERT INTO mux_webhook_events (id, received_at_ms) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: FindMuxUpload :many
SELECT media_id, asset_id FROM mux_uploads
WHERE media_id = sqlc.arg(media_id)::text OR upload_id = sqlc.arg(upload_id)::text OR asset_id = sqlc.arg(asset_id)::text
LIMIT 2;

-- name: SetMuxAsset :exec
UPDATE mux_uploads SET asset_id = $2 WHERE media_id = $1;

-- name: SetMuxError :exec
UPDATE mux_uploads SET error_code = $2 WHERE media_id = $1;

-- name: SetMediaStatus :exec
-- playback_id: kept unless set_playback; cleared when errored.
UPDATE media SET status = sqlc.arg(status)::text,
  playback_id = CASE WHEN sqlc.arg(status)::text = 'errored' THEN NULL
                     WHEN sqlc.arg(set_playback)::bool THEN sqlc.narg(playback_id)
                     ELSE playback_id END
WHERE id = sqlc.arg(id);
