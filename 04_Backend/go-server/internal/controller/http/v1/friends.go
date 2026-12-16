package v1

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
)

// Friends: friendships, shared locations, waves, invitations and RSVP.
type Friends struct {
	UC  *friends.UseCase
	Now func() time.Time
}

type FriendDto struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type FriendLocationDto struct {
	UserID   string  `json:"userId"`
	Name     string  `json:"name" kdef:""`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	AgoLabel string  `json:"agoLabel" kdef:""`
}

type InvitationGuestDto struct {
	ID      string  `json:"id"`
	UserID  *string `json:"userId" kdef:"null"`
	Name    string  `json:"name"`
	RSVP    *string `json:"rsvp" kdef:"null"`
	PlusOne int     `json:"plusOne" kdef:"0"`
}

type InvitationDto struct {
	ID         string               `json:"id"`
	EventID    string               `json:"eventId"`
	EventTitle string               `json:"eventTitle"`
	TemplateID string               `json:"templateId"`
	Link       *string              `json:"link" kdef:"null"`
	Guests     []InvitationGuestDto `json:"guests" kdef:"[]"`
	Going      int                  `json:"going" kdef:"0"`
	Declined   int                  `json:"declined" kdef:"0"`
	Silent     int                  `json:"silent" kdef:"0"`
}

// toInvitationDto: a guest's card hides the other guests; the counters are always there.
func toInvitationDto(inv *entity.Invitation, showGuests bool) InvitationDto {
	out := InvitationDto{ID: inv.ID, EventID: inv.EventID, EventTitle: inv.EventTitle, TemplateID: inv.TemplateID,
		Guests: []InvitationGuestDto{}}
	if inv.LinkToken != nil {
		link := "/i/" + *inv.LinkToken
		out.Link = &link
	}
	for _, g := range inv.Guests {
		if showGuests {
			out.Guests = append(out.Guests, InvitationGuestDto{g.ID, g.UserID, g.Name, g.RSVP, g.PlusOne})
		}
		switch {
		case g.RSVP == nil:
			out.Silent++
		case *g.RSVP == "yes":
			out.Going += 1 + g.PlusOne
		case *g.RSVP == "no":
			out.Declined++
		}
	}
	return out
}

func friendRejected(w http.ResponseWriter, err error) bool {
	var rj *friends.Rejection
	if errors.As(err, &rj) {
		httpx.Error(w, 422, rj.Code, rj.Message)
		return true
	}
	return false
}

func (h *Friends) List(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	list, err := h.UC.List(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]FriendDto, len(list))
	for i, f := range list {
		out[i] = FriendDto(f)
	}
	httpx.JSON(w, 200, out)
}

func (h *Friends) Share(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ Lat, Lng *float64 }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Lat == nil || body.Lng == nil {
		badRequest(w)
		return
	}
	if err := h.UC.Share(r.Context(), uid, *body.Lat, *body.Lng); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *Friends) Stop(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	if err := h.UC.Stop(r.Context(), uid); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	ok(w)
}

func (h *Friends) Locations(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	list, err := h.UC.Locations(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	now := h.Now()
	out := make([]FriendLocationDto, len(list))
	for i, l := range list {
		out[i] = FriendLocationDto{l.UserID, orDefault(l.Name, "Друг"), l.Lat, l.Lng, relativeLabelOf(l.UpdatedAtMs, now)}
	}
	httpx.JSON(w, 200, out)
}

func (h *Friends) Wave(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	err := h.UC.Wave(r.Context(), uid, chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, friends.ErrNotFriends):
		httpx.Error(w, 403, "NOT_FRIENDS", "Звать с собой можно только друзей")
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		ok(w)
	}
}

func (h *Friends) Request(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ UserID *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.UserID == nil {
		badRequest(w)
		return
	}
	err := h.UC.Request(r.Context(), uid, *body.UserID)
	switch {
	case friendRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		w.WriteHeader(http.StatusCreated)
	}
}

func (h *Friends) Respond(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		UserID *string
		Accept *bool
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.UserID == nil || body.Accept == nil {
		badRequest(w)
		return
	}
	done, err := h.UC.Respond(r.Context(), uid, *body.UserID, *body.Accept)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case !done:
		httpx.Error(w, 404, "NO_REQUEST", "Заявки нет или отвечать может только адресат")
	default:
		ok(w)
	}
}

func (h *Friends) FriendsGoing(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	n, names, err := h.UC.FriendsGoing(r.Context(), uid, chi.URLParam(r, "id"))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, struct {
		Count int      `json:"count"`
		Names []string `json:"names"`
	}{n, names})
}

func (h *Friends) CreateInvitation(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	body := struct {
		EventID      *string  `json:"eventId"`
		TemplateID   string   `json:"templateId"`
		GuestUserIDs []string `json:"guestUserIds"`
		AllowLink    bool     `json:"allowLink"`
	}{TemplateID: "classic", AllowLink: true}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.EventID == nil {
		badRequest(w)
		return
	}
	inv, err := h.UC.CreateInvitation(r.Context(), uid, *body.EventID, body.TemplateID, body.GuestUserIDs, body.AllowLink)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		eventNotFound(w)
	case friendRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 201, toInvitationDto(inv, true))
	}
}

func (h *Friends) Invitation(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	inv, err := h.UC.InvitationForGuest(r.Context(), chi.URLParam(r, "id"), uid)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case inv == nil:
		httpx.Error(w, 404, "NOT_FOUND", "Приглашение не найдено или ты не в списке")
	default:
		httpx.JSON(w, 200, toInvitationDto(inv, false))
	}
}

type rsvpBody struct {
	Answer    *string `json:"answer"`
	PlusOne   int     `json:"plusOne"`
	GuestName *string `json:"guestName"`
}

func (h *Friends) RSVP(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body rsvpBody
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Answer == nil {
		badRequest(w)
		return
	}
	err := h.UC.RSVPByUser(r.Context(), chi.URLParam(r, "id"), uid, *body.Answer, body.PlusOne)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND", "Ты не в списке гостей")
	case friendRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		ok(w)
	}
}

func (h *Friends) Dashboard(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	inv, err := h.UC.Dashboard(r.Context(), chi.URLParam(r, "id"), uid)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND", "Приглашение не найдено")
	case errors.Is(err, friends.ErrForbidden):
		httpx.Error(w, 403, "FORBIDDEN", "Дашборд доступен организатору")
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, toInvitationDto(inv, true))
	}
}

// ByToken: the public web card, no account.
func (h *Friends) ByToken(w http.ResponseWriter, r *http.Request) {
	inv, err := h.UC.InvitationByToken(r.Context(), chi.URLParam(r, "token"))
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case inv == nil:
		httpx.Error(w, 404, "NOT_FOUND", "Приглашение не найдено")
	default:
		httpx.JSON(w, 200, toInvitationDto(inv, false))
	}
}

func (h *Friends) RSVPByLink(w http.ResponseWriter, r *http.Request) {
	var body rsvpBody
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Answer == nil {
		badRequest(w)
		return
	}
	name := ""
	if body.GuestName != nil {
		name = *body.GuestName
	}
	err := h.UC.RSVPByLink(r.Context(), chi.URLParam(r, "token"), name, *body.Answer, body.PlusOne)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND", "Приглашение не найдено")
	case friendRejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		ok(w)
	}
}
