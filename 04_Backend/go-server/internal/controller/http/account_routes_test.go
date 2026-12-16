package http_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

type authBody struct {
	AccessToken, RefreshToken string
	ExpiresIn                 int64
	User                      map[string]any
}

func TestAccountLifecycleThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	r := s.do("POST", "/auth/register", `{"email":"dina@astana.kz","password":"secret1"}`)
	if r.code != 200 {
		t.Fatalf("register %d %s", r.code, r.body)
	}
	reg := decode[authBody](t, r.body)
	if reg.ExpiresIn != 900 || reg.User["name"] != "dina" || strings.Contains(r.body, "avatarUrl") {
		t.Fatalf("register body %s", r.body)
	}
	bearer := "Bearer " + reg.AccessToken

	if r = s.do("POST", "/auth/register", `{"email":"dina@astana.kz","password":"secret1"}`); r.code != 400 ||
		r.body != `{"error":{"code":"BAD_REQUEST","message":"Пользователь уже существует"}}` {
		t.Fatalf("duplicate %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/auth/login", `{"email":"dina@astana.kz","password":"wrong"}`); r.code != 401 ||
		!strings.Contains(r.body, "Неверный email или пароль") || r.header.Get("WWW-Authenticate") != "" {
		t.Fatalf("wrong password %d %s %v", r.code, r.body, r.header)
	}
	if r = s.do("POST", "/auth/login", `{"email":"dina@astana.kz","password":"secret1"}`); r.code != 200 {
		t.Fatalf("login %d", r.code)
	}

	// Refresh rotates; the old token is dead afterwards; a refresh token is no access token.
	r = s.do("POST", "/auth/refresh", `{"refreshToken":"`+reg.RefreshToken+`"}`)
	fresh := decode[authBody](t, r.body)
	if r.code != 200 || fresh.RefreshToken == "" || strings.Contains(r.body, `"user"`) {
		t.Fatalf("refresh %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/auth/refresh", `{"refreshToken":"`+reg.RefreshToken+`"}`); r.code != 401 ||
		!strings.Contains(r.body, "Refresh-токен недействителен") {
		t.Fatalf("reuse %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/users/me", "", "Authorization", "Bearer "+fresh.RefreshToken); r.code != 401 {
		t.Fatalf("refresh token as access: %d", r.code)
	}
	if r = s.do("POST", "/auth/logout", `{"refreshToken":"`+fresh.RefreshToken+`"}`); r.code != 200 || r.body != "" {
		t.Fatalf("logout %d %q", r.code, r.body)
	}

	r = s.do("GET", "/users/me", "", "Authorization", bearer)
	if r.code != 200 || r.body != `{"id":"`+reg.User["id"].(string)+`","name":"dina","username":"dina"}` {
		t.Fatalf("me %d %s", r.code, r.body)
	}
	r = s.do("PATCH", "/users/me", `{"displayName":"  Дина ","bio":" Люблю джаз "}`, "Authorization", bearer)
	if r.code != 200 || !strings.Contains(r.body, `"name":"Дина"`) || !strings.Contains(r.body, `"bio":"Люблю джаз"`) {
		t.Fatalf("patch %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/auth/interests", `{"interests":["музыка"," "]}`, "Authorization", bearer); r.code != 200 {
		t.Fatalf("interests %d", r.code)
	}
	if r = s.do("POST", "/auth/password/forgot", ""); r.code != 200 || r.body != "" {
		t.Fatalf("forgot %d", r.code)
	}
	if r = s.do("GET", "/users/someone-else/history", "", "Authorization", bearer); r.code != 200 || r.body != "[]" {
		t.Fatalf("someone else's history %d %s", r.code, r.body)
	}
}

func TestAccountRoutesNeedATokenAndValidateBodies(t *testing.T) {
	s := newServer(t, 5, 10)
	for _, p := range [][2]string{{"GET", "/users/me"}, {"PATCH", "/users/me"}, {"GET", "/users/me/history"}, {"GET", "/feed"},
		{"GET", "/notifications"}, {"POST", "/notifications/read-all"}, {"GET", "/subscriptions"}, {"GET", "/subscription-requests"},
		{"POST", "/subscription-requests/x/approve"}, {"POST", "/auth/interests"}, {"POST", "/organizers/x/subscribe"},
		{"DELETE", "/organizers/x/subscribe"}, {"POST", "/events/x/rating"}} {
		if r := s.do(p[0], p[1], ""); r.code != 401 || r.body != "" || r.header.Get("WWW-Authenticate") != "Bearer realm=eventmap" {
			t.Errorf("%s %s: %d %q", p[0], p[1], r.code, r.body)
		}
	}
	for _, b := range []string{``, `{`, `{"email":"a@b.kz"}`} {
		if r := s.do("POST", "/auth/login", b); r.code != 400 {
			t.Errorf("login %q: %d", b, r.code)
		}
	}
	if r := s.do("POST", "/auth/register", `{"email":"nope","password":"secret1"}`); r.code != 400 || !strings.Contains(r.body, "Некорректный email") {
		t.Errorf("bad email %d %s", r.code, r.body)
	}
}

func TestSearchOrganizersRatingsAndParticipants(t *testing.T) {
	s := newServer(t, 5, 10)
	reg := decode[authBody](t, s.do("POST", "/auth/register", `{"email":"dina@astana.kz","password":"secret1","name":"Дина"}`).body)
	bearer := "Bearer " + reg.AccessToken
	s.accounts.Orgs["org1"] = entity.Organizer{ID: "org1", Name: "Джаз-клуб", Bio: "Живая музыка"}

	e := entity.NewEvent()
	e.Title, e.Category, e.StartAt = "Джазовый вечер", "музыка", "2026-07-01T20:00:00Z"
	e.Location.Name = "Парк"
	created, _ := s.events.Create(context.Background(), e)

	r := s.do("GET", "/search?q=джаз", "")
	want := `[{"id":"` + created.ID + `","title":"Джазовый вечер","subtitle":"1 июл · 20:00 · Парк","eventId":"` + created.ID + `","emoji":"🎵"}]`
	if r.code != 200 || r.body != want {
		t.Fatalf("search events\n got %s\nwant %s", r.body, want)
	}
	if r = s.do("GET", "/search?q=д", ""); r.body != "[]" {
		t.Fatal("one character")
	}
	if r = s.do("GET", "/search?q=муз&type=genres", ""); r.body != `[{"id":"genre-музыка","type":"genres","title":"музыка","emoji":"🎵"}]` {
		t.Fatalf("genres %s", r.body)
	}

	if r = s.do("GET", "/organizers/nobody", ""); r.code != 404 || !strings.Contains(r.body, "NOT_FOUND") {
		t.Fatalf("organizer 404 %d", r.code)
	}
	if r = s.do("POST", "/organizers/org1/subscribe", "", "Authorization", bearer); r.code != 200 {
		t.Fatalf("subscribe %d", r.code)
	}
	r = s.do("GET", "/subscriptions", "", "Authorization", bearer)
	if r.body != `[{"id":"org1","name":"Джаз-клуб","subtitle":"Живая музыка"}]` {
		t.Fatalf("subscriptions %s", r.body)
	}
	if r = s.do("GET", "/subscriptions?tab=people", "", "Authorization", bearer); r.body != "[]" {
		t.Fatalf("people tab %s", r.body)
	}
	if r = s.do("GET", "/organizers/org1", ""); r.body != `{"id":"org1","name":"Джаз-клуб","bio":"Живая музыка","isVerified":false,"eventsCount":0,"subscribers":1}` {
		t.Fatalf("organizer %s", r.body)
	}

	for _, c := range []struct {
		body string
		code int
	}{{`{"value":0}`, 422}, {`{"value":6}`, 422}, {`{"review":"без оценки"}`, 400}} {
		if r = s.do("POST", "/events/"+created.ID+"/rating", c.body, "Authorization", bearer); r.code != c.code {
			t.Errorf("rate %s: %d %s", c.body, r.code, r.body)
		}
	}
	r = s.do("POST", "/events/"+created.ID+"/rating", `{"value":5,"review":"Супер","tags":["звук"]}`, "Authorization", bearer)
	if r.code != 200 || !strings.HasPrefix(r.body, `{"value":5,"review":"Супер","authorName":"Дина","dateLabel":"только что","tags":["звук"]}`) {
		t.Fatalf("rate %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/events/"+created.ID+"/ratings", ""); !strings.Contains(r.body, `"authorName":"Дина"`) {
		t.Fatalf("ratings %s", r.body)
	}
	r = s.do("GET", "/events/"+created.ID+"/participants?type=was", "")
	if r.body != `[{"id":"`+reg.User["id"].(string)+`","name":"Дина","type":"was"}]` {
		t.Fatalf("participants %s", r.body)
	}
	if r = s.do("GET", "/users/me/history", "", "Authorization", bearer); !strings.Contains(r.body, `"dateLabel":"1 июл · 20:00"`) {
		t.Fatalf("history %s", r.body)
	}
}
