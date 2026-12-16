package http_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"

	httpctl "github.com/frtank1/eventmap/backend/internal/controller/http"
	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	v1 "github.com/frtank1/eventmap/backend/internal/controller/http/v1"
	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/storage"
	"github.com/frtank1/eventmap/backend/internal/usecase/account"
	"github.com/frtank1/eventmap/backend/internal/usecase/business"
	eventuc "github.com/frtank1/eventmap/backend/internal/usecase/event"
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
	"github.com/frtank1/eventmap/backend/internal/usecase/game"
	"github.com/frtank1/eventmap/backend/internal/usecase/mapreport"
	"github.com/frtank1/eventmap/backend/internal/usecase/media"
	"github.com/frtank1/eventmap/backend/internal/usecase/pulse"
	"github.com/frtank1/eventmap/backend/internal/usecase/push"
	"github.com/frtank1/eventmap/backend/internal/usecase/social"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
	"github.com/frtank1/eventmap/backend/pkg/jwtauth"
)

// Ported from the Kotlin route tests (EventChannelsTest, MapReportsTest, WorldRoutesTest):
// the same requests, the same statuses and headers, on in-memory fakes.

const adminKey = "test-only"

type server struct {
	h       http.Handler
	events  *usecasetest.Events
	reports *usecasetest.Reports
	jwt     *jwtauth.Service
	// accounts backs auth, profile, feed and ratings.
	accounts *usecasetest.Accounts
}

func newServer(t *testing.T, suggestPerClient, reportsPerClient int) *server {
	t.Helper()
	events, reports := usecasetest.NewEvents(), &usecasetest.Reports{}
	venues := usecasetest.Venues{"landmark:mega": {BuildingID: "landmark:mega", Revision: "unmapped-1"}}
	jwt := jwtauth.New("unit-test-secret-unit-test-secret", "eventmap", "eventmap-app")
	world := fstest.MapFS{
		"manifest.json": {Data: []byte(`{"v":2}`)},
		"assets/" + strings.Repeat("a", 64) + ".json": {Data: []byte(`{}`)},
	}
	accounts := usecasetest.NewAccounts()
	accounts.EventExists = func(id string) bool { e, _ := events.ByID(context.Background(), id); return e != nil }
	store := usecasetest.NewSocial(accounts)
	biz := usecasetest.NewBiz()
	fr := usecasetest.NewFriends(accounts)
	gm := usecasetest.NewGame(accounts)
	devices := usecasetest.NewDevices()
	ms := usecasetest.NewMediaStore()
	accountUC := &account.UseCase{Users: accounts, Tokens: accounts.RefreshTokens(), JWT: jwt,
		Passwords: usecasetest.PlainPasswords{}, Organizers: accounts.Organizers(), Subscriptions: accounts.Subscriptions(),
		Notifications: accounts.Notifications(), Ratings: accounts.RatingsRepo(), Attendance: accounts.Attendance(),
		Events: events, Business: accounts.Business(), Now: time.Now}
	h := httpctl.NewRouter(httpctl.Deps{
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Verifier:    jwt,
		MapDataHere: true,
		Ready:       nil,
		Events: &v1.Events{UC: eventuc.New(events, venues, time.Now), AdminKey: adminKey,
			Suggest: httpx.NewLimiter(suggestPerClient, 300)},
		MapData: &v1.MapData{Reports: mapreport.New(reports), World: world, Admin: fstest.MapFS{},
			AdminKey: adminKey, ReportLimit: httpx.NewLimiter(reportsPerClient, 500)},
		Account: &v1.Account{UC: accountUC, Now: time.Now},
		Social: &v1.Social{UC: &social.UseCase{Events: events, Comments: store.CommentRepo(), Reminders: store.ReminderRepo(),
			Attendance: accounts.Attendance(), Tickets: store.TicketRepo(), Notifications: accounts.Notifications()}},
		Business: &v1.Business{AdminKey: adminKey, UC: &business.UseCase{Business: biz.BusinessRepo(), Quests: biz.QuestRepo(),
			XP: biz.XPRepo(), Notifications: accounts.Notifications(), Secret: adminKey}},
		Friends: &v1.Friends{Now: time.Now, UC: &friends.UseCase{Friends: fr.FriendRepo(), Invitations: fr.InvitationRepo(),
			Events: events, Users: accounts, Attendance: accounts.Attendance(), Notifications: accounts.Notifications()}},
		Media: &v1.Media{UC: &media.UseCase{Storage: &storage.DB{Base: "http://api.test", Secret: adminKey, Now: time.Now},
			Media: ms.MediaRepo(), Blobs: ms.BlobRepo(), Videos: ms.VideoRepo(), Events: events, Access: ms.Access(),
			Mux: &usecasetest.FakeMux{}, Uploads: ms.UploadRepo(), Secret: adminKey, MaxVideosPerDay: 20, MaxDurationSeconds: 120,
			Now: time.Now}},
		Push:  &v1.Push{UC: &push.UseCase{Tokens: devices, Pusher: &usecasetest.Pushes{}}, AdminKey: adminKey},
		Pulse: &v1.Pulse{UC: &pulse.UseCase{Repo: usecasetest.NewPulse(), Secret: "k", Now: time.Now}},
		Game: &v1.Game{UC: &game.UseCase{Game: gm.GameRepo(), Capsules: gm.CapsuleRepo(), Friends: fr.FriendRepo(),
			Users: accounts, Now: time.Now}},
	})
	return &server{h: h, events: events, reports: reports, jwt: jwt, accounts: accounts}
}

