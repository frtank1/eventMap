package v1

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/controller/http/middleware"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/business"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// Business: business accounts of legal entities, pin animations and promo quests.
type Business struct {
	UC       *business.UseCase
	AdminKey string
}

type BusinessDto struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"`
	RejectReason *string `json:"rejectReason" kdef:"null"`
	BIN          string  `json:"bin"`
	LegalName    string  `json:"legalName"`
	BrandName    string  `json:"brandName"`
	Category     string  `json:"category"`
	Phone        *string `json:"phone" kdef:"null"`
	Social       *string `json:"social" kdef:"null"`
	LogoURL      *string `json:"logoUrl" kdef:"null"`
	PinColor     string  `json:"pinColor"`
	AnimationID  *string `json:"animationId" kdef:"null"`
}

// AdminBusinessDto is a moderation queue row: the application with its documents, no pin fields.
type AdminBusinessDto struct {
	ID           string           `json:"id"`
	Status       string           `json:"status"`
	RejectReason *string          `json:"rejectReason" kdef:"null"`
	BIN          string           `json:"bin"`
	LegalName    string           `json:"legalName"`
	BrandName    string           `json:"brandName"`
	Category     string           `json:"category"`
	Phone        *string          `json:"phone" kdef:"null"`
	Social       *string          `json:"social" kdef:"null"`
	Documents    []BusinessDocDto `json:"documents" kdef:"[]"`
}

type BusinessDocDto struct {
	Kind    string `json:"kind"`
	FileURL string `json:"fileUrl"`
}

type PinAnimationDto struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Name      string `json:"name"`
	LottieKey string `json:"lottieKey"`
}

type AnimationsResponse struct {
	Category   string            `json:"category"`
	Animations []PinAnimationDto `json:"animations"`
}

type QuestPointDto struct {
	ID          string  `json:"id" kdef:""`
	Ord         int     `json:"ord" kdef:"0"`
	Lat         float64 `json:"lat"`
	Lng         float64 `json:"lng"`
	PlaceName   *string `json:"placeName" kdef:"null"`
	Condition   string  `json:"condition"`
	CheckedByMe bool    `json:"checkedByMe" kdef:"false"`
}

type QuestDto struct {
	ID             string          `json:"id"`
	BusinessBrand  string          `json:"businessBrand"`
	Title          string          `json:"title"`
	Emoji          *string         `json:"emoji" kdef:"null"`
	OrderedChain   bool            `json:"orderedChain"`
	StartsAt       *string         `json:"startsAt" kdef:"null"`
	EndsAt         *string         `json:"endsAt" kdef:"null"`
	PrizeTitle     string          `json:"prizeTitle"`
	Status         string          `json:"status"`
	Points         []QuestPointDto `json:"points"`
	FinishersCount int64           `json:"finishersCount"`
	MyProgress     int             `json:"myProgress" kdef:"0"`
	MyFinished     bool            `json:"myFinished" kdef:"false"`
	MyPrizeQR      *string         `json:"myPrizeQr" kdef:"null"`
}

type QuestCheckinResponse struct {
	CheckedPoints int     `json:"checkedPoints"`
	TotalPoints   int     `json:"totalPoints"`
	Finished      bool    `json:"finished"`
	PrizeQR       *string `json:"prizeQr" kdef:"null"`
	XPGained      int     `json:"xpGained"`
}

func toBusinessDto(b *entity.Business) BusinessDto {
	return BusinessDto{b.ID, b.Status, b.RejectReason, b.BIN, b.LegalName, b.BrandName, b.Category, b.Phone, b.Social,
		b.LogoURL, b.PinColor, b.AnimationID}
}

func toQuestDto(q entity.Quest) QuestDto {
	out := QuestDto{ID: q.ID, BusinessBrand: q.BusinessBrand, Title: q.Title, Emoji: q.Emoji, OrderedChain: q.OrderedChain,
		StartsAt: q.StartsAt, EndsAt: q.EndsAt, PrizeTitle: q.PrizeTitle, Status: q.Status, Points: []QuestPointDto{},
		FinishersCount: q.FinishersCount}
	for _, p := range q.Points {
		out.Points = append(out.Points, QuestPointDto{p.ID, p.Ord, p.Lat, p.Lng, p.PlaceName, p.Condition, p.CheckedByMe})
	}
	if q.MyRun != nil {
		out.MyProgress, out.MyFinished, out.MyPrizeQR = len(q.MyRun.Checked), q.MyRun.Finished, q.MyRun.PrizeQR
	}
	return out
}

func bizRejected(w http.ResponseWriter, err error) bool {
	var rj *business.Rejection
	if errors.As(err, &rj) {
		httpx.Error(w, 422, rj.Code, rj.Message)
		return true
	}
	return false
}

func (h *Business) admin(w http.ResponseWriter, r *http.Request) bool {
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Error(w, 403, "FORBIDDEN", "Неверный админ-ключ")
		return false
	}
	return true
}

