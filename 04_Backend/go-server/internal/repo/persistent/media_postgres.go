package persistent

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

var (
	_ usecase.MediaRepo     = mediaRepo{}
	_ usecase.BlobRepo      = blobRepo{}
	_ usecase.VideoRepo     = videoRepo{}
	_ usecase.MediaAccess   = mediaAccess{}
	_ usecase.MuxUploadRepo = muxUploads{}
)

func (r *EventRepo) Media() usecase.MediaRepo          { return mediaRepo{r} }
func (r *EventRepo) Blobs() usecase.BlobRepo           { return blobRepo{r} }
func (r *EventRepo) Videos() usecase.VideoRepo         { return videoRepo{r} }
func (r *EventRepo) MediaAccess() usecase.MediaAccess  { return mediaAccess{r} }
func (r *EventRepo) MuxUploads() usecase.MuxUploadRepo { return muxUploads{r} }

func duplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func mediaOf(m dbq.Medium) entity.Media {
	return entity.Media{ID: m.ID, OwnerUserID: m.OwnerUserID, URL: m.Url, ContentType: m.ContentType, Kind: m.Kind,
		EventID: m.EventID, CreatedAt: m.CreatedAtMs, Provider: m.Provider, Status: m.Status, PlaybackID: m.PlaybackID}
}

type mediaRepo struct{ r *EventRepo }

func (s mediaRepo) Create(ctx context.Context, m entity.Media) (entity.Media, error) {
	err := s.r.Q.InsertMedia(ctx, dbq.InsertMediaParams{ID: m.ID, OwnerUserID: m.OwnerUserID, Url: m.URL, ContentType: m.ContentType,
		Kind: m.Kind, EventID: m.EventID, CreatedAtMs: m.CreatedAt, Provider: m.Provider, Status: m.Status})
	if duplicate(err) {
		return m, usecase.ErrConflict
	}
	return m, err
}

func (s mediaRepo) ByID(ctx context.Context, id string) (*entity.Media, error) {
	m, err := s.r.Q.MediaByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := mediaOf(m)
	return &out, nil
}

