package v1

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/controller/http/middleware"
	"github.com/frtank1/eventmap/backend/internal/entity"
	eventuc "github.com/frtank1/eventmap/backend/internal/usecase/event"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

func nanIfNil(p *float64) float64 {
	if p == nil {
		return math.NaN()
	}
	return *p
}

// Events serves /events, /events/suggestions and the admin moderation queue.
type Events struct {
	UC       *eventuc.UseCase
	AdminKey string
	// Suggest limits guest suggestions per client and in total.
	Suggest *httpx.Limiter
}

const (
	suggestionBodyLimit = 16 * 1024
	importBodyLimit     = 2 * 1024 * 1024
	jsonBodyLimit       = 4 * 1024 * 1024
)

// parseQuery: false = invalid bbox or building (400). No bbox = no geo filter.
func parseQuery(r *http.Request) (entity.EventQuery, bool) {
	var qr entity.EventQuery
	v := r.URL.Query()
	if raw, ok := v["bbox"]; ok {
		var nums []float64
		for _, part := range strings.Split(raw[0], ",") {
			if f, err := strconv.ParseFloat(strings.TrimSpace(part), 64); err == nil {
				nums = append(nums, f)
			}
		}
		if len(nums) != 4 {
			return qr, false
		}
		qr.Bbox = &[4]float64{nums[0], nums[1], nums[2], nums[3]}
	}
	if raw, ok := v["categories"]; ok {
		for _, c := range strings.Split(raw[0], ",") {
			if c = strings.TrimSpace(c); c != "" {
				qr.Categories = append(qr.Categories, c)
			}
		}
	}
	if p := v.Get("price"); p == "free" || p == "paid" {
		qr.PriceType = &p
	}
	if raw, ok := v["buildingId"]; ok {
		b := raw[0]
		if !entity.ValidBuildingID(b) {
			return qr, false
		}
		qr.BuildingID = &b
	}
	return qr, true
}

func (h *Events) List(w http.ResponseWriter, r *http.Request) {
	qr, ok := parseQuery(r)
	if !ok {
		httpx.Error(w, 400, "BAD_REQUEST", "bbox: ожидается swLat,swLng,neLat,neLng")
		return
	}
	events, err := h.UC.Repo.Search(r.Context(), qr)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, toEventDtos(events))
}

func (h *Events) Get(w http.ResponseWriter, r *http.Request) {
	e, err := h.UC.Repo.ByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	// A suggestion waiting for moderation does not open by a direct link.
	if e == nil || e.ModerationStatus != "published" {
		httpx.Error(w, 404, "EVENT_NOT_FOUND", "Событие не найдено")
		return
	}
	httpx.JSON(w, 200, toEventDto(e))
}

func (h *Events) decodeCreate(w http.ResponseWriter, r *http.Request) (*CreateEventRequest, bool) {
	body := newCreateEventRequest()
	if err := httpx.Decode(r, jsonBodyLimit, &body); err != nil || body.Title == nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Некорректный запрос")
		return nil, false
	}
	return &body, true
}

func (req *CreateEventRequest) toDraft(creatorID string) entity.Event {
	d := entity.NewEvent()
	d.Title, d.Description, d.Category, d.Status = textx.Trim(*req.Title), textx.Trim(req.Description), req.Category, "soon"
	d.StartAt, d.EndAt = req.StartAt, req.EndAt
	if req.Location != nil {
		d.Location = entity.GeoPoint{Lat: req.Location.Lat, Lng: req.Location.Lng, Name: req.Location.Name}
	}
	d.Price = entity.Money{Type: req.Price.Type, Amount: req.Price.Amount, Currency: req.Price.Currency}
	d.Cover, d.OrganizerID, d.Capacity, d.Kind = req.CoverMediaID, &creatorID, req.Limit, req.Kind
	// An ordinary token cannot declare itself government or business.
	d.SourceType = "initiator"
	if req.SourceType == "initiator" || req.SourceType == "witness" {
		d.SourceType = req.SourceType
	}
	d.Visibility, d.JoinPolicy, d.Audience, d.MinAge = req.Visibility, req.JoinPolicy, req.Audience, req.MinAge
	d.ExpiresAtMs, d.ProofMediaID, d.Venue = req.ExpiresAtMs, req.ProofMediaID, req.Venue.toEntity()
	d.Presentation = textx.Deref(req.Presentation, "S")
	d.Area, d.Recurrence = req.Area.toEntity(), req.Recurrence.toEntity()
	d.SourceURL, d.SourceName = textx.NonEmptyTrimmed(req.SourceURL), textx.NonEmptyTrimmed(req.SourceName)
	return d
}

func (h *Events) Create(w http.ResponseWriter, r *http.Request) {
	uid := middleware.UserID(r)
	if uid == "" {
		httpx.Error(w, 401, "UNAUTHORIZED", "Нет userId в токене")
		return
	}
	body, ok := h.decodeCreate(w, r)
	if !ok {
		return
	}
	e, msg, err := h.UC.Create(r.Context(), body.toDraft(uid))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if msg != "" {
		httpx.Error(w, 400, "BAD_REQUEST", msg)
		return
	}
	httpx.JSON(w, 201, toEventDto(e))
}

