package account_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase/account"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
	"github.com/frtank1/eventmap/backend/pkg/jwtauth"
)

var (
	ctx = context.Background()
	now = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
)

type world struct {
	uc     *account.UseCase
	acc    *usecasetest.Accounts
	events *usecasetest.Events
	clock  *time.Time
}

func setup() world {
	clock := now
	tick := func() time.Time { return clock }
	acc := usecasetest.NewAccounts()
	acc.Now = tick
	events := usecasetest.NewEvents()
	events.Now = tick
	jwt := jwtauth.New("test-secret", "eventmap", "eventmap-app")
	jwt.Now = tick
	uc := &account.UseCase{Users: acc, Tokens: acc.RefreshTokens(), JWT: jwt, Passwords: usecasetest.PlainPasswords{},
		Organizers: acc.Organizers(), Subscriptions: acc.Subscriptions(), Notifications: acc.Notifications(),
		Ratings: acc.RatingsRepo(), Attendance: acc.Attendance(), Events: events, Business: acc.Business(), Now: tick}
	return world{uc, acc, events, &clock}
}

func TestRegistrationRulesMatchKotlin(t *testing.T) {
	w := setup()
	for _, c := range []struct{ email, password, want string }{
		{"no-at-sign", "secret1", "Некорректный email"},
		{"a@b.kz", "12345", "Пароль минимум 6 символов"},
		{"a@b.kz", "🙂🙂🙂", ""}, // three emoji are six UTF-16 units, as in Kotlin
	} {
		_, msg, err := w.uc.Register(ctx, c.email, c.password, "")
		if err != nil || msg != c.want {
			t.Errorf("Register(%q, %q) = %q, %v; want %q", c.email, c.password, msg, err, c.want)
		}
	}
	if _, msg, _ := w.uc.Register(ctx, "a@b.kz", "secret1", ""); msg != "Пользователь уже существует" {
		t.Fatalf("duplicate: %q", msg)
	}
	u, _, _ := w.uc.Register(ctx, "  dina@astana.kz ", "secret1", " ")
	if u.Email != "dina@astana.kz" || u.Name != "  dina" || u.Username != "dina" {
		// Kotlin: name = email.substringBefore("@") of the untrimmed email; stored email is trimmed.
		t.Fatalf("user %+v", u)
	}
}

func TestLoginTrimsEmailAndRejectsWrongPassword(t *testing.T) {
	w := setup()
	u, _, _ := w.uc.Register(ctx, "dina@astana.kz", "secret1", "Дина")
	if got, _ := w.uc.Login(ctx, " dina@astana.kz\t", "secret1"); got == nil || got.ID != u.ID {
		t.Fatalf("login: %+v", got)
	}
	for _, c := range [][2]string{{"dina@astana.kz", "secret2"}, {"nobody@astana.kz", "secret1"}} {
		if got, _ := w.uc.Login(ctx, c[0], c[1]); got != nil {
			t.Errorf("login %v must fail", c)
		}
	}
}

