//go:build integration

package persistent_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/social"
)

func socialUC(pool *pgxpool.Pool) (*social.UseCase, *persistent.EventRepo) {
	acc, events := persistent.NewAccountRepo(pool), persistent.NewEventRepo(pool)
	return &social.UseCase{Events: events, Comments: acc.Comments(), Reminders: acc.Reminders(), Attendance: acc.Attendance(),
		Tickets: acc.Tickets(), Notifications: acc.Notifications()}, events
}

func user(t *testing.T, pool *pgxpool.Pool, id, name string) string {
	t.Helper()
	if _, err := pool.Exec(ctx, "INSERT INTO users (id, email, name, password_hash) VALUES ($1, $2, $3, 'h')", id, id+"@x.kz", name); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCommentsLikesAndBellOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, events := socialUC(pool)
	a, b := user(t, pool, "ua", "Аня"), user(t, pool, "ub", "Боря")
	e := entity.NewEvent()
	e.Title, e.StartAt, e.EndAt = "Концерт", "2026-12-20T19:00:00Z", "2026-12-20T22:00:00Z"
	ev, _ := events.Create(ctx, e)

	c, msg, err := uc.AddComment(ctx, ev.ID, a, " Круто ", nil)
	if err != nil || msg != "" || c.AuthorName != "Аня" || c.Body != "Круто" {
		t.Fatalf("comment %+v %q %v", c, msg, err)
	}
	ghost := "nope"
	if _, _, err := uc.AddComment(ctx, ev.ID, b, "x", &ghost); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatalf("unknown parent: %v", err)
	}
	if _, _, err := uc.AddComment(ctx, "no-event", b, "x", nil); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatalf("unknown event: %v", err)
	}

	// Ten people like at once: like_count equals the likes.
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		id := user(t, pool, "liker"+string(rune('a'+i)), "")
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := uc.ToggleLike(ctx, c.ID, id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var likes, stored int
	_ = pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM comment_likes), like_count FROM event_comments WHERE id = $1", c.ID).Scan(&likes, &stored)
	if likes != 10 || stored != 10 {
		t.Fatalf("likes %d, like_count %d", likes, stored)
	}
	if n, _ := uc.ToggleLike(ctx, c.ID, "likera"); *n != 9 {
		t.Fatalf("unlike → %d", *n)
	}
	list, _ := uc.ListComments(ctx, ev.ID, "likerb")
	if len(list) != 1 || !list[0].LikedByMe || list[0].LikeCount != 9 {
		t.Fatalf("list %+v", list)
	}

	if on, err := uc.ToggleReminder(ctx, a, ev.ID); !on || err != nil {
		t.Fatal("bell on")
	}
	if on, _ := uc.ToggleReminder(ctx, a, ev.ID); on {
		t.Fatal("bell off")
	}
	if _, err := uc.ToggleReminder(ctx, a, "no-event"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatalf("bell on an unknown event: %v", err)
	}
}

func TestTicketsOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, events := socialUC(pool)
	buyer, friend, org := user(t, pool, "buyer", "Дина"), user(t, pool, "friend", "Друг"), user(t, pool, "org", "Орг")
	e := entity.NewEvent()
	e.Title, e.Status, e.OrganizerID = "Опера", "soon", &org
	e.StartAt, e.EndAt = "2026-12-20T19:00:00Z", "2026-12-20T22:00:00Z"
	e.Price = entity.Money{Type: "paid", Amount: 5000, Currency: "KZT"}
	ev, _ := events.Create(ctx, e)

	order, going, err := uc.Purchase(ctx, ev.ID, buyer, []*string{&friend, nil}, "mock")
	if err != nil || order.Qty != 3 || order.Amount != 15000 || going != 3 {
		t.Fatalf("order %+v going %d %v", order, going, err)
	}
	var bells, notes int
	_ = pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM reminders WHERE source = 'ticket'), (SELECT count(*) FROM notifications)").Scan(&bells, &notes)
	if bells != 2 || notes != 2 {
		t.Fatalf("bells %d notes %d", bells, notes)
	}
	var cached int
	_ = pool.QueryRow(ctx, "SELECT going_count FROM events WHERE id = $1", ev.ID).Scan(&cached)
	if cached != 3 {
		t.Fatalf("going_count cache %d", cached)
	}
	// Kotlin quirk kept for parity: reads add the attendance marks on top of the cache, which
	// already holds them, so the event shows 3 + 2. See README, «найдено в Kotlin».
	if got, _ := events.ByID(ctx, ev.ID); got.GoingCount != 5 {
		t.Fatalf("goingCount on read %d", got.GoingCount)
	}
	mine, _ := uc.MyTickets(ctx, buyer)
	if len(mine) != 1 || mine[0].EventTitle != "Опера" {
		t.Fatalf("my tickets %+v", mine)
	}
	if _, _, err := uc.Purchase(ctx, ev.ID, buyer, []*string{ptr("ghost-user")}, "mock"); err == nil {
		t.Fatal("a guest without an account row is refused by the database")
	}
	var orders int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM ticket_orders").Scan(&orders)
	if orders != 1 {
		t.Fatalf("a failed order leaves nothing behind: %d orders", orders)
	}

	// Two scanners, one QR: exactly one lets the guest in.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := uc.Checkin(ctx, mine[0].ID, mine[0].QRSecret, org)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	okCount := 0
	for err := range results {
		if err == nil {
			okCount++
		} else if !errors.Is(err, usecase.ErrNotFound) {
			t.Fatal(err)
		}
	}
	if okCount != 1 {
		t.Fatalf("%d scans let the guest in", okCount)
	}
	if s, _ := uc.TicketStatus(ctx, ev.ID, buyer); s != "none" {
		t.Fatalf("a used ticket is no longer «paid»: %s", s)
	}
}
