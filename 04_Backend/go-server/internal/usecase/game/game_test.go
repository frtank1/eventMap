package game_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
	"github.com/frtank1/eventmap/backend/internal/usecase/game"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// The rules of the Kotlin GameUseCases (the Kotlin server had no tests for them).

var ctx = context.Background()

type world struct {
	uc  *game.UseCase
	g   *usecasetest.Game
	acc *usecasetest.Accounts
	fr  *friends.UseCase
	now time.Time
}

func setup() *world {
	acc := usecasetest.NewAccounts()
	g, fs := usecasetest.NewGame(acc), usecasetest.NewFriends(acc)
	w := &world{g: g, acc: acc, now: time.UnixMilli(1_800_000_000_000)}
	w.uc = &game.UseCase{Game: g.GameRepo(), Capsules: g.CapsuleRepo(), Friends: fs.FriendRepo(), Users: acc,
		Now: func() time.Time { return w.now }}
	w.fr = &friends.UseCase{Friends: fs.FriendRepo(), Users: acc, Notifications: acc.Notifications()}
	return w
}

func (w *world) user(name string) string {
	u, _ := w.acc.Create(ctx, name+"@x.kz", name, "h")
	return u.ID
}

func (w *world) befriend(a, b string) {
	_ = w.fr.Request(ctx, a, b)
	_, _ = w.fr.Respond(ctx, b, a, true)
}

func code(t *testing.T, err error) string {
	t.Helper()
	var rj *game.Rejection
	if !errors.As(err, &rj) {
		t.Fatalf("want a rejection, got %v", err)
	}
	return rj.Code
}

func TestLevelFor(t *testing.T) {
	for _, c := range []struct {
		xp    int64
		level int
		title string
		next  int64
	}{
		{0, 1, "Новичок", 100}, {99, 1, "Новичок", 100}, {100, 2, "Прохожий", 300}, {2999, 5, "Знаток района", 3000},
		{6000, 7, "Хозяин города", 6000}, {99999, 7, "Хозяин города", 6000},
	} {
		if l, title, next := entity.LevelFor(c.xp); l != c.level || title != c.title || next != c.next {
			t.Errorf("LevelFor(%d) = %d %s %d", c.xp, l, title, next)
		}
	}
}

func TestProfileAndLeaderboards(t *testing.T) {
	w := setup()
	me, a, b, stranger := w.user("Я"), w.user("Аня"), w.user(""), w.user("Чужой")
	w.befriend(me, a)
	w.befriend(b, me)
	_ = w.fr.Request(ctx, me, stranger) // pending: not on the friends board
	w.g.XP[me], w.g.XP[a], w.g.XP[stranger] = 150, 700, 9000
	w.g.Districts["d1"], w.g.Districts["d2"], w.g.Districts["d3"] = "Есиль", "Алматы", "Сарыарка"
	w.g.Visit(me, "d1")
	w.g.Visit(me, "d2")
	w.g.Visit(a, "d2")
	emoji := "🏅"
	w.g.BadgesOf[me] = []entity.Badge{{Code: "first", Title: "Первый", Emoji: &emoji}}

	p, err := w.uc.Profile(ctx, me)
	if err != nil || p.XP != 150 || p.Level != 2 || p.LevelTitle != "Прохожий" || p.NextLevelXP != 300 ||
		p.DistrictsVisited != 2 || p.DistrictsTotal != 3 || len(p.Badges) != 1 {
		t.Fatalf("profile %+v %v", p, err)
	}
	if fog, _ := w.uc.Fog(ctx, me); len(fog) != 2 {
		t.Fatalf("fog %v", fog)
	}
	if d, _ := w.uc.DistrictLeaderboard(ctx); d[0].DistrictID != "d2" || d[0].Visits != 2 || d[0].Name != "Алматы" {
		t.Fatalf("districts %+v", d)
	}

	rows, err := w.uc.UserLeaderboard(ctx, me, "friends")
	if err != nil || len(rows) != 3 || rows[0].UserID != a || rows[0].Level != 4 || rows[1].UserID != me || !rows[1].IsMe ||
		rows[2].UserID != b || rows[2].XP != 0 || rows[2].Name != "" {
		t.Fatalf("friends board %+v %v", rows, err)
	}
	rows, _ = w.uc.UserLeaderboard(ctx, me, "anything")
	if len(rows) != 3 || rows[0].UserID != stranger || rows[0].Level != 7 || rows[2].UserID != me || !rows[2].IsMe {
		t.Fatalf("global board %+v", rows)
	}
}

