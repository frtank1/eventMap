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
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
)

func friendsUC(pool *pgxpool.Pool) (*friends.UseCase, *persistent.EventRepo, *persistent.AccountRepo) {
	acc, events := persistent.NewAccountRepo(pool), persistent.NewEventRepo(pool)
	return &friends.UseCase{Friends: acc.Friends(), Invitations: acc.Invitations(), Events: events, Users: acc,
		Attendance: acc.Attendance(), Notifications: acc.Notifications()}, events, acc
}

func TestFriendshipsAndLocationsOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, _, acc := friendsUC(pool)
	// "zz" > "aa": the pair is stored as (aa, zz) whoever asks first.
	zz, aa, cc := user(t, pool, "zz", "Зоя"), user(t, pool, "aa", "Аня"), user(t, pool, "cc", "")

	var rj *friends.Rejection
	if err := uc.Request(ctx, zz, "ghost"); !errors.As(err, &rj) || rj.Code != "USER_NOT_FOUND" {
		t.Fatalf("unknown user: %v", err)
	}
	// Both ask each other at once: one request, the other is "already".
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, pair := range [][2]string{{zz, aa}, {aa, zz}} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = uc.Request(ctx, pair[0], pair[1]) }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one request: %v / %v", errs[0], errs[1])
	}
	var a, b, by string
	if err := pool.QueryRow(ctx, "SELECT user_a, user_b, requested_by FROM friendships").Scan(&a, &b, &by); err != nil {
		t.Fatal(err)
	}
	if a != aa || b != zz {
		t.Fatalf("pair order %s %s", a, b)
	}
	receiver := zz
	if by == zz {
		receiver = aa
	}
	if done, _ := uc.Respond(ctx, by, receiver, true); done {
		t.Fatal("the sender cannot accept")
	}
	if done, err := uc.Respond(ctx, receiver, by, true); !done || err != nil {
		t.Fatalf("accept %v", err)
	}
	var accepted bool
	_ = pool.QueryRow(ctx, "SELECT accepted_at IS NOT NULL FROM friendships").Scan(&accepted)
	if !accepted {
		t.Fatal("accepted_at is stamped")
	}
	_ = uc.Request(ctx, cc, aa)
	if done, _ := uc.Respond(ctx, aa, cc, false); !done {
		t.Fatal("decline")
	}
	list, err := uc.List(ctx, aa)
	if err != nil || len(list) != 1 || list[0].UserID != zz || list[0].Name != "Зоя" || list[0].Status != "accepted" {
		t.Fatalf("list %+v %v", list, err)
	}

	if err := uc.Share(ctx, zz, 51.1, 71.4); err != nil {
		t.Fatal(err)
	}
	if err := uc.Share(ctx, zz, 51.2, 71.5); err != nil { // an upsert, not a second row
		t.Fatal(err)
	}
	_ = uc.Share(ctx, cc, 51.3, 71.6)
	locs, err := uc.Locations(ctx, aa)
	if err != nil || len(locs) != 1 || locs[0].Lat != 51.2 || locs[0].Name != "Зоя" {
		t.Fatalf("locations %+v %v", locs, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE friend_locations SET updated_at_ms = updated_at_ms - $1", int64(friends.LocationFreshMs+1000)); err != nil {
		t.Fatal(err)
	}
	if locs, _ = uc.Locations(ctx, aa); len(locs) != 0 {
		t.Fatalf("stale fixes are hidden: %+v", locs)
	}
	if err := uc.Stop(ctx, zz); err != nil {
		t.Fatal(err)
	}
	if err := uc.Wave(ctx, cc, aa); !errors.Is(err, friends.ErrNotFriends) {
		t.Fatal(err)
	}
	if err := uc.Wave(ctx, aa, zz); err != nil {
		t.Fatal(err)
	}
	notes, _ := acc.Notifications().ListFor(ctx, zz, 10)
	if len(notes) == 0 || notes[0].Text != "🫂 Аня зовёт с собой — открой карту" {
		t.Fatalf("wave note %+v", notes)
	}
}

func TestInvitationsOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc, events, _ := friendsUC(pool)
	org, g1, g2 := user(t, pool, "org", "Орг"), user(t, pool, "g1", "Гуля"), user(t, pool, "g2", "")
	e := entity.NewEvent()
	e.Title, e.OrganizerID, e.StartAt = "Свадьба", &org, "2026-12-20T19:00:00Z"
	ev, _ := events.Create(ctx, e)

	var rj *friends.Rejection
	if _, err := uc.CreateInvitation(ctx, org, ev.ID, "", []string{g1, "ghost"}, true); !errors.As(err, &rj) || rj.Code != "USER_NOT_FOUND" {
		t.Fatalf("unknown guest %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM invitations").Scan(&n)
	if n != 0 {
		t.Fatal("a failed invitation leaves no row")
	}
	inv, err := uc.CreateInvitation(ctx, org, ev.ID, "gold", []string{g1, g2, g1}, true)
	if err != nil || inv.EventTitle != "Свадьба" || inv.TemplateID != "gold" || len(inv.Guests) != 2 {
		t.Fatalf("create %+v %v", inv, err)
	}
	if err := uc.RSVPByUser(ctx, inv.ID, g1, "yes", 2); err != nil {
		t.Fatal(err)
	}
	if err := uc.RSVPByUser(ctx, inv.ID, org, "yes", 0); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if err := uc.RSVPByLink(ctx, *inv.LinkToken, " Тётя ", "no", -3); err != nil {
		t.Fatal(err)
	}
	card, err := uc.InvitationByToken(ctx, *inv.LinkToken)
	if err != nil || card == nil || len(card.Guests) != 3 {
		t.Fatalf("by token %+v %v", card, err)
	}
	byName := map[string]entity.InvitationGuest{}
	for _, g := range card.Guests {
		byName[g.Name] = g
	}
	if byName["Гуля"].PlusOne != 2 || *byName["Гуля"].RSVP != "yes" || byName["Тётя"].UserID != nil || byName["Тётя"].PlusOne != 0 {
		t.Fatalf("guests %+v", card.Guests)
	}
	if _, ok := byName[""]; !ok {
		t.Fatal("an account without a name keeps its empty name, as in Kotlin")
	}
	if got, _ := uc.InvitationForGuest(ctx, inv.ID, g2); got == nil {
		t.Fatal("g2 is on the list")
	}
	if got, _ := uc.Dashboard(ctx, ev.ID, org); got == nil || got.ID != inv.ID {
		t.Fatal("dashboard")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM events WHERE id = $1", ev.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := uc.InvitationByToken(ctx, *inv.LinkToken); got != nil {
		t.Fatal("invitations go with their event")
	}
}
