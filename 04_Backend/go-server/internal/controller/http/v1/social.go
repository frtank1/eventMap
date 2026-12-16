package v1

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/controller/http/middleware"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/social"
)

// Social: comments, likes, the bell, attendance and tickets.
type Social struct{ UC *social.UseCase }

type CommentDto struct {
	ID          string  `json:"id"`
	EventID     string  `json:"eventId"`
	AuthorID    string  `json:"authorId"`
	AuthorName  string  `json:"authorName"`
	ParentID    *string `json:"parentId" kdef:"null"`
	Body        string  `json:"body"`
	LikeCount   int     `json:"likeCount"`
	LikedByMe   bool    `json:"likedByMe"`
	CreatedAtMs int64   `json:"createdAtMs"`
}

type TicketDto struct {
	ID          string  `json:"id"`
	OrderID     string  `json:"orderId"`
	EventID     string  `json:"eventId"`
	EventTitle  string  `json:"eventTitle"`
	OwnerUserID *string `json:"ownerUserId" kdef:"null"`
	Status      string  `json:"status"`
}

type PurchaseResponse struct {
	OrderID    string      `json:"orderId"`
	Status     string      `json:"status"`
	Qty        int         `json:"qty"`
	Amount     int         `json:"amount"`
	Currency   string      `json:"currency"`
	Tickets    []TicketDto `json:"tickets"`
	GoingCount int64       `json:"goingCount"`
}

func toCommentDto(c entity.Comment) CommentDto {
	return CommentDto{c.ID, c.EventID, c.AuthorID, c.AuthorName, c.ParentID, c.Body, c.LikeCount, c.LikedByMe, c.CreatedAtMs}
}

func toTicketDto(t entity.Ticket) TicketDto {
	return TicketDto{t.ID, t.OrderID, t.EventID, t.EventTitle, t.OwnerUserID, t.Status}
}

// rejected writes a use-case rejection as 422 {code, message}; false = not a rejection.
func rejected(w http.ResponseWriter, err error) bool {
	var rj *social.Rejection
	if errors.As(err, &rj) {
		httpx.Error(w, 422, rj.Code, rj.Message)
		return true
	}
	return false
}

func eventNotFound(w http.ResponseWriter) {
	httpx.Error(w, 404, "EVENT_NOT_FOUND", "Событие не найдено")
}

func (h *Social) Comments(w http.ResponseWriter, r *http.Request) {
	list, err := h.UC.ListComments(r.Context(), chi.URLParam(r, "id"), middleware.UserID(r))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]CommentDto, len(list))
	for i, c := range list {
		out[i] = toCommentDto(c)
	}
	httpx.JSON(w, 200, out)
}

func (h *Social) AddComment(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		Body     *string `json:"body"`
		ParentID *string `json:"parentId"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Body == nil {
		badRequest(w)
		return
	}
	c, msg, err := h.UC.AddComment(r.Context(), chi.URLParam(r, "id"), uid, *body.Body, body.ParentID)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		// Kotlin: a foreign-key 500. An unknown parent is a bad request, an unknown event a 404.
		if body.ParentID != nil {
			httpx.Error(w, 400, "BAD_REQUEST", "Комментарий, на который отвечают, не найден")
		} else {
			eventNotFound(w)
		}
	case err != nil:
		httpx.Internal(w, r, err)
	case msg != "":
		httpx.Error(w, 400, "BAD_REQUEST", msg)
	default:
		httpx.JSON(w, 201, toCommentDto(*c))
	}
}

func (h *Social) Like(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	n, err := h.UC.ToggleLike(r.Context(), chi.URLParam(r, "id"), uid)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case n == nil:
		httpx.Error(w, 404, "COMMENT_NOT_FOUND", "Комментарий не найден")
	default:
		httpx.JSON(w, 200, struct {
			LikeCount int `json:"likeCount"`
		}{*n})
	}
}

func (h *Social) Remind(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	on, err := h.UC.ToggleReminder(r.Context(), uid, chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		eventNotFound(w)
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, struct {
			Enabled bool `json:"enabled"`
		}{on})
	}
}

func (h *Social) Attend(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		Action *string  `json:"action"`
		Lat    *float64 `json:"lat"`
		Lng    *float64 `json:"lng"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Action == nil {
		badRequest(w)
		return
	}
	status, n, err := h.UC.Attend(r.Context(), uid, chi.URLParam(r, "id"), *body.Action, body.Lat, body.Lng)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		eventNotFound(w)
	case rejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, struct {
			Status     *string `json:"status" kdef:"null"`
			GoingCount int64   `json:"goingCount"`
		}{status, n})
	}
}

func (h *Social) Purchase(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	body := struct {
		Guests []struct {
			UserID *string `json:"userId"`
		} `json:"guests"`
		Provider string `json:"provider"`
	}{Provider: "mock"}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	guests := make([]*string, len(body.Guests))
	for i, g := range body.Guests {
		if g.UserID != nil && !isBlank(*g.UserID) {
			guests[i] = g.UserID
		}
	}
	order, n, err := h.UC.Purchase(r.Context(), chi.URLParam(r, "id"), uid, guests, body.Provider)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		eventNotFound(w)
	case rejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		out := make([]TicketDto, len(order.Tickets))
		for i, t := range order.Tickets {
			out[i] = toTicketDto(t)
		}
		httpx.JSON(w, 201, PurchaseResponse{order.ID, order.State, order.Qty, order.Amount, order.Currency, out, n})
	}
}

// QuickPurchase: POST /events/{id}/purchase without a body (mobile) → a one-ticket mock order.
func (h *Social) QuickPurchase(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	_, _, err := h.UC.Purchase(r.Context(), chi.URLParam(r, "id"), uid, nil, "mock")
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		eventNotFound(w)
	case rejected(w, err):
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, EventTicketDto{Status: "paid"})
	}
}

func (h *Social) TicketStatus(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	s, err := h.UC.TicketStatus(r.Context(), chi.URLParam(r, "id"), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, EventTicketDto{Status: s})
}

func (h *Social) MyTickets(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	list, err := h.UC.MyTickets(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]TicketDto, len(list))
	for i, t := range list {
		out[i] = toTicketDto(t)
	}
	httpx.JSON(w, 200, out)
}

func (h *Social) QR(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	qr, err := h.UC.TicketQR(r.Context(), chi.URLParam(r, "id"), uid)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "TICKET_NOT_FOUND", "Билет не найден")
	case errors.Is(err, social.ErrForbidden):
		httpx.Error(w, 403, "FORBIDDEN", "Это не твой билет")
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, struct {
			QRSecret string `json:"qrSecret"`
		}{qr})
	}
}

func (h *Social) Checkin(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		QRSecret *string `json:"qrSecret"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.QRSecret == nil {
		badRequest(w)
		return
	}
	t, err := h.UC.Checkin(r.Context(), chi.URLParam(r, "id"), *body.QRSecret, uid)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		httpx.Error(w, 404, "TICKET_INVALID", "Билет не найден, уже использован или QR не совпал")
	case errors.Is(err, social.ErrForbidden):
		httpx.Error(w, 403, "FORBIDDEN", "Сканировать может только организатор события")
	case err != nil:
		httpx.Internal(w, r, err)
	default:
		httpx.JSON(w, 200, toTicketDto(*t))
	}
}
