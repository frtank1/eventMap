//go:build integration

package persistent_test

import (
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
	"github.com/frtank1/eventmap/backend/internal/usecase/game"
)

func TestGameProfileAndLeaderboardsOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	acc := persistent.NewAccountRepo(pool)
	uc := &game.UseCase{Game: acc.Game(), Capsules: acc.Capsules(), Friends: acc.Friends(), Users: acc, Now: time.Now}
	fr := &friends.UseCase{Friends: acc.Friends(), Notifications: acc.Notifications()}
	me, a, b := user(t, pool, "me", "Я"), user(t, pool, "a", "Аня"), user(t, pool, "b", "Боря")
	_ = fr.Request(ctx, me, a)
	_, _ = fr.Respond(ctx, a, me, true)
	xp := acc.XP()
	for _, x := range []struct {
		u string
		n int
	}{{me, 100}, {me, 15}, {a, 700}, {b, 115}} {
		if err := xp.Add(ctx, x.u, "quest_point", nil, x.n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO districts (id, name, geojson) VALUES ('d1', 'Есиль', '{}'), ('d2', 'Алматы', '{}'), ('d3', 'Сарыарка', '{}');
		INSERT INTO district_visits (user_id, district_id) VALUES ('me', 'd1'), ('me', 'd2'), ('a', 'd2');
		INSERT INTO badges (id, code, title, emoji) VALUES ('bg1', 'first', 'Первый', '🏅');
		INSERT INTO user_badges (user_id, badge_id) VALUES ('me', 'bg1');
		INSERT INTO missions (id, user_id, kind, progress, target, reward_xp, multiplier) VALUES
			('m1', 'me', 'friend_event', 1, 3, 50, 2.5), ('m2', 'me', 'new_district', 0, 1, 20, 1);
		INSERT INTO missions (id, user_id, kind, target, status) VALUES ('m3', 'me', 'old', 1, 'done');`); err != nil {
		t.Fatal(err)
	}
	p, err := uc.Profile(ctx, me)
	if err != nil || p.XP != 115 || p.Level != 2 || p.DistrictsVisited != 2 || p.DistrictsTotal != 3 ||
		len(p.Badges) != 1 || *p.Badges[0].Emoji != "🏅" {
		t.Fatalf("profile %+v %v", p, err)
	}
	ms, err := uc.Missions(ctx, me)
	if err != nil || len(ms) != 2 {
		t.Fatalf("active missions %+v %v", ms, err)
	}
	for _, m := range ms {
		if m.ID == "m1" && (m.Multiplier != 2.5 || m.RewardXP != 50 || m.Progress != 1) {
			t.Fatalf("mission %+v", m)
		}
	}
	d, err := uc.DistrictLeaderboard(ctx)
	if err != nil || len(d) != 2 || d[0].DistrictID != "d2" || d[0].Visits != 2 || d[1].DistrictID != "d1" {
		t.Fatalf("districts %+v %v", d, err)
	}
	global, err := uc.UserLeaderboard(ctx, me, "global")
	// me and b tie at 115: the user id breaks the tie ("b" < "me").
	if err != nil || len(global) != 3 || global[0].UserID != a || global[1].UserID != b || global[2].UserID != me || !global[2].IsMe {
		t.Fatalf("global %+v %v", global, err)
	}
	mine, err := uc.UserLeaderboard(ctx, me, "friends")
	if err != nil || len(mine) != 2 || mine[0].UserID != a || mine[0].Name != "Аня" || mine[1].XP != 115 || mine[1].Name != "Я" {
		t.Fatalf("friends %+v %v", mine, err)
	}
}

// The Flyway schema stores opens_at and opened_at as timestamptz; the capsule survives the round trip in ms.
func TestCapsulesOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	acc := persistent.NewAccountRepo(pool)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	uc := &game.UseCase{Game: acc.Game(), Capsules: acc.Capsules(), Friends: acc.Friends(), Users: acc, Now: func() time.Time { return now }}
	me, other := user(t, pool, "me", "Я"), user(t, pool, "other", "Чужой")
	text := "Через год"
	later, err := uc.CreateCapsule(ctx, entity.TimeCapsule{OwnerID: me, Lat: 51.128, Lng: 71.43, BodyText: &text, RecipientType: "self_1y"})
	if err != nil {
		t.Fatal(err)
	}
	public, _ := uc.CreateCapsule(ctx, entity.TimeCapsule{OwnerID: me, Lat: 51.129, Lng: 71.43, BodyText: &text, RecipientType: "public"})
	stored, err := acc.Capsules().ByID(ctx, later.ID)
	if err != nil || stored.OpensAtMs == nil || *stored.OpensAtMs != now.UnixMilli()+365*24*3600*1000 || *stored.RecipientID != me {
		t.Fatalf("stored %+v %v", stored, err)
	}
	list, err := uc.NearbyCapsules(ctx, other, &entity.Bbox{SwLat: 51, SwLng: 71, NeLat: 52, NeLng: 72})
	if err != nil || len(list) != 1 || list[0].ID != public.ID || list[0].BodyText != nil {
		t.Fatalf("others see the public pin without content: %+v %v", list, err)
	}
	if all, _ := uc.NearbyCapsules(ctx, me, nil); len(all) != 2 {
		t.Fatalf("mine everywhere: %d", len(all))
	}
	lat, lng := 51.129, 71.43
	if _, err := uc.OpenCapsule(ctx, other, public.ID, &lat, &lng); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.OpenCapsule(ctx, me, public.ID, &lat, &lng); err != nil {
		t.Fatal(err)
	}
	var by string
	_ = pool.QueryRow(ctx, "SELECT opened_by FROM time_capsules WHERE id = $1", public.ID).Scan(&by)
	if by != other {
		t.Fatalf("the first opener is kept: %s", by)
	}
	now = now.Add(366 * 24 * time.Hour)
	lat = 51.128
	if c, err := uc.OpenCapsule(ctx, me, later.ID, &lat, &lng); err != nil || !c.Opened {
		t.Fatalf("a year later %+v %v", c, err)
	}
}

func TestDeviceTokensOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	d := persistent.NewAccountRepo(pool).DeviceTokens()
	if err := d.Register(ctx, "u1", "phone", "android"); err != nil {
		t.Fatal(err)
	}
	_ = d.Register(ctx, "u1", "tablet", "ios")
	_ = d.Register(ctx, "u2", "phone", "ios") // the phone changed hands
	one, _ := d.TokensFor(ctx, "u1")
	two, _ := d.TokensFor(ctx, "u2")
	var platform string
	_ = pool.QueryRow(ctx, "SELECT platform FROM device_tokens WHERE token = 'phone'").Scan(&platform)
	if len(one) != 1 || one[0] != "tablet" || len(two) != 1 || platform != "ios" {
		t.Fatalf("u1 %v, u2 %v, platform %s", one, two, platform)
	}
	_ = d.Delete(ctx, "tablet")
	if left, _ := d.TokensFor(ctx, "u1"); len(left) != 0 {
		t.Fatalf("deleted: %v", left)
	}
}