func TestCapsules(t *testing.T) {
	w := setup()
	me, friend, other := w.user("Я"), w.user("Друг"), w.user("Чужой")
	w.befriend(me, friend)
	text := "Привет из прошлого"
	c := func(typ string, to *string) entity.TimeCapsule {
		return entity.TimeCapsule{OwnerID: me, Lat: 51.128, Lng: 71.430, BodyText: &text, RecipientType: typ, RecipientID: to}
	}
	blank := " "
	if _, err := w.uc.CreateCapsule(ctx, entity.TimeCapsule{OwnerID: me, BodyText: &blank, RecipientType: "public"}); code(t, err) != "EMPTY" {
		t.Fatal(err)
	}
	if _, err := w.uc.CreateCapsule(ctx, c("user", nil)); code(t, err) != "RECIPIENT_REQUIRED" {
		t.Fatal(err)
	}
	if _, err := w.uc.CreateCapsule(ctx, c("user", &other)); code(t, err) != "NOT_FRIEND" {
		t.Fatal(err)
	}
	if _, err := w.uc.CreateCapsule(ctx, c("everyone", nil)); code(t, err) != "BAD_RECIPIENT" {
		t.Fatal(err)
	}
	forFriend, err := w.uc.CreateCapsule(ctx, c("user", &friend))
	if err != nil || forFriend.OpensAtMs != nil {
		t.Fatalf("for a friend %+v %v", forFriend, err)
	}
	later, _ := w.uc.CreateCapsule(ctx, c("self_1y", &friend))
	if later.OpensAtMs == nil || *later.OpensAtMs != w.now.UnixMilli()+365*24*3600*1000 || *later.RecipientID != me {
		t.Fatalf("self in a year %+v", later)
	}
	public, _ := w.uc.CreateCapsule(ctx, c("public", &friend))
	if public.RecipientID != nil {
		t.Fatal("a public capsule has no addressee")
	}

	mine, _ := w.uc.NearbyCapsules(ctx, me, nil)
	theirs, _ := w.uc.NearbyCapsules(ctx, friend, &entity.Bbox{SwLat: 51, SwLng: 71, NeLat: 52, NeLng: 72})
	stranger, _ := w.uc.NearbyCapsules(ctx, other, &entity.Bbox{SwLat: 43, SwLng: 76, NeLat: 44, NeLng: 77})
	if len(mine) != 3 || mine[0].BodyText == nil || len(theirs) != 2 || theirs[0].BodyText != nil || len(stranger) != 0 {
		t.Fatalf("nearby: mine %d, friend %d (%+v), elsewhere %d", len(mine), len(theirs), theirs, len(stranger))
	}

	at := func(lat float64) (*float64, *float64) { lng := 71.430; return &lat, &lng }
	lat, lng := at(51.128)
	if _, err := w.uc.OpenCapsule(ctx, other, forFriend.ID, lat, lng); code(t, err) != "FORBIDDEN" {
		t.Fatal(err)
	}
	if _, err := w.uc.OpenCapsule(ctx, me, later.ID, lat, lng); code(t, err) != "TOO_EARLY" {
		t.Fatal(err)
	}
	if _, err := w.uc.OpenCapsule(ctx, friend, forFriend.ID, nil, nil); code(t, err) != "GEO_REQUIRED" {
		t.Fatal(err)
	}
	var rj *game.Rejection
	farLat, farLng := at(51.130) // ~222 m north
	if _, err := w.uc.OpenCapsule(ctx, friend, forFriend.ID, farLat, farLng); !errors.As(err, &rj) || rj.Message != "Ты в 222 м — подойди ближе (≤ 100 м)" {
		t.Fatalf("too far: %v", err)
	}
	opened, err := w.uc.OpenCapsule(ctx, friend, forFriend.ID, lat, lng)
	if err != nil || !opened.Opened || opened.BodyText == nil || w.g.OpenedBy[forFriend.ID] != friend {
		t.Fatalf("open %+v %v", opened, err)
	}
	if _, err := w.uc.OpenCapsule(ctx, other, public.ID, lat, lng); err != nil {
		t.Fatal(err)
	}
	if _, err := w.uc.OpenCapsule(ctx, me, "nope", lat, lng); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	w.now = w.now.Add(366 * 24 * time.Hour)
	if _, err := w.uc.OpenCapsule(ctx, me, later.ID, lat, lng); err != nil {
		t.Fatalf("a year later: %v", err)
	}
}
