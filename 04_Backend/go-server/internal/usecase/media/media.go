// Package media is photo and video upload (presign → PUT → confirm), the database fallback store,
// reels («Сейчас») and Mux video with signed playback. Rules from the Kotlin MediaUseCases,
// MuxVideoService, MediaRoutes, VideoRoutes and the Mux repositories.
package media

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

const (
	MaxImageBytes = 8 * 1024 * 1024
	MaxVideoBytes = 64 * 1024 * 1024
	UploadTTL     = 15 * time.Minute
	MaxWebhook    = 256 * 1024
)

var imageTypes = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "image/gif": "gif", "image/heic": "heic"}
var videoTypes = map[string]string{"video/mp4": "mp4", "video/quicktime": "mov", "video/webm": "webm"}

// BlobTypeAllowed: the fallback store keeps only the presign whitelist (never html and the like).
func BlobTypeAllowed(t string) bool { return imageTypes[t] != "" || videoTypes[t] != "" }

type UseCase struct {
	Storage                             usecase.Storage
	Media                               usecase.MediaRepo
	Blobs                               usecase.BlobRepo
	Videos                              usecase.VideoRepo
	Events                              usecase.EventRepo
	Access                              usecase.MediaAccess
	Mux                                 usecase.MuxGateway
	Uploads                             usecase.MuxUploadRepo
	MuxOn                               bool   // VIDEO_PROVIDER=mux
	Secret                              string // signs fallback upload links (ADMIN_KEY, as in Kotlin)
	MaxVideosPerDay, MaxDurationSeconds int
	Now                                 func() time.Time
}

func fail(status int, code, msg string) error { return usecase.Fail(status, code, msg) }

// ---------- storage uploads ----------

type Presigned struct{ MediaID, UploadURL, PublicURL, Provider string }

// Presign: a storage upload link, or a Mux direct upload for video when Mux is on.
func (u *UseCase) Presign(ctx context.Context, userID, kind, contentType string, eventID *string, size *int64) (Presigned, error) {
	if kind == "video" && u.MuxOn {
		id, url, err := u.BeginMux(ctx, userID, eventID, contentType, size)
		return Presigned{id, url, "", "mux"}, err
	}
	var ext string
	switch kind {
	case "image":
		ext = imageTypes[contentType]
	case "video":
		ext = videoTypes[contentType]
	default:
		return Presigned{}, fail(422, "BAD_KIND", "kind: image | video")
	}
	if ext == "" {
		return Presigned{}, fail(422, "BAD_TYPE", "Неподдерживаемый content-type для "+kind)
	}
	id := uuid.NewString()
	key := kind + "/" + userID + "/" + id + "." + ext
	return Presigned{id, u.Storage.PresignPut(key, contentType), u.Storage.PublicURL(key), "storage"}, nil
}

