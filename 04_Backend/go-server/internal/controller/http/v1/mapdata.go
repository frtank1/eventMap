package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase/mapreport"
	"github.com/frtank1/eventmap/backend/internal/usecase/venue"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// MapData: everything about the map itself, nothing about people or events —
// /world/*, /venues/{id}, /map/reports, the plan editor and the report queue.
type MapData struct {
	Venues   *venue.UseCase
	Reports  *mapreport.UseCase
	World    fs.FS
	Admin    fs.FS
	AdminKey string
	// ReportLimit: 10 per client and 500 in total per hour.
	ReportLimit *httpx.Limiter
}

// ---------- /world: public, immutable data only ----------

var worldAsset = textx.MustFull(`[a-f0-9]{64}\.json`)

func (h *MapData) worldFile(w http.ResponseWriter, path string, immutable bool) {
	// Public models only, including WKWebView's null origin.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if immutable {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	b, err := fs.ReadFile(h.World, path)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b) //nolint:gosec // G705: an embedded JSON file of our own, served as application/json
}

func (h *MapData) WorldManifest(w http.ResponseWriter, _ *http.Request) {
	h.worldFile(w, "manifest.json", false)
}

func (h *MapData) PlacesManifest(w http.ResponseWriter, _ *http.Request) {
	h.worldFile(w, "places-manifest.json", false)
}

func (h *MapData) WorldAsset(w http.ResponseWriter, r *http.Request) {
	file := chi.URLParam(r, "file")
	if !textx.Full(worldAsset, file) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h.worldFile(w, "assets/"+file, true)
}

// ---------- admin console: fixed resources only ----------

func (h *MapData) consoleFile(file, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		b, err := fs.ReadFile(h.Admin, file)
		if err != nil {
			httpx.Internal(w, r, err)
			return
		}
		hd.Set("Content-Type", contentType)
		_, _ = w.Write(b)
	}
}

func (h *MapData) MountConsole(r chi.Router) {
	r.Get("/admin", h.consoleFile("index.html", "text/html; charset=UTF-8"))
	r.Get("/admin/venues", h.consoleFile("index.html", "text/html; charset=UTF-8"))
	r.Get("/admin/venues.js", h.consoleFile("editor.js", "application/javascript"))
	r.Get("/admin/console.js", h.consoleFile("console.js", "application/javascript"))
	r.Get("/admin/venues.css", h.consoleFile("editor.css", "text/css; charset=UTF-8"))
}

// ---------- /venues/{buildingId} ----------

func (h *MapData) Venue(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id := chi.URLParam(r, "buildingId")
	if !entity.ValidBuildingID(id) {
		httpx.Error(w, 400, "INVALID_BUILDING", "Некорректный идентификатор здания")
		return
	}
	b, err := h.Venues.Building(r.Context(), id)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if b == nil {
		httpx.Error(w, 404, "BUILDING_NOT_FOUND", "Здание не найдено")
		return
	}
	httpx.JSON(w, 200, buildingDto(b))
}

// ---------- plan editor (X-Admin-Key) ----------

const planBodyLimit = 1024 * 1024

var revisionRe = textx.MustFull(`[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}`)

func planStatus(code string) int {
	switch code {
	case "NOT_FOUND":
		return 404
	case "VERSION_CONFLICT", "REFERENCES_REMOVED":
		return 409
	case "BODY_TOO_LARGE":
		return 413
	case "REQUEST_TIMEOUT":
		return 408
	}
	return 400
}

func (h *MapData) planAction(action func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !httpx.ValidAdminKey(r, h.AdminKey) {
			httpx.Forbidden(w)
			return
		}
		v, err := action(w, r)
		var ve *entity.VenueEditError
		switch {
		case errors.As(err, &ve):
			httpx.Error(w, planStatus(ve.Code), ve.Code, ve.Message)
		case err != nil:
			httpx.Internal(w, r, err)
		default:
			httpx.JSONAll(w, 200, v)
		}
	}
}

func venueID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "buildingId")
	if !entity.ValidBuildingID(id) {
		return "", &entity.VenueEditError{Code: "INVALID_BUILDING", Message: "Некорректный ID здания"}
	}
	return id, nil
}

func planBody(r *http.Request, v any) error {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" {
		return &entity.VenueEditError{Code: "INVALID_JSON", Message: "Ожидается application/json"}
	}
	raw, err := httpx.ReadBody(r, planBodyLimit, 15*time.Second)
	if errors.Is(err, httpx.ErrTooLarge) {
		return &entity.VenueEditError{Code: "BODY_TOO_LARGE", Message: "План превышает 1 MiB"}
	}
	if err != nil {
		return &entity.VenueEditError{Code: "REQUEST_TIMEOUT", Message: "Не удалось получить тело запроса за 15 секунд"}
	}
	if !utf8.Valid(raw) {
		return &entity.VenueEditError{Code: "INVALID_JSON", Message: "Требуется UTF-8"}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		return &entity.VenueEditError{Code: "INVALID_JSON", Message: "Некорректный JSON или неподдерживаемые поля"}
	}
	if req, ok := v.(interface{ complete() bool }); ok && !req.complete() {
		return &entity.VenueEditError{Code: "INVALID_JSON", Message: "Некорректный JSON или неподдерживаемые поля"}
	}
	return nil
}

