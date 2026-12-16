package friends_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// The rules of the Kotlin FriendUseCases (the Kotlin server had no tests for them).

var ctx = context.Background()

type world struct {
	uc     *friends.UseCase
	acc    *usecasetest.Accounts
	store  *usecasetest.Friends
	events *usecasetest.Events
}

func setup() world {
	acc, events := usecasetest.NewAccounts(), usecasetest.NewEvents()
	store := usecasetest.NewFriends(acc)
	return world{&friends.UseCase{Friends: store.FriendRepo(), Invitations: store.InvitationRepo(), Events: events, Users: acc,
		Attendance: acc.Attendance(), Notifications: acc.Notifications()}, acc, store, events}
}

func (w world) user(name string) string {
	u, _ := w.acc.Create(ctx, name+"@x.kz", name, "h")
	return u.ID
}

func code(t *testing.T, err error) string {
	t.Helper()
	var rj *friends.Rejection
	if !errors.As(err, &rj) {
		t.Fatalf("want a rejection, got %v", err)
	}
	return rj.Code
}

func TestFriendRequestRespondAndList(t *testing.T) {
	w := setup()
	a, b, c := w.user("Аня"), w.user("Боря"), w.user("")
	if code(t, w.uc.Request(ctx, a, a)) != "SELF" || code(t, w.uc.Request(ctx, a, " ")) != "BAD_REQUEST" ||
		code(t, w.uc.Request(ctx, a, "ghost")) != "USER_NOT_FOUND" {
		t.Fatal("request rules")
	}
	if err := w.uc.Request(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if code(t, w.uc.Request(ctx, b, a)) != "ALREADY" {
		t.Fatal("the reverse request is the same pair")
	}
	if len(w.acc.Notes) != 1 || w.acc.Notes[0].UserID != b || w.acc.Notes[0].Text != "🙂 Новая заявка в друзья" {
		t.Fatalf("notes %+v", w.acc.Notes)
	}
	mine, _ := w.uc.List(ctx, a)
	theirs, _ := w.uc.List(ctx, b)
	if mine[0].Status != "pending_out" || theirs[0].Status != "pending_in" || theirs[0].Name != "Аня" {
		t.Fatalf("pending: %+v / %+v", mine, theirs)
	}
	if done, _ := w.uc.Respond(ctx, a, b, true); done {
		t.Fatal("the sender cannot accept their own request")
	}
	if done, _ := w.uc.Respond(ctx, b, a, true); !done {
		t.Fatal("accept")
	}
	if done, _ := w.uc.Respond(ctx, b, a, true); done {
		t.Fatal("nothing pending any more")
	}
	if mine, _ = w.uc.List(ctx, a); mine[0].Status != "accepted" {
		t.Fatalf("accepted: %+v", mine)
	}
	_ = w.uc.Request(ctx, c, a)
	if done, _ := w.uc.Respond(ctx, a, c, false); !done {
		t.Fatal("decline")
	}
	if mine, _ = w.uc.List(ctx, a); len(mine) != 1 {
		t.Fatalf("a declined request is gone: %+v", mine)
	}
}

func TestWaveAndLocationsAreForFriendsOnly(t *testing.T) {
	w := setup()
	now := time.UnixMilli(1_800_000_000_000)
	w.store.Now = func() time.Time { return now }
	a, b, stranger := w.user("Аня"), w.user(""), w.user("Чужой")
	_ = w.uc.Request(ctx, a, b)
	if err := w.uc.Wave(ctx, b, a); !errors.Is(err, friends.ErrNotFriends) {
		t.Fatal("pending is not friends")
	}
	_, _ = w.uc.Respond(ctx, b, a, true)
	if err := w.uc.Wave(ctx, b, a); err != nil {
		t.Fatal(err)
	}
	if last := w.acc.Notes[len(w.acc.Notes)-1]; last.UserID != a || last.Text != "🫂 Друг зовёт с собой — открой карту" {
		t.Fatalf("a nameless friend waves as «Друг»: %+v", last)
	}

	_ = w.uc.Share(ctx, b, 51.1, 71.4)
	_ = w.uc.Share(ctx, stranger, 51.2, 71.5)
	locs, _ := w.uc.Locations(ctx, a)
	if len(locs) != 1 || locs[0].UserID != b {
		t.Fatalf("friends only: %+v", locs)
	}
	now = now.Add(friends.LocationFreshMs*time.Millisecond + time.Millisecond)
	if locs, _ = w.uc.Locations(ctx, a); len(locs) != 0 {
		t.Fatalf("a stale fix is hidden: %+v", locs)
	}
	_ = w.uc.Share(ctx, b, 51.1, 71.4)
	_ = w.uc.Stop(ctx, b)
	if locs, _ = w.uc.Locations(ctx, a); len(locs) != 0 {
		t.Fatal("stopped sharing")
	}
}

func TestFriendsGoing(t *testing.T) {
	w := setup()
	me := w.user("Я")
	att := w.acc.Attendance()
	for i, name := range []string{"Аня", "Боря", "Вика", "Гоша"} {
		f := w.user(name)
		_ = w.uc.Request(ctx, me, f)
		_, _ = w.uc.Respond(ctx, f, me, true)
		if i < 4 {
			_ = att.Set(ctx, f, "ev", "going")
		}
	}
	pending := w.user("Ждёт")
	_ = w.uc.Request(ctx, me, pending)
	_ = att.Set(ctx, pending, "ev", "going")
	_ = att.Set(ctx, w.user("Чужой"), "ev", "going")
	n, names, err := w.uc.FriendsGoing(ctx, me, "ev")
	if err != nil || n != 4 || len(names) != 3 {
		t.Fatalf("friends going: %d %v %v", n, names, err)
	}
	if n, names, _ = w.uc.FriendsGoing(ctx, me, "other"); n != 0 || names == nil {
		t.Fatalf("none: %d %v", n, names)
	}
}

func TestInvitationsAndRSVP(t *testing.T) {
	w := setup()
	org, guest, other := w.user("Орг"), w.user("Гость"), w.user("Чужой")
	e := entity.NewEvent()
	e.Title, e.OrganizerID = "Свадьба", &org
	ev, _ := w.events.Create(ctx, e)

	if _, err := w.uc.CreateInvitation(ctx, org, "nope", "", nil, true); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := w.uc.CreateInvitation(ctx, other, ev.ID, "", nil, true); code(t, err) != "FORBIDDEN" {
		t.Fatal(err)
	}
	if _, err := w.uc.CreateInvitation(ctx, org, ev.ID, "", nil, false); code(t, err) != "NO_GUESTS" {
		t.Fatal(err)
	}
	if _, err := w.uc.CreateInvitation(ctx, org, ev.ID, "", []string{"ghost"}, false); code(t, err) != "USER_NOT_FOUND" {
		t.Fatal(err)
	}
	inv, err := w.uc.CreateInvitation(ctx, org, ev.ID, " ", []string{guest, guest}, true)
	if err != nil || inv.TemplateID != "classic" || len(inv.Guests) != 1 || inv.LinkToken == nil || len(*inv.LinkToken) != 32 {
		t.Fatalf("create %+v %v", inv, err)
	}
	if _, err := w.uc.CreateInvitation(ctx, org, ev.ID, "", []string{guest}, true); code(t, err) != "ALREADY_EXISTS" {
		t.Fatal(err)
	}

	if got, _ := w.uc.InvitationForGuest(ctx, inv.ID, other); got != nil {
		t.Fatal("not on the list")
	}
	if got, _ := w.uc.InvitationForGuest(ctx, inv.ID, guest); got == nil {
		t.Fatal("on the list")
	}
	if code(t, w.uc.RSVPByUser(ctx, inv.ID, guest, "maybe", 0)) != "BAD_ANSWER" ||
		code(t, w.uc.RSVPByUser(ctx, inv.ID, guest, "yes", 6)) != "BAD_PLUS_ONE" {
		t.Fatal("rsvp rules")
	}
	if err := w.uc.RSVPByUser(ctx, inv.ID, other, "yes", 0); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if err := w.uc.RSVPByUser(ctx, inv.ID, guest, "yes", 2); err != nil {
		t.Fatal(err)
	}
	if code(t, w.uc.RSVPByLink(ctx, *inv.LinkToken, " ", "yes", 0)) != "NAME_REQUIRED" {
		t.Fatal("name")
	}
	if err := w.uc.RSVPByLink(ctx, "nope", "Тётя", "yes", 0); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if err := w.uc.RSVPByLink(ctx, *inv.LinkToken, " Тётя Маша ", "yes", 9); err != nil {
		t.Fatal(err)
	}
	if _, err := w.uc.Dashboard(ctx, ev.ID, guest); !errors.Is(err, friends.ErrForbidden) {
		t.Fatal(err)
	}
	d, err := w.uc.Dashboard(ctx, ev.ID, org)
	if err != nil || len(d.Guests) != 2 || d.Guests[1].Name != "Тётя Маша" || d.Guests[1].PlusOne != 5 {
		t.Fatalf("dashboard %+v %v", d, err)
	}
	e2 := entity.NewEvent()
	e2.OrganizerID = &org
	ev2, _ := w.events.Create(ctx, e2)
	if _, err := w.uc.Dashboard(ctx, ev2.ID, org); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal("no invitation yet")
	}
}

