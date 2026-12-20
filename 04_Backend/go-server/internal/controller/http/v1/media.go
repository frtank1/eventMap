package v1

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/controller/http/middleware"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/media"
)

// Media: uploads, the fallback file store, reels and the Mux webhook.
type Media struct{ UC *media.UseCase }

type MediaDto struct {
	ID           string  `json:"id"`
	URL          string  `json:"url"`
	ContentType  string  `json:"contentType"`
	Kind         string  `json:"kind"`
	EventID      *string `json:"eventId" kdef:"null"`
	CreatedAt    int64   `json:"createdAt" kdef:"0"`
	Provider     string  `json:"provider" kdef:"storage"`
	Status       string  `json:"status" kdef:"ready"`
	ThumbnailURL *string `json:"thumbnailUrl" kdef:"null"`
}

func toMediaDto(m entity.Media) MediaDto {
	return MediaDto{m.ID, m.URL, m.ContentType, m.Kind, m.EventID, m.CreatedAt, m.Provider, m.Status, m.ThumbnailURL}
}

type VideoDto struct {
	ID         string  `json:"id"`
	EventID    string  `json:"eventId"`
	EventTitle string  `json:"eventTitle" kdef:""`
	AuthorName string  `json:"authorName" kdef:""`
	Caption    string  `json:"caption" kdef:""`
	MediaURL   string  `json:"mediaUrl" kdef:""`
	Thumb      *string `json:"thumb" kdef:"null"`
	Viewers    int     `json:"viewers" kdef:"0"`
	Likes      int     `json:"likes" kdef:"0"`
	Liked      bool    `json:"liked" kdef:"false"`
	Category   string  `json:"category" kdef:""`
	Status     string  `json:"status" kdef:"ready"`
	MediaID    *string `json:"mediaId" kdef:"null"`
}

func toVideoDto(v entity.Video) VideoDto {
	return VideoDto{v.ID, v.EventID, v.EventTitle, v.AuthorName, v.Caption, v.MediaURL, v.Thumb, v.Viewers, v.Likes, v.Liked,
		v.Category, v.Status, v.MediaID}
}

type PresignResponse struct {
	MediaID   string `json:"mediaId"`
	UploadURL string `json:"uploadUrl"`
	PublicURL string `json:"publicUrl"`
	Provider  string `json:"provider" kdef:"storage"`
}

// private marks the answers Kotlin wraps in mediaResult: they carry signed or private links.
func private(w http.ResponseWriter) { w.Header().Set("Cache-Control", "private, no-store") }

// failed writes a MediaFailure, or a 500 for anything else.
func failed(w http.ResponseWriter, r *http.Request, err error) {
	var f *usecase.MediaFailure
	if errors.As(err, &f) {
		httpx.Error(w, f.Status, f.Code, f.Message)
		return
	}
	httpx.Internal(w, r, err)
}

func (h *Media) EventMedia(w http.ResponseWriter, r *http.Request) {
	private(w)
	list, err := h.UC.EventMedia(r.Context(), chi.URLParam(r, "id"), middleware.UserID(r))
	if err != nil {
		failed(w, r, err)
		return
	}
	out := make([]MediaDto, len(list))
	for i, m := range list {
		out[i] = toMediaDto(m)
	}
	httpx.JSON(w, 200, out)
}

func (h *Media) Get(w http.ResponseWriter, r *http.Request) {
	private(w)
	m, err := h.UC.Get(r.Context(), chi.URLParam(r, "id"), middleware.UserID(r))
	if err != nil {
		failed(w, r, err)
		return
	}
	httpx.JSON(w, 200, toMediaDto(m))
}

func (h *Media) Presign(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		Kind, ContentType, EventID *string
		SizeBytes                  *int64
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Kind == nil || body.ContentType == nil {
		badRequest(w)
		return
	}
	if *body.Kind == "video" && h.UC.MuxOn {
		private(w)
	}
	p, err := h.UC.Presign(r.Context(), uid, *body.Kind, *body.ContentType, body.EventID, body.SizeBytes)
	if err != nil {
		failed(w, r, err)
		return
	}
	httpx.JSON(w, 200, PresignResponse(p))
}

func (h *Media) Confirm(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ MediaID, URL, ContentType, Kind, EventID *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.MediaID == nil || body.URL == nil || body.ContentType == nil || body.Kind == nil {
		badRequest(w)
		return
	}
	if strings.HasPrefix(*body.MediaID, "mux-") || (*body.Kind == "video" && h.UC.MuxOn) {
		private(w)
	}
	m, viaMux, err := h.UC.Confirm(r.Context(), uid, *body.MediaID, *body.URL, *body.ContentType, *body.Kind, body.EventID)
	if err != nil {
		failed(w, r, err)
		return
	}
	status := 201
	if viaMux {
		status = 200
	}
	httpx.JSON(w, status, toMediaDto(m))
}

// keyOf is the {key...} tail of /media/upload/ and /media/files/.
func keyOf(r *http.Request) string {
	k := chi.URLParam(r, "*")
	if u, err := url.PathUnescape(k); err == nil {
		return u
	}
	return k
}