func TestRefreshRotatesRevokesAndExpires(t *testing.T) {
	w := setup()
	first, err := w.uc.IssueTokens(ctx, "u1")
	if err != nil || first.ExpiresIn != 900 || first.AccessToken == "" {
		t.Fatalf("issue: %+v %v", first, err)
	}
	second, _ := w.uc.Refresh(ctx, first.RefreshToken)
	if second == nil || second.RefreshToken == first.RefreshToken {
		t.Fatalf("rotation: %+v", second)
	}
	if again, _ := w.uc.Refresh(ctx, first.RefreshToken); again != nil {
		t.Fatal("a used refresh token must be revoked")
	}
	if err := w.uc.Logout(ctx, second.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if after, _ := w.uc.Refresh(ctx, second.RefreshToken); after != nil {
		t.Fatal("logout must revoke")
	}
	third, _ := w.uc.IssueTokens(ctx, "u1")
	*w.clock = now.Add(31 * 24 * time.Hour)
	if late, _ := w.uc.Refresh(ctx, third.RefreshToken); late != nil {
		t.Fatal("expired refresh token must fail")
	}
	if junk, _ := w.uc.Refresh(ctx, "not-a-token"); junk != nil {
		t.Fatal("unknown token must fail")
	}
}

func TestProfileCountersAndEdits(t *testing.T) {
	w := setup()
	u, _, _ := w.uc.Register(ctx, "dina@astana.kz", "secret1", "Дина")
	p, _ := w.uc.Profile(ctx, u.ID)
	if p.IsOrganizer || p.IsVerified || p.Events != 0 {
		t.Fatalf("fresh profile %+v", p)
	}
	e := entity.NewEvent()
	e.Title, e.OrganizerID = "Моё", &u.ID
	_, _ = w.events.Create(ctx, e)
	w.acc.BusinessOf[u.ID] = "pending"
	p, _ = w.uc.Profile(ctx, u.ID)
	if !p.IsOrganizer || p.IsVerified || p.Events != 1 {
		t.Fatalf("organizer profile %+v", p)
	}
	w.acc.BusinessOf[u.ID] = "approved"
	if p, _ = w.uc.Profile(ctx, u.ID); !p.IsVerified {
		t.Fatal("approved business must verify")
	}

	blank, bio := "   ", "  о себе  "
	p, _ = w.uc.UpdateProfile(ctx, u.ID, &blank, &bio)
	if p.User.Name != "Дина" || p.User.Bio != "о себе" {
		t.Fatalf("blank name keeps the old one, bio is trimmed: %+v", p.User)
	}
	long := strings.Repeat("я", 300)
	p, _ = w.uc.UpdateProfile(ctx, u.ID, &long, nil)
	if len([]rune(p.User.Name)) != 255 || p.User.Bio != "о себе" {
		t.Fatalf("name is cut to 255, nil bio is kept: %d", len([]rune(p.User.Name)))
	}
	if p, _ = w.uc.UpdateProfile(ctx, "ghost", &long, nil); p != nil {
		t.Fatal("unknown user")
	}
}

func TestInterestsDropBlanksAndKeepThirty(t *testing.T) {
	w := setup()
	u, _, _ := w.uc.Register(ctx, "dina@astana.kz", "secret1", "")
	in := []string{" ", "музыка", ""}
	for i := 0; i < 40; i++ {
		in = append(in, "x")
	}
	_ = w.uc.SaveInterests(ctx, u.ID, in)
	got := w.acc.Users[u.ID].Interests
	if len(got) != 30 || got[0] != "музыка" {
		t.Fatalf("interests %d %v", len(got), got[:2])
	}
}

func TestHistoryIsVisitedEventsNewestFirstAndRatingMarksVisited(t *testing.T) {
	w := setup()
	mk := func(title, start string) string {
		e := entity.NewEvent()
		e.Title, e.StartAt = title, start
		c, _ := w.events.Create(ctx, e)
		return c.ID
	}
	early, late, going := mk("Ранний", "2026-07-01T20:00"), mk("Поздний", "2026-08-01T20:00"), mk("Иду", "2026-09-01T20:00")
	marks := w.acc.Attendance()
	_ = marks.Set(ctx, "u1", early, "was")
	_ = marks.Set(ctx, "u1", going, "going")
	if r, msg, _ := w.uc.Rate(ctx, late, "u1", 5, "супер", []string{" живая музыка ", "", "x"}); r == nil || msg != "" ||
		!reflect.DeepEqual(r.Tags, []string{"живая музыка", "x"}) {
		t.Fatalf("rate: %+v %q", r, msg)
	}
	h, _ := w.uc.History(ctx, "u1")
	if len(h) != 2 || h[0].ID != late || h[1].ID != early {
		t.Fatalf("history %v", h)
	}
	for _, v := range []int{0, 6} {
		if _, msg, _ := w.uc.Rate(ctx, late, "u1", v, "", nil); msg != "Оценка — от 1 до 5 звёзд" {
			t.Errorf("value %d: %q", v, msg)
		}
	}
	w.acc.EventExists = func(id string) bool { return id != "ghost" }
	if r, msg, _ := w.uc.Rate(ctx, "ghost", "u1", 3, "", nil); r != nil || msg != "" {
		t.Fatal("unknown event")
	}
	if _, ok := w.acc.Marks["u1|ghost"]; ok {
		t.Fatal("an unknown event must not enter history")
	}
}

func TestSubscriptionsFeedAndRequests(t *testing.T) {
	w := setup()
	w.acc.Orgs["org1"] = entity.Organizer{ID: "org1", Name: "Астана Опера"}
	if found, _ := w.uc.Subscribe(ctx, "u1", "nobody", true); found {
		t.Fatal("unknown organizer")
	}
	_, _ = w.uc.Subscribe(ctx, "u1", "org1", true)
	_, _ = w.uc.Subscribe(ctx, "u1", "org1", true) // twice is once
	if w.acc.Orgs["org1"].Subscribers != 1 {
		t.Fatalf("subscribers %d", w.acc.Orgs["org1"].Subscribers)
	}
	e := entity.NewEvent()
	e.Title, e.OrganizerID = "Опера", new(string)
	*e.OrganizerID = "org1"
	_, _ = w.events.Create(ctx, e)
	if feed, _ := w.uc.Feed(ctx, "u1"); len(feed) != 1 || feed[0].Title != "Опера" {
		t.Fatalf("feed %v", feed)
	}
	_, _ = w.uc.Subscribe(ctx, "u1", "org1", false)
	if feed, _ := w.uc.Feed(ctx, "u1"); len(feed) != 0 || w.acc.Orgs["org1"].Subscribers != 0 {
		t.Fatal("unsubscribe")
	}

	w.acc.Requests["r1"] = struct{ Target, From, Status string }{"u1", "u2", "pending"}
	if done, _ := w.uc.RespondRequest(ctx, "u3", "r1", true); done {
		t.Fatal("someone else's request")
	}
	if done, _ := w.uc.RespondRequest(ctx, "u1", "r1", true); !done {
		t.Fatal("approve")
	}
	if done, _ := w.uc.RespondRequest(ctx, "u1", "r1", false); done {
		t.Fatal("already answered")
	}
}

func TestSearchNeedsTwoCharactersAndRoutesByType(t *testing.T) {
	w := setup()
	e := entity.NewEvent()
	e.Title, e.Category = "Джазовый вечер", "музыка"
	_, _ = w.events.Create(ctx, e)
	w.acc.Orgs["o"] = entity.Organizer{ID: "o", Name: "Джаз-клуб"}
	_, _, _ = w.uc.Register(ctx, "jazzman@astana.kz", "secret1", "Джазмен")
	if h, _ := w.uc.Search(ctx, " д ", "events"); len(h.Events) != 0 {
		t.Fatal("one character finds nothing")
	}
	h, _ := w.uc.Search(ctx, "джаз", "unknown-type")
	if len(h.Events) != 1 {
		t.Fatal("unknown type searches events")
	}
	if h, _ = w.uc.Search(ctx, "джаз", "organizers"); len(h.Organizers) != 1 || len(h.Events) != 0 {
		t.Fatal("organizers")
	}
	if h, _ = w.uc.Search(ctx, "jazz", "people"); len(h.People) != 1 {
		t.Fatal("people by @username")
	}
	if h, _ = w.uc.Search(ctx, "муз", "genres"); !reflect.DeepEqual(h.Genres, []string{"музыка"}) {
		t.Fatalf("genres %v", h.Genres)
	}
}
