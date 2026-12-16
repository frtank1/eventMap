-- Business accounts, pin animations, quests and XP: the Kotlin statements.

-- name: BusinessByUser :one
SELECT * FROM business_accounts WHERE user_id = $1;

-- name: BusinessByID :one
SELECT * FROM business_accounts WHERE id = $1;

-- name: InsertBusiness :exec
INSERT INTO business_accounts (id, user_id, bin, legal_name, brand_name, category, phone, social)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ReapplyBusiness :exec
UPDATE business_accounts SET bin = $2, legal_name = $3, brand_name = $4, category = $5, phone = $6, social = $7,
  status = 'pending', reject_reason = NULL
WHERE id = $1;

-- name: DeleteBusinessDocs :exec
DELETE FROM business_documents WHERE business_id = $1;

-- name: InsertBusinessDoc :exec
INSERT INTO business_documents (id, business_id, kind, file_url) VALUES ($1, $2, $3, $4);

-- name: ReviewBusiness :execrows
UPDATE business_accounts SET status = $2, reject_reason = $3 WHERE id = $1;

-- name: UpdateBusinessPin :exec
UPDATE business_accounts SET
  logo_url = COALESCE(sqlc.narg(logo_url)::varchar, logo_url),
  pin_color = COALESCE(sqlc.narg(pin_color)::varchar, pin_color),
  animation_id = COALESCE(sqlc.narg(animation_id)::varchar, animation_id)
WHERE id = @id;

-- name: AnimationsByCategory :many
SELECT * FROM pin_animations WHERE category = $1 AND is_active = TRUE;

-- name: AnimationByID :one
SELECT * FROM pin_animations WHERE id = $1;

-- name: AddAnimation :exec
INSERT INTO pin_animations (id, category, name, lottie_key) VALUES ($1, $2, $3, $4);

-- name: InsertQuest :exec
INSERT INTO quests (id, business_id, title, emoji, ordered_chain, starts_at, ends_at, prize_title, prize_count, participant_limit)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: InsertQuestPoint :exec
INSERT INTO quest_points (id, quest_id, ord, lat, lng, place_name, condition) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: QuestByID :one
SELECT q.*, COALESCE(b.brand_name, '')::varchar AS brand,
  (SELECT count(*) FROM quest_runs r WHERE r.quest_id = q.id AND r.finished_at_ms IS NOT NULL) AS finishers
FROM quests q LEFT JOIN business_accounts b ON b.id = q.business_id
WHERE q.id = $1;

-- name: QuestPoints :many
SELECT * FROM quest_points WHERE quest_id = $1 ORDER BY ord;

-- name: ActiveQuestIDs :many
SELECT id FROM quests WHERE status = 'active';

-- name: ActiveQuestIDsInBox :many
SELECT q.id FROM quests q
WHERE q.status = 'active' AND q.id IN (
  SELECT p.quest_id FROM quest_points p
  WHERE p.lat >= @sw_lat AND p.lat <= @ne_lat AND p.lng >= @sw_lng AND p.lng <= @ne_lng);

-- name: QuestRunOf :one
SELECT * FROM quest_runs WHERE quest_id = $1 AND user_id = $2;

-- name: QuestRunByID :one
SELECT * FROM quest_runs WHERE id = $1;

-- name: InsertQuestRun :execrows
INSERT INTO quest_runs (id, quest_id, user_id, started_at_ms) VALUES ($1, $2, $3, $4)
ON CONFLICT (quest_id, user_id) DO NOTHING;

-- name: CheckedPoints :many
SELECT point_id FROM quest_checkins WHERE run_id = $1;

-- name: InsertQuestCheckin :execrows
-- ON CONFLICT: a double tap checks a point once (Kotlin: a primary-key 500 on the second).
INSERT INTO quest_checkins (run_id, point_id, proof_type, media_url, created_at_ms) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (run_id, point_id) DO NOTHING;

-- name: CountQuestPoints :one
SELECT count(*) FROM quest_points WHERE quest_id = $1;

-- name: FinishQuestRun :exec
UPDATE quest_runs SET finished_at_ms = $2, prize_qr = $3 WHERE id = $1 AND finished_at_ms IS NULL;

-- name: ReviewQuest :execrows
UPDATE quests SET status = $2 WHERE id = $1;

-- name: AddXP :exec
INSERT INTO xp_events (id, user_id, source, source_id, amount) VALUES ($1, $2, $3, $4, $5);

-- Moderation lists of the admin console. Kotlin had no ORDER BY (heap order); oldest first here.
-- name: BusinessesByStatus :many
SELECT * FROM business_accounts WHERE status = $1 ORDER BY created_at, id LIMIT 200;

-- name: BusinessDocs :many
SELECT * FROM business_documents WHERE business_id = $1 ORDER BY id;

-- name: QuestIDsByStatus :many
SELECT id FROM quests WHERE status = $1 ORDER BY created_at, id LIMIT 200;
