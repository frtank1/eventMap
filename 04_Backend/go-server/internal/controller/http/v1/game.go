package v1

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/game"
)

// Game: the player profile, missions, fog of war, leaderboards and time capsules.
type Game struct{ UC *game.UseCase }

type BadgeDto struct {
	Code  string  `json:"code"`
	Title string  `json:"title"`
	Emoji *string `json:"emoji" kdef:"null"`
}

type GameProfileDto struct {
	XP               int64      `json:"xp"`
	Level            int        `json:"level"`
	LevelTitle       string     `json:"levelTitle"`
	NextLevelXP      int64      `json:"nextLevelXp"`
	Badges           []BadgeDto `json:"badges"`
	DistrictsVisited int        `json:"districtsVisited"`
	DistrictsTotal   int        `json:"districtsTotal"`
}

type MissionDto struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	Progress   int     `json:"progress"`
	Target     int     `json:"target"`
	RewardXP   int     `json:"rewardXp"`
	Multiplier float32 `json:"multiplier"`
}

type UserScoreDto struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	XP     int64  `json:"xp"`
	Level  int    `json:"level"`
	Rank   int    `json:"rank"`
	IsMe   bool   `json:"isMe"`
}

type CapsuleDto struct {
	ID            string  `json:"id"`
	Lat           float64 `json:"lat"`
	Lng           float64 `json:"lng"`
	RecipientType string  `json:"recipientType"`
	Opened        bool    `json:"opened"`
	Mine          bool    `json:"mine"`
	MediaURL      *string `json:"mediaUrl" kdef:"null"`
	BodyText      *string `json:"bodyText" kdef:"null"`
	OpensAtMs     *int64  `json:"opensAtMs" kdef:"null"`
}

func toCapsuleDto(c entity.TimeCapsule, viewer string) CapsuleDto {
	return CapsuleDto{c.ID, c.Lat, c.Lng, c.RecipientType, c.Opened, c.OwnerID == viewer, c.MediaURL, c.BodyText, c.OpensAtMs}
}

func gameRejected(w http.ResponseWriter, err error) bool {
	var rj *game.Rejection
	if errors.As(err, &rj) {
		httpx.Error(w, 422, rj.Code, rj.Message)
		return true
	}
	return false
}

func (h *Game) Profile(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	p, err := h.UC.Profile(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := GameProfileDto{p.XP, p.Level, p.LevelTitle, p.NextLevelXP, []BadgeDto{}, p.DistrictsVisited, p.DistrictsTotal}
	for _, b := range p.Badges {
		out.Badges = append(out.Badges, BadgeDto(b))
	}
	httpx.JSON(w, 200, out)
}

func (h *Game) Missions(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	list, err := h.UC.Missions(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]MissionDto, len(list))
	for i, m := range list {
		out[i] = MissionDto(m)
	}
	httpx.JSON(w, 200, out)
}

func (h *Game) Fog(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	ids, err := h.UC.Fog(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string][]string{"visitedDistrictIds": ids})
}

func (h *Game) Districts(w http.ResponseWriter, r *http.Request) {
	list, err := h.UC.DistrictLeaderboard(r.Context())
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	type dto struct {
		DistrictID string `json:"districtId"`
		Name       string `json:"name"`
		Visits     int64  `json:"visits"`
	}
	out := make([]dto, len(list))
	for i, d := range list {
		out[i] = dto(d)
	}
	httpx.JSON(w, 200, out)
}

func (h *Game) Users(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	scope := "global"
	if v, ok := r.URL.Query()["scope"]; ok {
		scope = v[0]
	}
	rows, err := h.UC.UserLeaderboard(r.Context(), uid, scope)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]UserScoreDto, len(rows))
	for i, s := range rows {
		out[i] = UserScoreDto{s.UserID, s.Name, s.XP, s.Level, i + 1, s.IsMe}
	}
	httpx.JSON(w, 200, out)
}

func (h *Game) CreateCapsule(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		Lat, Lng                        *float64
		MediaURL, BodyText, RecipientID *string
		RecipientType                   *string
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Lat == nil || body.Lng == nil || body.RecipientType == nil {
		badRequest(w)
		return
	}
	c, err := h.UC.CreateCapsule(r.Context(), entity.TimeCapsule{OwnerID: uid, Lat: *body.Lat, Lng: *body.Lng,
		MediaURL: body.MediaURL, BodyText: body.BodyText, RecipientType: *body.RecipientType, RecipientID: body.RecipientID})
	switch {
	case gameRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 201, toCapsuleDto(c, uid))
	}
}

func (h *Game) NearbyCapsules(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	list, err := h.UC.NearbyCapsules(r.Context(), uid, lenientBbox(r.URL.Query().Get("bbox")))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]CapsuleDto, len(list))
	for i, c := range list {
		out[i] = toCapsuleDto(c, uid)
	}
	httpx.JSON(w, 200, out)
}

func (h *Game) OpenCapsule(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ Lat, Lng *float64 }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	c, err := h.UC.OpenCapsule(r.Context(), uid, chi.URLParam(r, "id"), body.Lat, body.Lng)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND", "Капсула не найдена")
	case gameRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, toCapsuleDto(*c, uid))
	}
}