type resp struct {
	code   int
	body   string
	header http.Header
}

func (s *server) do(method, path, body string, headers ...string) resp {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return resp{rec.Code, rec.Body.String(), rec.Header()}
}

func suggestion(extra, title string, lat float64, start time.Time) string {
	return `{"title":"` + title + `","description":"Музыка и еда","category":"music",` +
		`"startAt":"` + start.UTC().Format(time.RFC3339) + `","endAt":"` + start.Add(3*time.Hour).UTC().Format(time.RFC3339) + `",` +
		`"location":{"lat":` + ftoa(lat) + `,"lng":71.43,"name":"Двор на Кенесары"},` +
		`"buildingId":"landmark:mega","sourceUrl":"https://example.org/fest","contact":"@guest"` + extra + `}`
}

func ftoa(f float64) string {
	if f == 43.2 {
		return "43.2"
	}
	return "51.128"
}

var soon = time.Now().Add(48 * time.Hour).Truncate(time.Hour)

func TestGuestSuggestionWaitsForModeratorAndNeverLeaksContact(t *testing.T) {
	s := newServer(t, 50, 10)
	send := func(body string) resp { return s.do("POST", "/events/suggestions", body) }

	ok := send(suggestion("", "Фестиваль во дворе", 51.128, soon))
	if ok.code != 202 || ok.body != `{"status":"pending"}` || ok.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("accepted: %d %s %v", ok.code, ok.body, ok.header)
	}
	if got := s.do("GET", "/events", ""); got.body != "[]" {
		t.Fatalf("a suggestion reached the map: %s", got.body)
	}

	checks := []struct {
		body string
		want int
	}{
		{suggestion("", "Фестиваль во дворе", 51.128, soon), 202},
		{suggestion(`,"website":"http://spam"`, "Бот", 51.128, soon), 202},
		{strings.Replace(suggestion("", "Фестиваль во дворе", 51.128, soon), `"music"`, `"casino"`, 1), 400},
		{suggestion("", "Фестиваль во дворе", 43.2, soon), 400},
		{suggestion("", "Фестиваль во дворе", 51.128, time.Now().Add(-48*time.Hour)), 400},
		{"{not json", 400},
		{suggestion(`,"description":"`+strings.Repeat("x", 20_000)+`"`, "Длинное", 51.128, soon), 413},
	}
	for i, c := range checks {
		if got := send(c.body); got.code != c.want {
			t.Errorf("check %d: got %d %s, want %d", i, got.code, got.body, c.want)
		}
	}
	pending, _ := s.events.ByModeration(t.Context(), "pending", 10)
	if len(pending) != 1 {
		t.Fatalf("pending: %d", len(pending))
	}
	id := pending[0].ID

	if got := s.do("GET", "/admin/api/events", ""); got.code != 403 {
		t.Fatalf("queue without a key: %d", got.code)
	}
	if got := s.do("GET", "/admin/api/events?status=all", "", "X-Admin-Key", adminKey); got.code != 400 {
		t.Fatalf("unknown status: %d", got.code)
	}
	if got := s.do("GET", "/admin/api/events", "", "X-Admin-Key", adminKey); !strings.Contains(got.body, "@guest") {
		t.Fatalf("the moderator does not see the contact: %s", got.body)
	}
	review := func(decision string, headers ...string) int {
		return s.do("POST", "/admin/events/"+id+"/review", `{"decision":"`+decision+`"}`, headers...).code
	}
	if code := review("approved"); code != 403 {
		t.Fatalf("review without a key: %d", code)
	}
	if code := review("approved", "X-Admin-Key", adminKey); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	if code := review("rejected", "X-Admin-Key", adminKey); code != 409 {
		t.Fatalf("a decision taken twice: %d", code)
	}
	public := s.do("GET", "/events", "")
	if !strings.Contains(public.body, "Фестиваль во дворе") {
		t.Fatalf("published event missing: %s", public.body)
	}
	if strings.Contains(public.body, "@guest") || strings.Contains(public.body, "contact") {
		t.Fatalf("the contact leaked: %s", public.body)
	}
}