func needUser(_ *Events, w http.ResponseWriter, r *http.Request) (string, bool) {
	uid := middleware.UserID(r)
	if uid == "" {
		httpx.Error(w, 401, "UNAUTHORIZED", "Нужен токен")
		return "", false
	}
	return uid, true
}

func (h *Events) Signal(w http.ResponseWriter, r *http.Request) {
	uid, ok := needUser(h, w, r)
	if !ok {
		return
	}
	enabled, count, found, err := h.UC.Repo.ToggleSignal(r.Context(), chi.URLParam(r, "id"), uid, chi.URLParam(r, "type"))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if !found {
		httpx.Error(w, 400, "BAD_SIGNAL", "Допустимо confirm или interest")
		return
	}
	httpx.JSON(w, 200, struct {
		Enabled bool `json:"enabled"`
		Count   int  `json:"count"`
	}{enabled, count})
}

type joinResponse struct {
	Status string `json:"status"`
}

func (h *Events) Join(w http.ResponseWriter, r *http.Request) {
	uid, ok := needUser(h, w, r)
	if !ok {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := httpx.Decode(r, jsonBodyLimit, &body); err != nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Некорректный запрос")
		return
	}
	status, err := h.UC.Repo.RequestJoin(r.Context(), chi.URLParam(r, "id"), uid, body.Message)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case status == "":
		httpx.Error(w, 404, "EVENT_NOT_FOUND", "Событие не найдено")
	case status == "invite_required":
		httpx.Error(w, 403, "INVITE_REQUIRED", "Вступление только по приглашению")
	default:
		httpx.JSON(w, 200, joinResponse{status})
	}
}

func (h *Events) JoinReview(w http.ResponseWriter, r *http.Request) {
	uid, ok := needUser(h, w, r)
	if !ok {
		return
	}
	var body struct {
		UserID  *string `json:"userId"`
		Approve *bool   `json:"approve"`
	}
	if err := httpx.Decode(r, jsonBodyLimit, &body); err != nil || body.UserID == nil || body.Approve == nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Некорректный запрос")
		return
	}
	status, err := h.UC.Repo.ReviewJoin(r.Context(), chi.URLParam(r, "id"), uid, *body.UserID, *body.Approve)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if status == "" {
		httpx.Error(w, 403, "FORBIDDEN", "Нет прав или заявки")
		return
	}
	httpx.JSON(w, 200, joinResponse{status})
}

func (h *Events) Mine(w http.ResponseWriter, r *http.Request) {
	uid, ok := needUser(h, w, r)
	if !ok {
		return
	}
	events, err := h.UC.Repo.ByOrganizer(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, toEventDtos(events))
}

func (h *Events) Update(w http.ResponseWriter, r *http.Request) {
	uid, ok := needUser(h, w, r)
	if !ok {
		return
	}
	body, ok := h.decodeCreate(w, r)
	if !ok {
		return
	}
	e, out, msg, err := h.UC.Update(r.Context(), uid, chi.URLParam(r, "id"), body.toDraft(uid), body.ClearVenue, !body.SendsV3())
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case out == eventuc.NotFound:
		httpx.Error(w, 404, "EVENT_NOT_FOUND", "Событие не найдено")
	case out == eventuc.Forbidden:
		httpx.Error(w, 403, "FORBIDDEN", "Редактировать может только создатель")
	case out == eventuc.Invalid:
		httpx.Error(w, 400, "BAD_REQUEST", msg)
	default:
		httpx.JSON(w, 200, toEventDto(e))
	}
}

func (h *Events) Delete(w http.ResponseWriter, r *http.Request) {
	uid, ok := needUser(h, w, r)
	if !ok {
		return
	}
	out, err := h.UC.Delete(r.Context(), uid, chi.URLParam(r, "id"))
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case out == eventuc.NotFound:
		httpx.Error(w, 404, "EVENT_NOT_FOUND", "Событие не найдено")
	case out == eventuc.Forbidden:
		httpx.Error(w, 403, "FORBIDDEN", "Удалять может только создатель")
	default:
		w.WriteHeader(204)
	}
}