// SignUpload / ValidUpload: HMAC-SHA256(key|exp) for the fallback PUT link, valid until exp.
func SignUpload(key string, expMs int64, secret string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(key + "|" + strconv.FormatInt(expMs, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

func (u *UseCase) ValidUpload(key string, expMs int64, sig string) bool {
	return key != "" && expMs > u.Now().UnixMilli() &&
		subtle.ConstantTimeCompare([]byte(SignUpload(key, expMs, u.Secret)), []byte(strings.ToLower(sig))) == 1
}

// UploadLimit: video/ keys take up to 64 MB, the rest 8 MB.
func UploadLimit(key string) int64 {
	if strings.HasPrefix(key, "video/") {
		return MaxVideoBytes
	}
	return MaxImageBytes
}

func (u *UseCase) SaveBlob(ctx context.Context, key, contentType string, data []byte) error {
	if !BlobTypeAllowed(contentType) {
		return fail(422, "BAD_TYPE", "Неподдерживаемый content-type")
	}
	return u.Blobs.Save(ctx, key, contentType, data)
}

func (u *UseCase) Blob(ctx context.Context, key string) (string, []byte, bool, error) {
	return u.Blobs.Get(ctx, key)
}

// Confirm records an uploaded file. Mux ids go through the Mux upload; a storage video while
// Mux is on is refused.
func (u *UseCase) Confirm(ctx context.Context, userID, mediaID, url, contentType, kind string, eventID *string) (entity.Media, bool, error) {
	if strings.HasPrefix(mediaID, "mux-") {
		if kind != "video" {
			return entity.Media{}, true, fail(422, "BAD_REQUEST", "Ожидается видео")
		}
		if err := u.requireEvent(ctx, eventID, userID); err != nil {
			return entity.Media{}, true, err
		}
		m, err := u.Uploads.Confirm(ctx, mediaID, userID, *eventID, contentType)
		if err != nil {
			return entity.Media{}, true, err
		}
		return u.Mux.Playback(m), true, nil
	}
	if kind == "video" && u.MuxOn {
		return entity.Media{}, true, fail(422, "BAD_REQUEST", "Требуется загрузка через видеосервис")
	}
	// The link must be the one presign gave this user for this id: Kotlin stored any URL a client sent.
	if url != u.uploadedURL(userID, mediaID, contentType, kind) {
		return entity.Media{}, false, fail(422, "BAD_URL", "Файл загружен не через хранилище EventMap")
	}
	m, err := u.Media.Create(ctx, entity.Media{ID: mediaID, OwnerUserID: userID, URL: url, ContentType: contentType, Kind: kind,
		EventID: eventID, CreatedAt: u.Now().UnixMilli(), Provider: "storage", Status: "ready"})
	if errors.Is(err, usecase.ErrConflict) {
		// Kotlin: a primary-key 500.
		return m, false, fail(409, "ALREADY_CONFIRMED", "Медиа уже сохранено")
	}
	return m, false, err
}

// ---------- viewing ----------

func (u *UseCase) requireEvent(ctx context.Context, eventID *string, viewer string) error {
	if eventID == nil || textx.IsBlank(*eventID) {
		return fail(422, "BAD_REQUEST", "Сначала выберите событие для ролика")
	}
	ok, err := u.Access.CanView(ctx, *eventID, viewer)
	if err != nil {
		return err
	}
	if !ok {
		return fail(403, "MEDIA_FORBIDDEN", "Событие недоступно")
	}
	return nil
}

// Get: once attached, access follows the event; unattached media only for the owner.
func (u *UseCase) Get(ctx context.Context, id, viewer string) (entity.Media, error) {
	m, err := u.Media.ByID(ctx, id)
	if err != nil {
		return entity.Media{}, err
	}
	if m == nil {
		return entity.Media{}, fail(404, "MEDIA_NOT_FOUND", "Медиа не найдено")
	}
	if m.EventID != nil {
		if err := u.requireEvent(ctx, m.EventID, viewer); err != nil {
			return entity.Media{}, err
		}
	} else if viewer != m.OwnerUserID {
		return entity.Media{}, fail(403, "MEDIA_FORBIDDEN", "Нет доступа к медиа")
	}
	return u.Mux.Playback(*m), nil
}

// EventMedia: what the viewer may see; uploads still in progress only for their owner.
func (u *UseCase) EventMedia(ctx context.Context, eventID, viewer string) ([]entity.Media, error) {
	if err := u.requireEvent(ctx, &eventID, viewer); err != nil {
		return nil, err
	}
	all, err := u.Media.ByEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	out := []entity.Media{}
	for _, m := range all {
		if m.Status != "uploading" || (viewer != "" && m.OwnerUserID == viewer) {
			out = append(out, u.Mux.Playback(m))
		}
	}
	return out, nil
}

// ---------- reels ----------

func (u *UseCase) Feed(ctx context.Context, viewer string) ([]entity.Video, error) {
	list, err := u.Videos.FeedNow(ctx, viewer)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i], err = u.decorate(ctx, list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (u *UseCase) decorate(ctx context.Context, v entity.Video) (entity.Video, error) {
	if v.MediaID == nil {
		return v, nil
	}
	m, err := u.Media.ByID(ctx, *v.MediaID)
	if err != nil {
		return v, err
	}
	if m == nil {
		v.MediaURL, v.Thumb, v.Status = "", nil, "errored"
		return v, nil
	}
	p := u.Mux.Playback(*m)
	v.MediaURL, v.Thumb, v.Status = p.URL, p.ThumbnailURL, p.Status
	return v, nil
}

func (u *UseCase) React(ctx context.Context, videoID, userID string) (*int, error) {
	return u.Videos.ToggleReaction(ctx, videoID, userID)
}

// CreateVideo publishes a reel. A Mux upload id goes through Mux; with Mux on, a bare URL is refused
// (an old app); otherwise the URL from the storage upload is taken as is.
// It returns the video and whether the answer is a Mux one (201 when ready, 202 while processing).
func (u *UseCase) CreateVideo(ctx context.Context, authorID string, eventID *string, mediaURL string, thumb *string,
	caption, category string, mediaID *string) (entity.Video, bool, error) {
	if mediaID != nil && strings.HasPrefix(*mediaID, "mux-") {
		v, err := u.publishMux(ctx, *mediaID, authorID, eventID, caption)
		return v, true, err
	}
	if u.MuxOn {
		return entity.Video{}, true, fail(422, "BAD_REQUEST", "Обновите приложение: требуется mediaId загрузки Mux")
	}
	if textx.IsBlank(mediaURL) {
		return entity.Video{}, false, fail(400, "BAD_REQUEST", "mediaUrl обязателен")
	}
	caption = strings.TrimSpace(caption)
	// Kotlin lets the database refuse these with a 500.
	if textx.Len16(caption) > 500 || len(mediaURL) > 1024 || (thumb != nil && len(*thumb) > 1024) {
		return entity.Video{}, false, fail(400, "BAD_REQUEST", "Слишком длинная подпись или ссылка")
	}
	// The reel and its poster must be this author's own uploads to our storage (Kotlin took any URL).
	if !u.ownUpload(authorID, mediaURL, "video") || (thumb != nil && !u.ownUpload(authorID, *thumb, "image", "video")) {
		return entity.Video{}, false, fail(422, "BAD_URL", "Файл загружен не через хранилище EventMap")
	}
	cat := category
	var stored *string
	if eventID != nil && !textx.IsBlank(*eventID) {
		e, err := u.Events.ByID(ctx, *eventID)
		if err != nil {
			return entity.Video{}, false, err
		}
		if e == nil {
			return entity.Video{}, false, fail(404, "EVENT_NOT_FOUND", "Событие не найдено")
		}
		if textx.IsBlank(cat) {
			cat = e.Category
		}
		stored = eventID
	}
	if textx.Len16(cat) > 64 {
		return entity.Video{}, false, fail(400, "BAD_REQUEST", "Слишком длинная категория")
	}
	id := uuid.NewString()
	if err := u.Videos.Create(ctx, id, authorID, stored, mediaURL, thumb, caption, cat); err != nil {
		return entity.Video{}, false, err
	}
	v := entity.Video{ID: id, Caption: caption, MediaURL: mediaURL, Thumb: thumb, Category: cat, Status: "ready"}
	if stored != nil {
		v.EventID = *stored // a blank event id is dropped, as in Kotlin
	}
	if v.Thumb == nil {
		v.Thumb = &v.MediaURL
	}
	return v, false, nil
}

// ---------- Mux ----------

// BeginMux reserves a quota slot, stores the upload, then asks Mux for a direct-upload URL
// (stored first: a fast webhook can arrive before Mux answers).
func (u *UseCase) BeginMux(ctx context.Context, owner string, eventID *string, contentType string, size *int64) (string, string, error) {
	if !u.MuxOn || !u.Mux.Configured() {
		return "", "", fail(503, "VIDEO_OFF", "Видеосервис не настроен")
	}
	if videoTypes[contentType] == "" || size == nil || *size < 1 || *size > MaxVideoBytes {
		return "", "", fail(422, "BAD_REQUEST", "Выберите видео до 64 МБ")
	}
	if err := u.requireEvent(ctx, eventID, owner); err != nil {
		return "", "", err
	}
	id := "mux-" + uuid.NewString()
	if err := u.Uploads.Reserve(ctx, id, owner, *eventID, contentType, u.MaxVideosPerDay, u.Now().UnixMilli()); err != nil {
		return "", "", err
	}
	remote, err := u.Mux.CreateUpload(ctx, id)
	if err != nil {
		return "", "", err
	}
	if err := u.Uploads.AttachUpload(ctx, id, remote.ID); err != nil {
		return "", "", err
	}
	return id, remote.URL, nil
}

func (u *UseCase) publishMux(ctx context.Context, id, owner string, eventID *string, caption string) (entity.Video, error) {
	if err := u.requireEvent(ctx, eventID, owner); err != nil {
		return entity.Video{}, err
	}
	if textx.Len16(caption) > 500 {
		return entity.Video{}, fail(422, "BAD_REQUEST", "Подпись не длиннее 500 символов")
	}
	v, err := u.Uploads.Publish(ctx, id, owner, *eventID, strings.TrimSpace(caption), u.Now().UnixMilli())
	if err != nil {
		return entity.Video{}, err
	}
	return u.decorate(ctx, v)
}

// Webhook verifies the raw body, then applies the delivery once.
func (u *UseCase) Webhook(ctx context.Context, body []byte, signature string) error {
	e, err := u.Mux.VerifyWebhook(body, signature)
	if err != nil {
		return err
	}
	return u.Uploads.Apply(ctx, e, func(current string) (string, *string) {
		next := NextStatus(current, e, u.MaxDurationSeconds)
		if next != "errored" {
			return next, nil
		}
		code := "PROCESSING_FAILED"
		if e.Duration != nil && *e.Duration > float64(u.MaxDurationSeconds) {
			code = "DURATION_LIMIT"
		}
		return next, &code
	}, u.Now().UnixMilli())
}

// NextStatus is the upload state machine: a deleted or failed asset never comes back to life,
// a ready asset needs a signed playback id and a duration within the limit.
func NextStatus(current string, e entity.MuxEvent, maxDuration int) string {
	switch {
	case current == "errored":
		return current
	case e.Type == "video.asset.deleted" || e.Type == "video.asset.errored":
		return "errored"
	case e.Type == "video.asset.ready":
		d := e.Duration
		if e.PlaybackID == nil || textx.IsBlank(*e.PlaybackID) || d == nil || math.IsNaN(*d) || math.IsInf(*d, 0) ||
			*d <= 0 || *d > float64(maxDuration) {
			return "errored"
		}
		return "ready"
	case current == "ready":
		return current
	case e.Type == "video.upload.errored" || e.Type == "video.upload.cancelled" || e.Type == "video.upload.timed_out":
		return "errored"
	case e.Type == "video.upload.asset_created":
		return "processing"
	}
	return current
}

// uploadedURL is the public link presign gave userID for mediaID, or "" for an unknown kind or type.
func (u *UseCase) uploadedURL(userID, mediaID, contentType, kind string) string {
	ext := map[string]map[string]string{"image": imageTypes, "video": videoTypes}[kind][contentType]
	if ext == "" || mediaID == "" || strings.ContainsAny(mediaID, "/?#") {
		return ""
	}
	return u.Storage.PublicURL(kind + "/" + userID + "/" + mediaID + "." + ext)
}

// ownUpload: url is a file userID uploaded to our storage under one of kinds.
func (u *UseCase) ownUpload(userID, url string, kinds ...string) bool {
	for _, kind := range kinds {
		prefix := u.Storage.PublicURL(kind + "/" + userID + "/")
		if rest, ok := strings.CutPrefix(url, prefix); ok && rest != "" && !strings.ContainsAny(rest, "/?#") {
			return true
		}
	}
	return false
}