func (h *MapData) MountPlanEditor(r chi.Router) {
	r.Get("/admin/api/venues", h.planAction(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		list, err := h.Venues.List(r.Context())
		out := make([]VenueSummaryDto, 0, len(list))
		for _, s := range list {
			out = append(out, VenueSummaryDto(s))
		}
		return out, err
	}))
	r.Get("/admin/api/venues/{buildingId}", h.planAction(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id, err := venueID(r)
		if err != nil {
			return nil, err
		}
		st, err := h.Venues.Editor(r.Context(), id)
		if err == nil && st == nil {
			err = &entity.VenueEditError{Code: "NOT_FOUND", Message: "Здание не найдено"}
		}
		return editStateDto(st), err
	}))
	r.Put("/admin/api/venues/{buildingId}/draft", h.planAction(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id, err := venueID(r)
		if err != nil {
			return nil, err
		}
		var body saveVenueRequest
		if err := planBody(r, &body); err != nil {
			return nil, err
		}
		st, err := h.Venues.Save(r.Context(), id, *body.ExpectedVersion, body.Building.toEntity())
		return editStateDto(st), err
	}))
	r.Post("/admin/api/venues/{buildingId}/publications", h.planAction(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id, err := venueID(r)
		if err != nil {
			return nil, err
		}
		var body publishVenueRequest
		if err := planBody(r, &body); err != nil {
			return nil, err
		}
		st, err := h.Venues.Publish(r.Context(), id, *body.ExpectedVersion)
		return editStateDto(st), err
	}))
	r.Get("/admin/api/venues/{buildingId}/revisions/{revision}", h.planAction(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id, err := venueID(r)
		if err != nil {
			return nil, err
		}
		rev := chi.URLParam(r, "revision")
		if !textx.Full(revisionRe, rev) {
			return nil, &entity.VenueEditError{Code: "INVALID_REVISION", Message: "Некорректная ревизия"}
		}
		b, err := h.Venues.Revision(r.Context(), id, rev)
		if err == nil && b == nil {
			err = &entity.VenueEditError{Code: "NOT_FOUND", Message: "Версия не найдена"}
		}
		return buildingDto(b), err
	}))
}

// ---------- «Неточность на карте» ----------

const reportBodyLimit = 8 * 1024

func (h *MapData) SubmitReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.ContentLength > reportBodyLimit {
		httpx.Error(w, 413, "BODY_TOO_LARGE", "Слишком длинное сообщение")
		return
	}
	if !h.ReportLimit.TryAcquire(httpx.ClientAddress(r)) {
		w.Header().Set("Retry-After", "3600")
		httpx.Error(w, 429, "RATE_LIMITED", "Слишком много сообщений подряд. Попробуйте через час")
		return
	}
	raw, err := httpx.ReadBody(r, reportBodyLimit, 10*time.Second)
	if errors.Is(err, httpx.ErrTooLarge) {
		httpx.Error(w, 413, "BODY_TOO_LARGE", "Слишком длинное сообщение")
		return
	}
	if err != nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Не удалось получить сообщение")
		return
	}
	var body mapReportRequest
	if json.Unmarshal(raw, &body) != nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Некорректное сообщение")
		return
	}
	if !textx.IsBlank(body.Website) {
		httpx.JSON(w, 202, StatusResponse{"received"})
		return
	}
	out, msg, err := h.Reports.Submit(r.Context(), entity.MapReport{Kind: body.Kind, Lat: nanIfNil(body.Lat),
		Lng: nanIfNil(body.Lng), BuildingID: body.BuildingID, PlaceTitle: body.PlaceTitle, ShownAddress: body.ShownAddress,
		Comment: body.Comment, Contact: body.Contact, DataRelease: body.DataRelease})
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case out == mapreport.QueueFull:
		w.Header().Set("Retry-After", "3600")
		httpx.Error(w, 503, "QUEUE_FULL", "Очередь сообщений заполнена. Попробуйте позже")
	case out == mapreport.Invalid:
		httpx.Error(w, 400, "BAD_REQUEST", msg)
	default:
		httpx.JSON(w, 202, StatusResponse{"received"})
	}
}

func (h *MapData) AdminReports(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Forbidden(w)
		return
	}
	status := "open"
	if v, ok := r.URL.Query()["status"]; ok {
		status = v[0]
	}
	if !entity.MapReportStatuses[status] {
		httpx.Error(w, 400, "INVALID_STATUS", "Неизвестный статус сообщения")
		return
	}
	list, err := h.Reports.List(r.Context(), status)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]AdminMapReportDto, 0, len(list))
	for i := range list {
		out = append(out, adminReportDto(&list[i]))
	}
	httpx.JSON(w, 200, out)
}

func (h *MapData) ResolveReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Forbidden(w)
		return
	}
	var body struct {
		Decision *string `json:"decision"`
		Note     *string `json:"note"`
	}
	if err := httpx.Decode(r, jsonBodyLimit, &body); err != nil || body.Decision == nil ||
		(*body.Decision != "fixed" && *body.Decision != "rejected") {
		httpx.Error(w, 400, "BAD_REQUEST", "decision: fixed | rejected")
		return
	}
	saved, err := h.Reports.Resolve(r.Context(), chi.URLParam(r, "id"), *body.Decision == "fixed", body.Note)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if saved == nil {
		httpx.Error(w, 409, "NOT_OPEN", "Сообщение не найдено или уже закрыто")
		return
	}
	httpx.JSON(w, 200, adminReportDto(saved))
}
