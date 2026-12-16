-- name: InsertMapReport :exec
INSERT INTO map_reports (id, kind, lat, lng, building_id, place_title, shown_address, comment, contact,
  data_release, status, created_at_ms)
VALUES (@id, @kind, @lat, @lng, @building_id, @place_title, @shown_address, @comment, @contact,
  @data_release, 'open', @created_at_ms);

-- name: MapReportsAsc :many
SELECT * FROM map_reports WHERE status = $1 ORDER BY created_at_ms ASC LIMIT @lim;

-- name: MapReportsDesc :many
SELECT * FROM map_reports WHERE status = $1 ORDER BY created_at_ms DESC LIMIT @lim;

-- name: ResolveMapReport :execrows
-- The contact is needed only while the report is open.
UPDATE map_reports SET status = @status, resolution = @resolution, resolved_at_ms = @resolved_at_ms, contact = NULL
WHERE id = @id AND status = 'open';

-- name: MapReportByID :one
SELECT * FROM map_reports WHERE id = $1;

-- name: VenuePlan :one
SELECT * FROM venue_plans WHERE building_id = $1;

-- name: VenuePlanForUpdate :one
SELECT * FROM venue_plans WHERE building_id = $1 FOR UPDATE;

-- name: VenuePublished :one
SELECT published_json FROM venue_plans WHERE building_id = $1;

-- name: VenueSummaries :many
SELECT building_id, building_name, edit_version FROM venue_plans ORDER BY building_id LIMIT 500;

-- name: VenueHistory :many
SELECT revision, published_at_ms FROM venue_revisions WHERE building_id = $1
ORDER BY published_at_ms DESC, revision DESC LIMIT 20;

-- name: InsertVenueBase :exec
INSERT INTO venue_plans (building_id, edit_version, building_name, draft_json, published_json, updated_at_ms)
VALUES ($1, 0, $2, $3, $3, $4) ON CONFLICT DO NOTHING;

-- name: SaveVenueDraft :exec
UPDATE venue_plans SET draft_json = $2, building_name = $3, edit_version = $4, updated_at_ms = $5
WHERE building_id = $1;

-- name: InsertVenueRevision :exec
INSERT INTO venue_revisions (revision, building_id, document_json, published_at_ms) VALUES ($1, $2, $3, $4);

-- name: PublishVenue :exec
UPDATE venue_plans SET published_json = $2, edit_version = $3, updated_at_ms = $4 WHERE building_id = $1;

-- name: VenueRevision :one
SELECT document_json FROM venue_revisions WHERE building_id = $1 AND revision = $2;
