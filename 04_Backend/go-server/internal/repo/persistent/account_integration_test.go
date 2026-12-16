//go:build integration

package persistent_test

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	"github.com/frtank1/eventmap/backend/internal/usecase/account"
	"github.com/frtank1/eventmap/backend/pkg/jwtauth"
	"github.com/frtank1/eventmap/backend/pkg/passwords"
)

func accountUC(pool *pgxpool.Pool) (*account.UseCase, *persistent.AccountRepo, *persistent.EventRepo) {
	acc, events := persistent.NewAccountRepo(pool), persistent.NewEventRepo(pool)
	return &account.UseCase{Users: acc, Tokens: acc.RefreshTokens(), JWT: jwtauth.New("it-secret", "eventmap", "eventmap-app"),
		Passwords: passwords.Bcrypt{Cost: 4}, Organizers: acc.Organizers(), Subscriptions: acc.Subscriptions(),
		Notifications: acc.Notifications(), Ratings: acc.Ratings(), Attendance: acc.Attendance(), Events: events,
		Business: acc.Business(), Now: time.Now}, acc, events
}

func TestAccountsAndSessionsOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, acc, _ := accountUC(pool)
	u, msg, err := uc.Register(ctx, "dina@astana.kz", "secret1", "")
	if err != nil || msg != "" || u.Username != "dina" || u.Name != "dina" {
		t.Fatalf("register %+v %q %v", u, msg, err)
	}
	var hash string
	if err := pool.QueryRow(ctx, "SELECT password_hash FROM users WHERE id = $1", u.ID).Scan(&hash); err != nil || !strings.HasPrefix(hash, "$2a$") {
		t.Fatalf("bcrypt $2a$ hash stored: %q %v", hash, err)
	}
	if got, _ := uc.Login(ctx, " dina@astana.kz ", "secret1"); got == nil {
		t.Fatal("login")
	}
	if _, msg, _ = uc.Register(ctx, "dina@astana.kz", "secret1", ""); msg != "Пользователь уже существует" {
		t.Fatalf("duplicate %q", msg)
	}

	pair, _ := uc.IssueTokens(ctx, u.ID)
	var stored, revoked int
	_ = pool.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE revoked) FROM refresh_tokens").Scan(&stored, &revoked)
	if stored != 1 || revoked != 0 {
		t.Fatalf("refresh rows %d/%d", stored, revoked)
	}
	var raw int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM refresh_tokens WHERE token_hash = $1", pair.RefreshToken).Scan(&raw)
	if raw != 0 {
		t.Fatal("the raw refresh token must never be stored")
	}
	next, _ := uc.Refresh(ctx, pair.RefreshToken)
	if next == nil {
		t.Fatal("refresh")
	}
	if again, _ := uc.Refresh(ctx, pair.RefreshToken); again != nil {
		t.Fatal("rotation must revoke the old token")
	}
	_, _ = pool.Exec(ctx, "UPDATE refresh_tokens SET expires_at_ms = 1")
	if late, _ := uc.Refresh(ctx, next.RefreshToken); late != nil {
		t.Fatal("expired")
	}

	// Profile edits, interests and the 255-character name cut.
	name, bio := strings.Repeat("я", 300), "  Люблю джаз "
	p, _ := uc.UpdateProfile(ctx, u.ID, &name, &bio)
	if len([]rune(p.User.Name)) != 255 || p.User.Bio != "Люблю джаз" {
		t.Fatalf("profile %d %q", len([]rune(p.User.Name)), p.User.Bio)
	}
	_ = uc.SaveInterests(ctx, u.ID, []string{" музыка ", "", "еда"})
	var csv string
	_ = pool.QueryRow(ctx, "SELECT interests FROM users WHERE id = $1", u.ID).Scan(&csv)
	if csv != "музыка,еда" {
		t.Fatalf("interests %q", csv)
	}
	if me, _ := acc.ByID(ctx, u.ID); !reflect.DeepEqual(me.Interests, []string{"музыка", "еда"}) {
		t.Fatalf("interests read back %v", me.Interests)
	}
	if hits, _ := uc.Search(ctx, "DIN", "people"); len(hits.People) != 1 {
		t.Fatal("people search by @username, case-insensitive")
	}
}

func TestSubscriptionsFeedNotificationsOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, acc, events := accountUC(pool)
	_, _ = pool.Exec(ctx, "INSERT INTO organizers (id, name, bio) VALUES ('org1', 'Астана Опера', '')")
	u, _, _ := uc.Register(ctx, "dina@astana.kz", "secret1", "Дина")

	e := entity.NewEvent()
	e.Title, e.Category, e.OrganizerID = "Опера", "шоу", ptr("org1")
	e.StartAt, e.EndAt = "2026-12-20T19:00:00Z", "2026-12-20T22:00:00Z"
	created, err := events.Create(ctx, e)
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent double taps subscribe once and keep the counter honest.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := uc.Subscribe(ctx, u.ID, "org1", true); err != nil {
				t.Error("a double tap must not fail:", err)
			}
		}()
	}
	wg.Wait()
	o, _ := uc.Organizer(ctx, "org1")
	if o.Subscribers != 1 || o.EventsCount != 1 {
		t.Fatalf("organizer %+v", o)
	}
	if feed, _ := uc.Feed(ctx, u.ID); len(feed) != 1 || feed[0].ID != created.ID {
		t.Fatalf("feed %v", feed)
	}
	if p, _ := uc.Profile(ctx, u.ID); p.SubscriptionsCount != 1 {
		t.Fatal("subscriptions count")
	}
	_, _ = uc.Subscribe(ctx, u.ID, "org1", false)
	if o, _ = uc.Organizer(ctx, "org1"); o.Subscribers != 0 {
		t.Fatal("unsubscribe count")
	}

	n := acc.Notifications()
	_ = n.Add(ctx, u.ID, "info", "первое")
	time.Sleep(2 * time.Millisecond)
	_ = n.Add(ctx, u.ID, "live", "второе")
	list, _ := uc.ListNotifications(ctx, u.ID)
	if len(list) != 2 || list[0].Text != "второе" || list[0].Read {
		t.Fatalf("notifications %+v", list)
	}
	_ = uc.ReadAllNotifications(ctx, u.ID)
	if list, _ = uc.ListNotifications(ctx, u.ID); !list[0].Read || !list[1].Read {
		t.Fatal("read-all")
	}

	_, _ = pool.Exec(ctx, "INSERT INTO subscription_requests (id, target_user_id, from_user_id, created_at_ms) VALUES ('r1', $1, 'ghost', 5)", u.ID)
	reqs, _ := uc.SubscriptionRequests(ctx, u.ID)
	if len(reqs) != 1 || reqs[0].FromName != "" {
		t.Fatalf("requests from a deleted user keep an empty name: %+v", reqs)
	}
	if ok, _ := uc.RespondRequest(ctx, u.ID, "r1", true); !ok {
		t.Fatal("approve")
	}
	if ok, _ := uc.RespondRequest(ctx, u.ID, "r1", false); ok {
		t.Fatal("answered once")
	}
}

func TestRatingsAttendanceAndCachesOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, acc, events := accountUC(pool)
	e := entity.NewEvent()
	e.Title, e.StartAt, e.EndAt = "Концерт", "2026-12-20T19:00:00Z", "2026-12-20T22:00:00Z"
	created, _ := events.Create(ctx, e)
	var ids []string
	for _, email := range []string{"a@x.kz", "b@x.kz", "c@x.kz"} {
		u, _, _ := uc.Register(ctx, email, "secret1", "")
		ids = append(ids, u.ID)
	}
	for i, v := range []int{5, 4, 4} {
		if r, msg, err := uc.Rate(ctx, created.ID, ids[i], v, "", []string{" звук ", ""}); r == nil || msg != "" || err != nil {
			t.Fatalf("rate %v %q %v", r, msg, err)
		}
	}
	time.Sleep(2 * time.Millisecond)                              // created_at_ms orders the list
	_, _, _ = uc.Rate(ctx, created.ID, ids[0], 5, "ещё раз", nil) // upsert, not a second row
	var avg float64
	var count int
	_ = pool.QueryRow(ctx, "SELECT rating_avg, rating_count FROM events WHERE id = $1", created.ID).Scan(&avg, &count)
	if avg != 4.33 || count != 3 {
		t.Fatalf("cache avg %v count %d; Exposed avg() rounds to two decimals", avg, count)
	}
	list, _ := uc.EventRatings(ctx, created.ID)
	if len(list) != 3 || list[0].Review != "ещё раз" || list[0].AuthorName != "a" {
		t.Fatalf("ratings newest first %+v", list[0])
	}
	if r, msg, _ := uc.Rate(ctx, "no-such-event", ids[0], 3, "", nil); r != nil || msg != "" {
		t.Fatal("unknown event")
	}

	h, _ := uc.History(ctx, ids[1])
	if len(h) != 1 || h[0].ID != created.ID {
		t.Fatal("rating marks visited")
	}
	marks := acc.Attendance()
	_ = marks.Set(ctx, ids[2], created.ID, "going")
	if _, err := pool.Exec(ctx, `INSERT INTO ticket_orders (id, event_id, buyer_id, qty, amount, provider, status)
		VALUES ('o1', $1, $2, 1, 0, 'card', 'paid')`, created.ID, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO tickets (id, order_id, event_id, owner_user_id, qr_secret, status)
		VALUES ('t1', 'o1', $1, NULL, 'qr1', 'active'), ('t2', 'o1', $1, NULL, 'qr2', 'refunded')`, created.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := marks.CountGoing(ctx, created.ID); err != nil || n != 2 {
		t.Fatalf("going = attendance + anonymous tickets: %d %v", n, err)
	}
	var cached int
	_ = pool.QueryRow(ctx, "SELECT going_count FROM events WHERE id = $1", created.ID).Scan(&cached)
	if cached != 2 {
		t.Fatalf("going_count cache %d", cached)
	}
	if ps, _ := uc.Participants(ctx, created.ID, "was"); len(ps) != 2 {
		t.Fatalf("participants was %d", len(ps))
	}
}