// ByEvent: the creation form uploads the cover before the event exists, so its event_id is null;
// events.cover is the link. The cover counts only as a ready image of the organizer.
func (s mediaRepo) ByEvent(ctx context.Context, eventID string) ([]entity.Media, error) {
	rows, err := s.r.Q.MediaOfEvent(ctx, &eventID)
	if err != nil {
		return nil, err
	}
	out := []entity.Media{}
	ev, err := s.r.Q.EventCoverOwner(ctx, eventID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if ev.Cover != nil {
		c, err := s.ByID(ctx, *ev.Cover)
		if err != nil {
			return nil, err
		}
		if c != nil && c.Kind == "image" && c.Status == "ready" && ev.OrganizerID != nil && c.OwnerUserID == *ev.OrganizerID &&
			(c.EventID == nil || *c.EventID == eventID) {
			out = append(out, *c)
		}
	}
	for _, m := range rows {
		if len(out) > 0 && out[0].ID == m.ID {
			continue
		}
		out = append(out, mediaOf(m))
	}
	return out, nil
}

type blobRepo struct{ r *EventRepo }

func (b blobRepo) Save(ctx context.Context, key, contentType string, data []byte) error {
	return b.r.Q.SaveBlob(ctx, dbq.SaveBlobParams{Key: key, ContentType: contentType, Bytes: data, Size: int32(len(data)),
		CreatedAtMs: time.Now().UnixMilli()})
}

func (b blobRepo) Get(ctx context.Context, key string) (string, []byte, bool, error) {
	row, err := b.r.Q.GetBlob(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, nil
	}
	return row.ContentType, row.Bytes, err == nil, err
}

type mediaAccess struct{ r *EventRepo }

func (a mediaAccess) CanView(ctx context.Context, eventID, userID string) (bool, error) {
	ok, err := a.r.Q.CanViewEvent(ctx, dbq.CanViewEventParams{UserID: userID, EventID: eventID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok != nil && *ok, err
}

type videoRepo struct{ r *EventRepo }

func (v videoRepo) FeedNow(ctx context.Context, viewer string) ([]entity.Video, error) {
	rows, err := v.r.Q.VideoFeed(ctx, viewer)
	out := make([]entity.Video, len(rows))
	for i, x := range rows {
		thumb := x.ThumbUrl
		if thumb == nil {
			thumb = &rows[i].MediaUrl
		}
		ev := ""
		if x.EventID != nil {
			ev = *x.EventID
		}
		out[i] = entity.Video{ID: x.ID, EventID: ev, EventTitle: x.EventTitle, AuthorName: x.AuthorName, Caption: x.Caption,
			MediaURL: x.MediaUrl, Thumb: thumb, Viewers: int(x.Viewers), Likes: int(x.LikeCount), Liked: x.Liked != nil && *x.Liked,
			Category: x.Category, Status: x.Status, MediaID: x.MediaID}
	}
	return out, err
}

func (v videoRepo) Create(ctx context.Context, id, author string, eventID *string, url string, thumb *string, caption, category string) error {
	return v.r.Q.InsertVideo(ctx, dbq.InsertVideoParams{ID: id, AuthorUserID: author, EventID: eventID, MediaUrl: url, ThumbUrl: thumb,
		Caption: caption, Category: category, CreatedAtMs: time.Now().UnixMilli()})
}

// ToggleReaction runs in one transaction with the video row locked, so a double tap counts once
// (Kotlin could insert the same like twice and fail on the key).
func (v videoRepo) ToggleReaction(ctx context.Context, videoID, userID string) (*int, error) {
	var count *int
	err := pgx.BeginFunc(ctx, v.r.Pool, func(tx pgx.Tx) error {
		q := v.r.Q.WithTx(tx)
		if _, err := q.LockVideo(ctx, videoID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		delta := int32(-1)
		n, err := q.UnlikeVideo(ctx, dbq.UnlikeVideoParams{VideoID: videoID, UserID: userID})
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := q.LikeVideo(ctx, dbq.LikeVideoParams{VideoID: videoID, UserID: userID}); err != nil {
				return err
			}
			delta = 1
		}
		c, err := q.AddVideoLikes(ctx, dbq.AddVideoLikesParams{ID: videoID, LikeCount: delta})
		n32 := int(c)
		count = &n32
		return err
	})
	return count, err
}

// ---------- Mux uploads ----------

type muxUploads struct{ r *EventRepo }

func (m muxUploads) Reserve(ctx context.Context, id, owner, eventID, contentType string, limit int, now int64) error {
	return pgx.BeginFunc(ctx, m.r.Pool, func(tx pgx.Tx) error {
		q := m.r.Q.WithTx(tx)
		// The owner row lock serializes quota checks of one user across instances.
		if _, err := q.LockUser(ctx, owner); errors.Is(err, pgx.ErrNoRows) {
			return usecase.Fail(401, "UNAUTHORIZED", "Нужен действующий аккаунт")
		} else if err != nil {
			return err
		}
		n, err := q.MuxUploadsSince(ctx, dbq.MuxUploadsSinceParams{OwnerUserID: owner, CreatedAtMs: now - 86_400_000})
		if err != nil {
			return err
		}
		if n >= int64(limit) {
			return usecase.Fail(429, "VIDEO_LIMIT", "Лимит загрузок за 24 часа исчерпан")
		}
		if err := q.InsertMedia(ctx, dbq.InsertMediaParams{ID: id, OwnerUserID: owner, EventID: &eventID, ContentType: contentType,
			Kind: "video", Provider: "mux", Status: "uploading", CreatedAtMs: now}); err != nil {
			return err
		}
		return q.InsertMuxUpload(ctx, dbq.InsertMuxUploadParams{MediaID: id, CreatedAtMs: now})
	})
}

func (m muxUploads) AttachUpload(ctx context.Context, id, uploadID string) error {
	return m.r.Q.AttachMuxUpload(ctx, dbq.AttachMuxUploadParams{MediaID: id, UploadID: &uploadID})
}

func owned(ctx context.Context, q *dbq.Queries, id, owner, eventID string) (dbq.Medium, error) {
	row, err := q.MediaByIDForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, usecase.Fail(404, "MEDIA_NOT_FOUND", "Медиа не найдено")
	}
	if err != nil {
		return row, err
	}
	if row.Provider != "mux" || row.OwnerUserID != owner || row.EventID == nil || *row.EventID != eventID {
		return row, usecase.Fail(403, "MEDIA_FORBIDDEN", "Загрузка принадлежит другому автору или событию")
	}
	return row, nil
}

func (m muxUploads) Confirm(ctx context.Context, id, owner, eventID, contentType string) (entity.Media, error) {
	var out entity.Media
	err := pgx.BeginFunc(ctx, m.r.Pool, func(tx pgx.Tx) error {
		q := m.r.Q.WithTx(tx)
		row, err := owned(ctx, q, id, owner, eventID)
		if err != nil {
			return err
		}
		if row.ContentType != contentType {
			return usecase.Fail(422, "BAD_REQUEST", "Тип файла не совпадает")
		}
		if err := q.ConfirmMuxUpload(ctx, id); err != nil {
			return err
		}
		if err := q.MarkMediaProcessing(ctx, id); err != nil {
			return err
		}
		row, err = q.MediaByID(ctx, id)
		out = mediaOf(row)
		out.URL = ""
		return err
	})
	return out, err
}

func (m muxUploads) Publish(ctx context.Context, id, owner, eventID, caption string, now int64) (entity.Video, error) {
	var out entity.Video
	err := pgx.BeginFunc(ctx, m.r.Pool, func(tx pgx.Tx) error {
		q := m.r.Q.WithTx(tx)
		row, err := owned(ctx, q, id, owner, eventID)
		if err != nil {
			return err
		}
		up, err := q.MuxUploadByMedia(ctx, id)
		if err != nil {
			return err
		}
		if !up.Confirmed {
			return usecase.Fail(409, "UPLOAD_INCOMPLETE", "Сначала завершите загрузку")
		}
		if row.Status == "errored" {
			return usecase.Fail(422, "VIDEO_ERRORED", "Не удалось обработать ролик. Загрузите другой файл")
		}
		ev, err := q.EventTitleCategory(ctx, eventID)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.Fail(404, "EVENT_NOT_FOUND", "Событие не найдено")
		}
		if err != nil {
			return err
		}
		// The media row lock makes retried and concurrent publishes idempotent.
		if err := q.InsertVideo(ctx, dbq.InsertVideoParams{ID: id, AuthorUserID: owner, EventID: &eventID, MediaID: &id,
			Caption: caption, Category: ev.Category, CreatedAtMs: now}); err != nil {
			return err
		}
		published, err := q.VideoCaption(ctx, id)
		mid := id
		out = entity.Video{ID: id, EventID: eventID, EventTitle: ev.Title, Caption: published, Category: ev.Category,
			Status: row.Status, MediaID: &mid}
		return err
	})
	return out, err
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (m muxUploads) Apply(ctx context.Context, e entity.MuxEvent, next func(string) (string, *string), now int64) error {
	return pgx.BeginFunc(ctx, m.r.Pool, func(tx pgx.Tx) error {
		q := m.r.Q.WithTx(tx)
		if n, err := q.InsertWebhookEvent(ctx, dbq.InsertWebhookEventParams{ID: e.ID, ReceivedAtMs: now}); err != nil || n == 0 {
			return err // a repeated delivery changes nothing
		}
		found, err := q.FindMuxUpload(ctx, dbq.FindMuxUploadParams{MediaID: strOr(e.MediaID), UploadID: strOr(e.UploadID), AssetID: strOr(e.AssetID)})
		if err != nil || len(found) != 1 {
			return err // other assets of this Mux environment are ignored on purpose
		}
		id, known := found[0].MediaID, found[0].AssetID
		row, err := q.MediaByIDForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if known != nil && e.AssetID != nil && *known != *e.AssetID {
			return nil
		}
		if e.AssetID != nil {
			if err := q.SetMuxAsset(ctx, dbq.SetMuxAssetParams{MediaID: id, AssetID: e.AssetID}); err != nil {
				return err
			}
		}
		status, code := next(row.Status)
		if err := q.SetMediaStatus(ctx, dbq.SetMediaStatusParams{ID: id, Status: status,
			SetPlayback: status == "ready" && e.Type == "video.asset.ready", PlaybackID: e.PlaybackID}); err != nil {
			return err
		}
		if code != nil {
			return q.SetMuxError(ctx, dbq.SetMuxErrorParams{MediaID: id, ErrorCode: code})
		}
		return nil
	})
}