func TestSuggestionRateLimitAnswers429WithRetryAfter(t *testing.T) {
	s := newServer(t, 1, 10)
	body := suggestion("", "Фестиваль во дворе", 51.128, soon)
	if got := s.do("POST", "/events/suggestions", body, "X-Forwarded-For", "9.9.9.9, 10.0.0.1"); got.code != 202 {
		t.Fatalf("first: %d", got.code)
	}
	// A client cannot escape the limit by prepending its own address: the proxy's last entry counts.
	got := s.do("POST", "/events/suggestions", body, "X-Forwarded-For", "8.8.8.8, 10.0.0.1")
	if got.code != 429 || got.header.Get("Retry-After") != "3600" {
		t.Fatalf("limited: %d %v", got.code, got.header)
	}
}

func TestLimiterCountsPerClientAndForTheWholeEndpoint(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	l := httpx.NewLimiter(2, 3)
	l.Now = func() time.Time { return now }
	want := []struct {
		client string
		ok     bool
	}{{"1.1.1.1", true}, {"1.1.1.1", true}, {"1.1.1.1", false}, {"2.2.2.2", true}, {"3.3.3.3", false}}
	for i, w := range want {
		if got := l.TryAcquire(w.client); got != w.ok {
			t.Fatalf("step %d (%s): got %v", i, w.client, got)
		}
	}
	now = now.Add(time.Hour + time.Millisecond)
	if !l.TryAcquire("1.1.1.1") {
		t.Fatal("the window did not move")
	}
}

func TestMapReportRoutesTrapBotsLimitAndKeepContactsForTheModerator(t *testing.T) {
	s := newServer(t, 50, 3)
	send := func(body string) resp { return s.do("POST", "/map/reports", body) }
	ok := send(`{"kind":"wrong_entrance","lat":51.13,"lng":71.42,"comment":"вход со двора","contact":"@me"}`)
	if ok.code != 202 || strings.Contains(ok.body, "@me") {
		t.Fatalf("accepted: %d %s", ok.code, ok.body)
	}
	if got := send(`{"kind":"other","lat":51.13,"lng":71.42,"comment":"x","website":"spam"}`); got.code != 202 {
		t.Fatalf("bot trap: %d", got.code)
	}
	if open, _ := s.reports.ByStatus(t.Context(), "open", 10); len(open) != 1 {
		t.Fatalf("the bot trap kept something: %d", len(open))
	}
	if got := send("{bad"); got.code != 400 {
		t.Fatalf("bad json: %d", got.code)
	}
	if got := send(`{"kind":"other","lat":51.13,"lng":71.42,"comment":"y"}`); got.code != 429 {
		t.Fatalf("limit: %d", got.code)
	}
	if got := s.do("GET", "/admin/api/map-reports", ""); got.code != 403 {
		t.Fatalf("queue without a key: %d", got.code)
	}
	if got := s.do("GET", "/admin/api/map-reports", "", "X-Admin-Key", adminKey); !strings.Contains(got.body, "@me") {
		t.Fatalf("the moderator does not see the contact: %s", got.body)
	}
	open, _ := s.reports.ByStatus(t.Context(), "open", 10)
	resolve := func(decision string) int {
		return s.do("POST", "/admin/map-reports/"+open[0].ID+"/resolve", `{"decision":"`+decision+`"}`, "X-Admin-Key", adminKey).code
	}
	if code := resolve("fixed"); code != 200 {
		t.Fatalf("resolve: %d", code)
	}
	if code := resolve("rejected"); code != 409 {
		t.Fatalf("resolved twice: %d", code)
	}
}