// Upload is the PUT of the fallback store: no bearer, the HMAC link with its expiry protects it.
func (h *Media) Upload(w http.ResponseWriter, r *http.Request) {
	key := keyOf(r)
	exp, _ := strconv.ParseInt(r.URL.Query().Get("exp"), 10, 64)
	if !h.UC.ValidUpload(key, exp, r.URL.Query().Get("sig")) {
		httpx.Error(w, 403, "BAD_SIGNATURE", "Ссылка загрузки недействительна или истекла")
		return
	}
	limit := media.UploadLimit(key)
	tooLarge := func() {
		httpx.Error(w, 413, "TOO_LARGE", "Файл больше "+strconv.FormatInt(limit/1024/1024, 10)+" МБ")
	}
	if r.ContentLength > limit {
		tooLarge()
		return
	}
	data, err := httpx.ReadBody(r, limit, 5*time.Minute)
	if errors.Is(err, httpx.ErrTooLarge) {
		tooLarge()
		return
	}
	if err != nil {
		badRequest(w)
		return
	}
	contentType := "*/*" // Ktor's value for a request without one
	if v := r.Header.Get("Content-Type"); v != "" {
		if mt, _, err := mime.ParseMediaType(v); err == nil {
			contentType = strings.ToLower(mt)
		}
	}
	if err := h.UC.SaveBlob(r.Context(), key, contentType, data); err != nil {
		failed(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// File serves a stored blob: immutable (the key holds a uuid), with byte ranges for video players.
func (h *Media) File(w http.ResponseWriter, r *http.Request) {
	ct, data, found, err := h.UC.Blob(r.Context(), keyOf(r))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if !found {
		httpx.Error(w, 404, "NOT_FOUND", "Файл не найден")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", ct)
	from, to, partial := ByteRange(r.Header.Get("Range"), len(data))
	if !partial {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(200)
		_, _ = w.Write(data) //nolint:gosec // G705: whitelisted image/video types only, with nosniff
		return
	}
	w.Header().Set("Content-Range", "bytes "+strconv.Itoa(from)+"-"+strconv.Itoa(to)+"/"+strconv.Itoa(len(data)))
	w.Header().Set("Content-Length", strconv.Itoa(to-from+1))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(data[from : to+1]) //nolint:gosec // G705: as above
}

// ByteRange parses "bytes=a-b", "bytes=a-" and "bytes=-n" within size; anything else means the whole file.
func ByteRange(header string, size int) (int, int, bool) {
	if !strings.HasPrefix(header, "bytes=") || strings.Contains(header, ",") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	a, b, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	switch {
	case a != "":
		from, err := strconv.Atoi(a)
		if err != nil || from < 0 || from >= size {
			return 0, 0, false
		}
		to := size - 1
		if n, err := strconv.Atoi(b); err == nil && n < to {
			to = n
		}
		if to < from {
			return 0, 0, false
		}
		return from, to, true
	case b != "":
		n, err := strconv.Atoi(b)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		return max(size-n, 0), size - 1, true
	}
	return 0, 0, false
}

func (h *Media) Feed(w http.ResponseWriter, r *http.Request) {
	private(w)
	list, err := h.UC.Feed(r.Context(), middleware.UserID(r))
	if err != nil {
		failed(w, r, err)
		return
	}
	out := make([]VideoDto, len(list))
	for i, v := range list {
		out[i] = toVideoDto(v)
	}
	httpx.JSON(w, 200, out)
}

func (h *Media) React(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	n, err := h.UC.React(r.Context(), chi.URLParam(r, "id"), uid)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case n == nil:
		httpx.Error(w, 404, "VIDEO_NOT_FOUND", "Видео не найдено")
	default:
		httpx.JSON(w, 200, map[string]int{"likeCount": *n})
	}
}

func (h *Media) CreateVideo(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		MediaURL, Caption, Category *string
		EventID, Thumb, MediaID     *string
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	if (body.MediaID != nil && strings.HasPrefix(*body.MediaID, "mux-")) || h.UC.MuxOn {
		private(w)
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	v, viaMux, err := h.UC.CreateVideo(r.Context(), uid, body.EventID, str(body.MediaURL), body.Thumb, str(body.Caption),
		str(body.Category), body.MediaID)
	if err != nil {
		failed(w, r, err)
		return
	}
	status := 201
	if viaMux && v.Status != "ready" {
		status = 202
	}
	httpx.JSON(w, status, toVideoDto(v))
}

// MuxWebhook: the raw body is verified before parsing; body and signature are never logged.
func (h *Media) MuxWebhook(w http.ResponseWriter, r *http.Request) {
	private(w)
	data, err := httpx.ReadBody(r, media.MaxWebhook, 30*time.Second)
	if errors.Is(err, httpx.ErrTooLarge) {
		httpx.Error(w, 413, "TOO_LARGE", "Webhook слишком большой")
		return
	}
	if err != nil {
		badRequest(w)
		return
	}
	if err := h.UC.Webhook(r.Context(), data, r.Header.Get("mux-signature")); err != nil {
		failed(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
