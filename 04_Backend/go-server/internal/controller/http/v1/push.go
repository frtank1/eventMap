package v1

import (
	"net/http"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/usecase/push"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// Push: device token registration and the admin test send.
type Push struct {
	UC       *push.UseCase
	AdminKey string
}

func (h *Push) Register(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ Token, Platform *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Token == nil {
		badRequest(w)
		return
	}
	if textx.IsBlank(*body.Token) {
		httpx.Error(w, 400, "BAD_REQUEST", "token обязателен")
		return
	}
	platform := ""
	if body.Platform != nil {
		platform = *body.Platform
	}
	if err := h.UC.Register(r.Context(), uid, *body.Token, platform); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *Push) Test(w http.ResponseWriter, r *http.Request) {
	if !httpx.ValidAdminKey(r, h.AdminKey) {
		httpx.Error(w, 403, "FORBIDDEN", "Неверный админ-ключ")
		return
	}
	var body struct{ UserID, Title, Body *string }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.UserID == nil || body.Title == nil || body.Body == nil {
		badRequest(w)
		return
	}
	sent, err := h.UC.Test(r.Context(), *body.UserID, *body.Title, *body.Body)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string]int{"sent": sent})
}