func (h *Business) Apply(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		BIN, LegalName, BrandName, Category *string
		Phone, Social                       *string
		Documents                           []struct{ Kind, FileURL *string } `json:"documents"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.BIN == nil || body.LegalName == nil || body.BrandName == nil || body.Category == nil {
		badRequest(w)
		return
	}
	b := entity.NewBusiness()
	b.UserID, b.BIN, b.LegalName, b.BrandName, b.Category, b.Phone, b.Social =
		uid, strings.TrimSpace(*body.BIN), *body.LegalName, *body.BrandName, *body.Category, body.Phone, body.Social
	for _, d := range body.Documents {
		if d.Kind == nil || d.FileURL == nil {
			badRequest(w)
			return
		}
		b.Documents = append(b.Documents, entity.BusinessDocument{Kind: *d.Kind, FileURL: *d.FileURL})
	}
	out, err := h.UC.Apply(r.Context(), b)
	switch {
	case bizRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 201, toBusinessDto(out))
	}
}

func (h *Business) Me(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	b, err := h.UC.Mine(r.Context(), uid)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case b == nil:
		httpx.Error(w, 404, "NO_BUSINESS", "Заявки нет — подай через /business/apply")
	default:
		httpx.JSON(w, 200, toBusinessDto(b))
	}
}

func (h *Business) Animations(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	cat, list, err := h.UC.Animations(r.Context(), uid)
	switch {
	case errors.Is(err, business.ErrNoBusiness):
		httpx.Error(w, 404, "NO_BUSINESS", "Сначала подай заявку на бизнес-аккаунт")
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		out := AnimationsResponse{Category: cat, Animations: []PinAnimationDto{}}
		for _, a := range list {
			out.Animations = append(out.Animations, PinAnimationDto(a))
		}
		httpx.JSON(w, 200, out)
	}
}

func (h *Business) UpdatePin(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ LogoURL, PinColor, AnimationID *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	b, err := h.UC.UpdatePin(r.Context(), uid, body.LogoURL, body.PinColor, body.AnimationID)
	switch {
	case errors.Is(err, business.ErrNoBusiness):
		httpx.Error(w, 404, "NO_BUSINESS", "Бизнес-аккаунт не найден")
	case bizRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, toBusinessDto(b))
	}
}

// decision reads {decision: approved | rejected, reason?}; false = the answer is already written.
func decision(w http.ResponseWriter, r *http.Request) (approved bool, reason *string, good bool) {
	var body struct{ Decision, Reason *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Decision == nil {
		badRequest(w)
		return false, nil, false
	}
	if *body.Decision != "approved" && *body.Decision != "rejected" {
		httpx.Error(w, 400, "BAD_REQUEST", "decision: approved | rejected")
		return false, nil, false
	}
	return *body.Decision == "approved", body.Reason, true
}

func (h *Business) Review(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r) {
		return
	}
	approved, reason, good := decision(w, r)
	if !good {
		return
	}
	if reason != nil {
		t := textx.Trim(*reason)
		reason = &t
	}
	if !approved && (reason == nil || isBlank(*reason) || textx.Len16(*reason) > 1000) {
		httpx.Error(w, 400, "INVALID_REASON", "Причина отказа: от 1 до 1000 символов")
		return
	}
	b, err := h.UC.Review(r.Context(), chi.URLParam(r, "id"), approved, reason)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case b == nil:
		httpx.Error(w, 404, "NOT_FOUND", "Заявка не найдена")
	default:
		httpx.JSON(w, 200, toBusinessDto(b))
	}
}

func (h *Business) AddAnimation(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r) {
		return
	}
	var body struct{ Category, Name, LottieKey *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Category == nil || body.Name == nil || body.LottieKey == nil {
		badRequest(w)
		return
	}
	a, err := h.UC.AddAnimation(r.Context(), *body.Category, *body.Name, *body.LottieKey)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 201, PinAnimationDto(a))
}

// ---------- quests ----------

// lenientBbox (quests, capsules): Kotlin drops parts that are not numbers; anything but four numbers means "no box".
func lenientBbox(raw string) *entity.Bbox {
	if raw == "" {
		return nil
	}
	var n []float64
	for _, part := range strings.Split(raw, ",") {
		if f, err := strconv.ParseFloat(strings.TrimSpace(part), 64); err == nil {
			n = append(n, f)
		}
	}
	if len(n) != 4 {
		return nil
	}
	return &entity.Bbox{SwLat: n[0], SwLng: n[1], NeLat: n[2], NeLng: n[3]}
}

func (h *Business) Nearby(w http.ResponseWriter, r *http.Request) {
	list, err := h.UC.Nearby(r.Context(), lenientBbox(r.URL.Query().Get("bbox")), middleware.UserID(r))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]QuestDto, len(list))
	for i, q := range list {
		out[i] = toQuestDto(q)
	}
	httpx.JSON(w, 200, out)
}

func (h *Business) Quest(w http.ResponseWriter, r *http.Request) {
	q, err := h.UC.Quest(r.Context(), chi.URLParam(r, "id"), middleware.UserID(r))
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case q == nil:
		httpx.Error(w, 404, "QUEST_NOT_FOUND", "Квест не найден")
	default:
		httpx.JSON(w, 200, toQuestDto(*q))
	}
}

func (h *Business) CreateQuest(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		Title, Emoji, StartsAt, EndsAt, PrizeTitle *string
		OrderedChain                               bool
		PrizeCount, ParticipantLimit               *int
		Points                                     *[]struct {
			Lat, Lng             *float64
			PlaceName, Condition *string
		}
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Title == nil || body.PrizeTitle == nil || body.Points == nil {
		badRequest(w)
		return
	}
	q := entity.Quest{Title: *body.Title, Emoji: body.Emoji, OrderedChain: body.OrderedChain, StartsAt: body.StartsAt,
		EndsAt: body.EndsAt, PrizeTitle: *body.PrizeTitle, PrizeCount: body.PrizeCount, ParticipantLimit: body.ParticipantLimit}
	for _, p := range *body.Points {
		if p.Lat == nil || p.Lng == nil || p.Condition == nil {
			badRequest(w)
			return
		}
		q.Points = append(q.Points, entity.QuestPoint{Lat: *p.Lat, Lng: *p.Lng, PlaceName: p.PlaceName, Condition: *p.Condition})
	}
	out, err := h.UC.CreateQuest(r.Context(), uid, q)
	switch {
	case bizRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 201, toQuestDto(*out))
	}
}

func (h *Business) QuestCheckin(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		Lat, Lng            *float64
		MediaURL, QRPayload *string
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	res, err := h.UC.Checkin(r.Context(), uid, chi.URLParam(r, "id"), chi.URLParam(r, "pid"), body.Lat, body.Lng, body.MediaURL, body.QRPayload)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND", "Квест или точка не найдены")
	case bizRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, QuestCheckinResponse{res.Checked, res.Total, res.Finished, res.PrizeQR, res.XPGained})
	}
}

func (h *Business) ReceiptCode(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	code, err := h.UC.ReceiptCodeFor(r.Context(), uid, chi.URLParam(r, "id"), chi.URLParam(r, "pid"))
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND", "Квест или точка не найдены")
	case errors.Is(err, business.ErrForbidden):
		httpx.Error(w, 403, "FORBIDDEN", "Код доступен только владельцу квеста")
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, struct {
			Code string `json:"code"`
		}{code})
	}
}

func (h *Business) ReviewQuest(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r) {
		return
	}
	approved, _, good := decision(w, r)
	if !good {
		return
	}
	q, err := h.UC.ReviewQuest(r.Context(), chi.URLParam(r, "id"), approved)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case q == nil:
		httpx.Error(w, 404, "NOT_FOUND", "Квест не найден")
	default:
		httpx.JSON(w, 200, toQuestDto(*q))
	}
}

// queue answers the console's lists: no-store always, 403 before anything else, 400 on a bad status.
func (h *Business) queue(w http.ResponseWriter, r *http.Request, def string) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !h.admin(w, r) {
		return "", false
	}
	if v, given := r.URL.Query()["status"]; given { // ?status= (empty) is an unknown status, as in Kotlin
		return v[0], true
	}
	return def, true
}

func (h *Business) AdminBusinesses(w http.ResponseWriter, r *http.Request) {
	status, good := h.queue(w, r, "pending")
	if !good {
		return
	}
	list, err := h.UC.BusinessQueue(r.Context(), status)
	var rj *business.Rejection
	if errors.As(err, &rj) {
		httpx.Error(w, 400, rj.Code, rj.Message)
		return
	}
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]AdminBusinessDto, 0, len(list))
	for _, b := range list {
		d := AdminBusinessDto{ID: b.ID, Status: b.Status, RejectReason: b.RejectReason, BIN: b.BIN, LegalName: b.LegalName,
			BrandName: b.BrandName, Category: b.Category, Phone: b.Phone, Social: b.Social, Documents: []BusinessDocDto{}}
		for _, doc := range b.Documents {
			d.Documents = append(d.Documents, BusinessDocDto{doc.Kind, doc.FileURL})
		}
		out = append(out, d)
	}
	httpx.JSON(w, 200, out)
}

func (h *Business) AdminQuests(w http.ResponseWriter, r *http.Request) {
	status, good := h.queue(w, r, "moderation")
	if !good {
		return
	}
	list, err := h.UC.QuestQueue(r.Context(), status)
	var rj *business.Rejection
	if errors.As(err, &rj) {
		httpx.Error(w, 400, rj.Code, rj.Message)
		return
	}
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]QuestDto, 0, len(list))
	for _, q := range list {
		out = append(out, toQuestDto(q))
	}
	httpx.JSON(w, 200, out)
}