// SuggestHandler: POST /events/suggestions — no account; the answer never echoes what was sent.
func (h *Events) SuggestHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.ContentLength > suggestionBodyLimit {
		httpx.Error(w, 413, "BODY_TOO_LARGE", "Слишком длинное предложение")
		return
	}
	if !h.Suggest.TryAcquire(httpx.ClientAddress(r)) {
		w.Header().Set("Retry-After", "3600")
		httpx.Error(w, 429, "RATE_LIMITED", "Слишком много предложений подряд. Попробуйте через час")
		return
	}
	raw, err := httpx.ReadBody(r, suggestionBodyLimit, 10*time.Second)
	if errors.Is(err, httpx.ErrTooLarge) {
		httpx.Error(w, 413, "BODY_TOO_LARGE", "Слишком длинное предложение")
		return
	}
	if err != nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Не удалось получить форму")
		return
	}
	body := SuggestEventRequest{Price: PriceIn{Type: "free"}}
	if json.Unmarshal(raw, &body) != nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Некорректная форма")
		return
	}
	// A bot filled the field people never see: answer as usual and keep nothing.
	if !textx.IsBlank(body.Website) {
		httpx.JSON(w, 202, StatusResponse{"pending"})
		return
	}
	if !entity.SuggestionCategories[body.Category] {
		httpx.Error(w, 400, "BAD_REQUEST", "Выберите категорию из списка")
		return
	}
	if textx.Len16(textx.Trim(body.Title)) > 120 || textx.Len16(textx.Trim(body.Description)) > 2000 {
		httpx.Error(w, 400, "BAD_REQUEST", "Название до 120 символов, описание до 2000")
		return
	}
	d := entity.NewEvent()
	d.Title, d.Description, d.Category = body.Title, body.Description, body.Category
	d.StartAt, d.EndAt = textx.Trim(body.StartAt), textx.Trim(body.EndAt)
	d.Location = entity.GeoPoint{Lat: math.NaN(), Lng: math.NaN()}
	if body.Location != nil {
		d.Location = entity.GeoPoint{Lat: body.Location.Lat, Lng: body.Location.Lng, Name: textx.Take16(textx.Trim(body.Location.Name), 255)}
	}
	d.Price = entity.Money{Type: body.Price.Type, Amount: body.Price.Amount, Currency: "KZT"}
	if body.BuildingID != nil && entity.ValidBuildingID(*body.BuildingID) {
		d.Venue = &entity.EventVenue{BuildingID: *body.BuildingID}
	}
	d.SourceURL, d.Contact = body.SourceURL, body.Contact
	out, msg, err := h.UC.Suggest(r.Context(), d)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case out == eventuc.QueueFull:
		w.Header().Set("Retry-After", "3600")
		httpx.Error(w, 503, "QUEUE_FULL", "Очередь предложений заполнена. Попробуйте позже")
	case out == eventuc.Invalid:
		httpx.Error(w, 400, "BAD_REQUEST", msg)
	default:
		httpx.JSON(w, 202, StatusResponse{"pending"})
	}
}

// AdminImport: the curated list (web/events.json format) → published events, upserted by id.
func (h *Events) AdminImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Forbidden(w)
		return
	}
	if r.ContentLength > importBodyLimit {
		httpx.Error(w, 413, "BODY_TOO_LARGE", "Файл подборки больше 2 МБ")
		return
	}
	var rows []CuratedRowDto
	raw, err := httpx.ReadBody(r, importBodyLimit, 30*time.Second)
	if err == nil {
		err = json.Unmarshal(raw, &rows)
	}
	if err != nil || rows == nil {
		httpx.Error(w, 400, "BAD_REQUEST", "Ожидается JSON-массив событий в формате events.json")
		return
	}
	in := make([]entity.CuratedRow, 0, len(rows))
	for _, x := range rows {
		in = append(in, entity.CuratedRow{ID: x.ID, Title: x.Title, Category: x.Category, Lat: nanIfNil(x.Lat),
			Lng: nanIfNil(x.Lng), StartAt: x.StartAt, EndAt: textx.Deref(x.EndAt, ""), Place: x.Place,
			Address: x.Address, Price: x.Price, Description: x.Description, URL: x.URL, Source: x.Source})
	}
	rep, err := h.UC.Import(r.Context(), in)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := ImportReportDto{Created: rep.Created, Updated: rep.Updated, Skipped: []SkippedRowDto{}}
	for _, s := range rep.Skipped {
		out.Skipped = append(out.Skipped, SkippedRowDto(s))
	}
	httpx.JSON(w, 200, out)
}

func (h *Events) AdminList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Forbidden(w)
		return
	}
	status := "pending"
	if v, ok := r.URL.Query()["status"]; ok {
		status = v[0]
	}
	if !entity.Moderation[status] {
		httpx.Error(w, 400, "INVALID_STATUS", "Неизвестный статус события")
		return
	}
	events, err := h.UC.Repo.ByModeration(r.Context(), status, 200)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]AdminEventDto, 0, len(events))
	for i := range events {
		out = append(out, toAdminEventDto(&events[i]))
	}
	httpx.JSON(w, 200, out)
}

func (h *Events) AdminReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Forbidden(w)
		return
	}
	var body struct {
		Decision *string `json:"decision"`
		Reason   *string `json:"reason"`
	}
	if err := httpx.Decode(r, jsonBodyLimit, &body); err != nil || body.Decision == nil ||
		(*body.Decision != "approved" && *body.Decision != "rejected") {
		httpx.Error(w, 400, "BAD_REQUEST", "decision: approved | rejected")
		return
	}
	e, out, msg, err := h.UC.Moderate(r.Context(), chi.URLParam(r, "id"), *body.Decision == "approved", body.Reason)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case out == eventuc.NotPending:
		httpx.Error(w, 409, "NOT_PENDING", "Предложение не найдено или решение уже принято")
	case out == eventuc.Invalid:
		httpx.Error(w, 422, "INVALID_EVENT", msg)
	default:
		httpx.JSON(w, 200, toAdminEventDto(e))
	}
}