func TestWorldIsPublicAndImmutable(t *testing.T) {
	s := newServer(t, 1, 1)
	m := s.do("GET", "/world/manifest.json", "", "Origin", "null")
	if m.code != 200 || m.header.Get("Access-Control-Allow-Origin") != "*" || m.header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("manifest: %d %v", m.code, m.header)
	}
	a := s.do("GET", "/world/assets/"+strings.Repeat("a", 64)+".json", "")
	if a.code != 200 || !strings.Contains(a.header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %v", a.code, a.header)
	}
	for _, bad := range []string{"/world/assets/../manifest.json", "/world/assets/" + strings.Repeat("A", 64) + ".json", "/world/assets/x.json"} {
		if got := s.do("GET", bad, ""); got.code != 404 {
			t.Errorf("%s: %d", bad, got.code)
		}
	}
}

func TestAuthAndErrorsLookLikeKtor(t *testing.T) {
	s := newServer(t, 1, 1)
	if got := s.do("GET", "/events/my", ""); got.code != 401 || got.body != "" ||
		got.header.Get("WWW-Authenticate") != `Bearer realm=eventmap` {
		t.Fatalf("no token: %d %q %v", got.code, got.body, got.header)
	}
	if got := s.do("GET", "/events/my", "", "Authorization", "Bearer nonsense"); got.code != 401 {
		t.Fatalf("bad token: %d", got.code)
	}
	token, _ := s.jwt.Access("u1")
	if got := s.do("GET", "/events/my", "", "Authorization", "Bearer "+token); got.code != 200 || got.body != "[]" {
		t.Fatalf("my events: %d %s", got.code, got.body)
	}
	refresh, _ := s.jwt.Refresh("u1")
	if got := s.do("GET", "/events/my", "", "Authorization", "Bearer "+refresh); got.code != 401 {
		t.Fatalf("a refresh token opened the API: %d", got.code)
	}
	if got := s.do("GET", "/events?bbox=1,2,3", ""); got.code != 400 || !strings.Contains(got.body, `"code":"BAD_REQUEST"`) {
		t.Fatalf("bad bbox: %d %s", got.code, got.body)
	}
	if got := s.do("GET", "/no-such-route", ""); got.code != 404 || got.body != "" {
		t.Fatalf("404: %d %q", got.code, got.body)
	}
	if got := s.do("GET", "/health", ""); got.code != 200 || got.body != "OK" {
		t.Fatalf("health: %d %q", got.code, got.body)
	}
}

func TestCreateEventEndToEndThroughTheRouter(t *testing.T) {
	s := newServer(t, 1, 1)
	token, _ := s.jwt.Access("owner")
	body := `{"title":"Пробежка","category":"Спорт","startAt":"` + soon.UTC().Format(time.RFC3339) +
		`","location":{"lat":51.1,"lng":71.4,"name":"Набережная"}}`
	got := s.do("POST", "/events", body, "Authorization", "Bearer "+token)
	if got.code != 201 || !strings.Contains(got.body, `"organizerId":"owner"`) {
		t.Fatalf("create: %d %s", got.code, got.body)
	}
	list, _ := s.events.Search(t.Context(), entity.EventQuery{})
	if len(list) != 1 || list[0].SourceType != "initiator" {
		t.Fatalf("stored: %+v", list)
	}
}

// Every API route is described in api/openapi.yaml and the spec names no route that is gone.
// The admin console pages (HTML/JS/CSS) are not API and are left out of the spec.
func TestOpenAPICoversEveryRoute(t *testing.T) {
	spec, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	inSpec := map[string]bool{}
	var path string
	for _, line := range strings.Split(string(spec), "\n") {
		if m := specPath.FindStringSubmatch(line); m != nil {
			path = m[1]
			continue
		}
		if m := specMethod.FindStringSubmatch(line); m != nil && path != "" {
			inSpec[strings.ToUpper(m[1])+" "+path] = true
		}
		if strings.HasPrefix(line, "components:") {
			path = ""
		}
	}
	routes := httpctl.Routes(httpctl.Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), MapDataHere: true,
		Events: &v1.Events{}, MapData: &v1.MapData{}})
	served := map[string]bool{}
	err = chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route == "/admin" || strings.HasPrefix(route, "/admin/venues") || route == "/admin/console.js" {
			return nil
		}
		// A chi tail (/media/files/*) is a {key} path in OpenAPI; the key may hold slashes.
		served[method+" "+strings.Replace(route, "/*", "/{key}", 1)] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for r := range served {
		if !inSpec[r] {
			t.Errorf("not in api/openapi.yaml: %s", r)
		}
	}
	for r := range inSpec {
		if !served[r] {
			t.Errorf("in api/openapi.yaml but not served: %s", r)
		}
	}
}

var (
	specPath   = regexp.MustCompile(`^  (/[^:]*):\s*$`)
	specMethod = regexp.MustCompile(`^    (get|post|put|patch|delete):`)
)