func TestPushesGoOutAndNeverFailTheRequest(t *testing.T) {
	w := setup()
	pushes := &usecasetest.Pushes{}
	w.uc.Push = pushes
	me, friend, guest := w.user("Аня"), w.user("Боря"), w.user("Гость")
	if err := w.uc.Request(ctx, me, friend); err != nil {
		t.Fatal(err)
	}
	_, _ = w.uc.Respond(ctx, friend, me, true)
	if err := w.uc.Wave(ctx, me, friend); err != nil {
		t.Fatal(err)
	}
	e := entity.NewEvent()
	e.Title, e.OrganizerID = "Свадьба", &me
	ev, _ := w.events.Create(ctx, e)
	if _, err := w.uc.CreateInvitation(ctx, me, ev.ID, "", []string{guest}, false); err != nil {
		t.Fatal(err)
	}
	want := []usecasetest.Sent{
		{User: friend, Title: "Новая заявка в друзья", Body: "Вас добавили в друзья в EventMap"},
		{User: friend, Title: "🫂 Аня зовёт с собой", Body: "Открой карту — движ рядом"},
		{User: guest, Title: "Вас пригласили на событие", Body: "Свадьба"},
	}
	if len(pushes.Log) != len(want) {
		t.Fatalf("pushes %+v", pushes.Log)
	}
	for i := range want {
		if pushes.Log[i] != want[i] {
			t.Fatalf("push %d: %+v, want %+v", i, pushes.Log[i], want[i])
		}
	}
	pushes.Fail = errors.New("fcm down")
	if err := w.uc.Wave(ctx, friend, me); err != nil {
		t.Fatalf("a failed push does not fail the wave: %v", err)
	}
}
