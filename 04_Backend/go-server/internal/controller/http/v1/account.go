package v1

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/controller/http/middleware"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase/account"
)

// Account: /auth, /users, /feed, /notifications, /subscriptions, /search, /organizers,
// event ratings and participants.
type Account struct {
	UC  *account.UseCase
	Now func() time.Time
}

func badRequest(w http.ResponseWriter) {
	httpx.Error(w, 400, "BAD_REQUEST", "Некорректный запрос")
}

func ok(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }

func userOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	uid := middleware.UserID(r)
	if uid == "" {
		httpx.Error(w, 401, "UNAUTHORIZED", "Нужен токен")
		return "", false
	}
	return uid, true
}

func authResponse(t entity.SessionTokens, u *entity.User) AuthResponse {
	return AuthResponse{AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, ExpiresIn: t.ExpiresIn,
		User: UserDto{ID: u.ID, Name: u.Name}}
}

func (h *Account) Register(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    *string `json:"email"`
		Password *string `json:"password"`
		Name     string  `json:"name"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Email == nil || body.Password == nil {
		badRequest(w)
		return
	}
	user, msg, err := h.UC.Register(r.Context(), *body.Email, *body.Password, body.Name)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if msg != "" {
		httpx.Error(w, 400, "BAD_REQUEST", msg)
		return
	}
	t, err := h.UC.IssueTokens(r.Context(), user.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, authResponse(t, user))
}

func (h *Account) Login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    *string `json:"email"`
		Password *string `json:"password"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Email == nil || body.Password == nil {
		badRequest(w)
		return
	}
	user, err := h.UC.Login(r.Context(), *body.Email, *body.Password)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if user == nil {
		httpx.Error(w, 401, "UNAUTHORIZED", "Неверный email или пароль")
		return
	}
	t, err := h.UC.IssueTokens(r.Context(), user.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, authResponse(t, user))
}

func refreshBody(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		RefreshToken *string `json:"refreshToken"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.RefreshToken == nil {
		badRequest(w)
		return "", false
	}
	return *body.RefreshToken, true
}

func (h *Account) Refresh(w http.ResponseWriter, r *http.Request) {
	token, good := refreshBody(w, r)
	if !good {
		return
	}
	t, err := h.UC.Refresh(r.Context(), token)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if t == nil {
		httpx.Error(w, 401, "UNAUTHORIZED", "Refresh-токен недействителен")
		return
	}
	httpx.JSON(w, 200, RefreshResponse{t.AccessToken, t.RefreshToken, t.ExpiresIn})
}

func (h *Account) Logout(w http.ResponseWriter, r *http.Request) {
	token, good := refreshBody(w, r)
	if !good {
		return
	}
	if err := h.UC.Logout(r.Context(), token); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	ok(w)
}

// PasswordStub: forgot/reset answer 200 without doing anything, as on the Kotlin server.
func (h *Account) PasswordStub(w http.ResponseWriter, _ *http.Request) { ok(w) }

func (h *Account) Interests(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	body := struct {
		Interests []string `json:"interests"`
	}{Interests: []string{}}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	if err := h.UC.SaveInterests(r.Context(), uid, body.Interests); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	ok(w)
}

func (h *Account) respondProfile(w http.ResponseWriter, r *http.Request, p *entity.UserProfile, err error) {
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if p == nil {
		httpx.Error(w, 404, "USER_NOT_FOUND", "Пользователь не найден")
		return
	}
	httpx.JSON(w, 200, toProfileDto(p))
}

func (h *Account) Me(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	p, err := h.UC.Profile(r.Context(), uid)
	h.respondProfile(w, r, p, err)
}

func (h *Account) UpdateMe(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct {
		DisplayName *string `json:"displayName"`
		Bio         *string `json:"bio"`
	}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil {
		badRequest(w)
		return
	}
	p, err := h.UC.UpdateProfile(r.Context(), uid, body.DisplayName, body.Bio)
	h.respondProfile(w, r, p, err)
}

// History is private: another user's id answers an empty list.
func (h *Account) History(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	if id := chi.URLParam(r, "id"); id != "me" && id != uid {
		httpx.JSON(w, 200, []string{})
		return
	}
	events, err := h.UC.History(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]HistoryItemDto, len(events))
	for i, e := range events {
		out[i] = HistoryItemDto{EventID: e.ID, Title: e.Title, DateLabel: dateLabelOf(e.StartAt), Category: e.Category}
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) Feed(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	events, err := h.UC.Feed(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]FeedItemDto, len(events))
	for i, e := range events {
		out[i] = FeedItemDto{ID: "feed-" + e.ID, EventID: e.ID, Title: e.Title, OrganizerName: e.OrganizerName,
			TimeLabel: dateLabelOf(e.StartAt), Category: e.Category}
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) Notifications(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	list, err := h.UC.ListNotifications(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	now := h.Now()
	out := make([]NotificationDto, len(list))
	for i, n := range list {
		out[i] = NotificationDto{ID: n.ID, Type: n.Type, Text: n.Text, TimeLabel: relativeLabelOf(n.CreatedAtMs, now), Read: n.Read}
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) ReadAll(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	if err := h.UC.ReadAllNotifications(r.Context(), uid); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	ok(w)
}

// Subscriptions: ?tab=organizers (default); genres and people are not built yet and answer [].
func (h *Account) Subscriptions(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	tab := "organizers"
	if v, has := r.URL.Query()["tab"]; has {
		tab = v[0]
	}
	if tab != "organizers" {
		httpx.JSON(w, 200, []string{})
		return
	}
	orgs, err := h.UC.ListSubscriptions(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]SubscriptionItemDto, len(orgs))
	for i, o := range orgs {
		sub := o.Bio
		if sub == "" {
			sub = itoa(o.Subscribers) + " подписчиков"
		}
		out[i] = SubscriptionItemDto{ID: o.ID, Name: o.Name, Type: "organizers", Subtitle: sub}
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) SubscriptionRequests(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	reqs, err := h.UC.SubscriptionRequests(r.Context(), uid)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]SubscriptionRequestDto, len(reqs))
	for i, q := range reqs {
		out[i] = SubscriptionRequestDto{ID: q.ID, Name: orDefault(q.FromName, "Пользователь"), Subtitle: "хочет подписаться"}
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) respondRequest(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, good := userOf(w, r)
		if !good {
			return
		}
		done, err := h.UC.RespondRequest(r.Context(), uid, chi.URLParam(r, "id"), approve)
		switch {
		case err != nil:
			httpx.Internal(w, r, err)
		case !done:
			httpx.Error(w, 404, "REQUEST_NOT_FOUND", "Заявка не найдена")
		default:
			ok(w)
		}
	}
}

func (h *Account) ApproveRequest() http.HandlerFunc { return h.respondRequest(true) }
func (h *Account) RejectRequest() http.HandlerFunc  { return h.respondRequest(false) }

// Search is open to guests: ?q=&type=events|organizers|people|genres.
func (h *Account) Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	typ := "events"
	if v, has := q["type"]; has {
		typ = v[0]
	}
	hits, err := h.UC.Search(r.Context(), q.Get("q"), typ)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := []SearchHitDto{}
	for _, e := range hits.Events {
		sub := []string{}
		for _, p := range []string{dateLabelOf(e.StartAt), e.Location.Name} {
			if p != "" {
				sub = append(sub, p)
			}
		}
		id := e.ID
		out = append(out, SearchHitDto{ID: e.ID, Type: "events", Title: e.Title, Subtitle: join(sub, " · "), EventID: &id, Emoji: emojiOf(e.Category)})
	}
	for _, o := range hits.Organizers {
		out = append(out, SearchHitDto{ID: o.ID, Type: "organizers", Title: o.Name, Subtitle: o.Bio})
	}
	for _, u := range hits.People {
		out = append(out, SearchHitDto{ID: u.ID, Type: "people", Title: orDefault(u.Name, "@"+u.Username), Subtitle: "@" + u.Username})
	}
	for _, g := range hits.Genres {
		out = append(out, SearchHitDto{ID: "genre-" + g, Type: "genres", Title: g, Emoji: emojiOf(g)})
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) Organizer(w http.ResponseWriter, r *http.Request) {
	o, err := h.UC.Organizer(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if o == nil {
		httpx.Error(w, 404, "NOT_FOUND", "Организатор не найден")
		return
	}
	httpx.JSON(w, 200, toOrganizerDto(o))
}

func (h *Account) OrganizerEvents(w http.ResponseWriter, r *http.Request) {
	events, err := h.UC.OrganizerEvents(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, 200, toEventDtos(events))
}

func (h *Account) subscribe(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, good := userOf(w, r)
		if !good {
			return
		}
		found, err := h.UC.Subscribe(r.Context(), uid, chi.URLParam(r, "id"), on)
		switch {
		case err != nil:
			httpx.Internal(w, r, err)
		case !found:
			httpx.Error(w, 404, "NOT_FOUND", "Организатор не найден")
		default:
			ok(w)
		}
	}
}

func (h *Account) Subscribe() http.HandlerFunc   { return h.subscribe(true) }
func (h *Account) Unsubscribe() http.HandlerFunc { return h.subscribe(false) }

func (h *Account) toRatingDto(x entity.EventRating) EventRatingDto {
	return EventRatingDto{Value: x.Value, Review: x.Review, AuthorName: x.AuthorName,
		DateLabel: relativeLabelOf(x.CreatedAtMs, h.Now()), Tags: x.Tags}
}

func (h *Account) Ratings(w http.ResponseWriter, r *http.Request) {
	list, err := h.UC.EventRatings(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]EventRatingDto, len(list))
	for i, x := range list {
		out[i] = h.toRatingDto(x)
	}
	httpx.JSON(w, 200, out)
}

func (h *Account) Rate(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	body := struct {
		Value  *int     `json:"value"`
		Review string   `json:"review"`
		Tags   []string `json:"tags"`
	}{Tags: []string{}}
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Value == nil {
		badRequest(w)
		return
	}
	x, msg, err := h.UC.Rate(r.Context(), chi.URLParam(r, "id"), uid, *body.Value, body.Review, body.Tags)
	switch {
	case err != nil:
		httpx.Internal(w, r, err)
	case msg != "":
		httpx.Error(w, 422, "BAD_VALUE", msg)
	case x == nil:
		httpx.Error(w, 404, "EVENT_NOT_FOUND", "Событие не найдено")
	default:
		httpx.JSON(w, 200, h.toRatingDto(*x))
	}
}

// Participants is public: ?type=going (default) | was.
func (h *Account) Participants(w http.ResponseWriter, r *http.Request) {
	typ := "going"
	if v, has := r.URL.Query()["type"]; has {
		typ = v[0]
	}
	users, err := h.UC.Participants(r.Context(), chi.URLParam(r, "id"), typ)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := make([]ParticipantDto, len(users))
	for i, u := range users {
		out[i] = ParticipantDto{ID: u.ID, Name: orDefault(u.Name, "@"+u.Username), AvatarURL: u.AvatarURL, Type: typ}
	}
	httpx.JSON(w, 200, out)
}
