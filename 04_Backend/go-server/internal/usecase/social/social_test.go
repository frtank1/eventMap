package social_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/social"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// The rules of the Kotlin SocialUseCases and TicketUseCases (the Kotlin server had no tests for them).

var ctx = context.Background()

type world struct {
	uc     *social.UseCase
	events *usecasetest.Events
	store  *usecasetest.Social
}

func setup() world {
	acc := usecasetest.NewAccounts()
	events := usecasetest.NewEvents()
	store := usecasetest.NewSocial(acc)
	acc.EventExists = func(id string) bool { e, _ := events.ByID(ctx, id); return e != nil }
	return world{&social.UseCase{Events: events, Comments: store.CommentRepo(), Reminders: store.ReminderRepo(),
		Attendance: acc.Attendance(), Tickets: store.TicketRepo(), Notifications: acc.Notifications()}, events, store}
}

func (w world) event(status, price string, amount int, organizer string) string {
	e := entity.NewEvent()
	e.Title, e.Status = "Концерт", status
	e.Price = entity.Money{Type: price, Amount: amount, Currency: "KZT"}
	e.Location = entity.GeoPoint{Lat: 51.128, Lng: 71.430}
	e.OrganizerID = &organizer
	c, _ := w.events.Create(ctx, e)
	return c.ID
}

func code(err error) string {
	var r *social.Rejection
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

func TestAttendRules(t *testing.T) {
	w := setup()
	free, paid, live := w.event("soon", "free", 0, "org"), w.event("soon", "paid", 3000, "org"), w.event("live", "free", 0, "org")
	lat, lng := 51.128, 71.430
	far := 51.140 // ~1.3 km north

	if s, n, err := w.uc.Attend(ctx, "u1", free, "going", nil, nil); err != nil || *s != "going" || n != 1 {
		t.Fatalf("going: %v %d %v", s, n, err)
	}
	for _, c := range []struct {
		event, action string
		lat, lng      *float64
		want          string
	}{
		{paid, "going", nil, nil, "PAID_ONLY"},
		{live, "going", nil, nil, "ALREADY_STARTED"},
		{free, "here", &lat, &lng, "NOT_LIVE"},
		{live, "here", nil, nil, "GEO_REQUIRED"},
		{live, "here", &far, &lng, "TOO_FAR"},
		{free, "dance", nil, nil, "BAD_ACTION"},
	} {
		if _, _, err := w.uc.Attend(ctx, "u1", c.event, c.action, c.lat, c.lng); code(err) != c.want {
			t.Errorf("%s on %s: %v, want %s", c.action, c.event, err, c.want)
		}
	}
	_, _, err := w.uc.Attend(ctx, "u1", live, "here", &far, &lng)
	if !strings.HasPrefix(err.Error(), "TOO_FAR: Ты в 1334 м — кнопка активна в радиусе 300 м") {
		t.Fatalf("distance message: %v", err)
	}
	if s, _, err := w.uc.Attend(ctx, "u2", live, "here", &lat, &lng); err != nil || *s != "going" {
		t.Fatalf("here on site: %v %v", s, err)
	}
	if s, n, _ := w.uc.Attend(ctx, "u1", free, "cancel", nil, nil); s != nil || n != 0 {
		t.Fatalf("cancel: %v %d", s, n)
	}
	if _, _, err := w.uc.Attend(ctx, "u1", "ghost", "going", nil, nil); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal("unknown event")
	}
}

func TestCommentsLikesAndBell(t *testing.T) {
	w := setup()
	e := w.event("soon", "free", 0, "org")
	for _, c := range []struct{ body, want string }{{"   ", "Пустой комментарий"}, {strings.Repeat("😀", 1001), "Слишком длинный комментарий (макс 2000)"}} {
		if _, msg, _ := w.uc.AddComment(ctx, e, "u1", c.body, nil); msg != c.want {
			t.Errorf("%q: %q", c.body[:3], msg)
		}
	}
	first, _, _ := w.uc.AddComment(ctx, e, "u1", "  Круто  ", nil)
	if first.Body != "Круто" {
		t.Fatalf("trim: %q", first.Body)
	}
	reply, _, _ := w.uc.AddComment(ctx, e, "u2", "Согласен", &first.ID)
	if *reply.ParentID != first.ID {
		t.Fatal("reply")
	}
	ghost := "nope"
	if _, _, err := w.uc.AddComment(ctx, e, "u2", "x", &ghost); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal("unknown parent")
	}
	if n, _ := w.uc.ToggleLike(ctx, first.ID, "u2"); *n != 1 {
		t.Fatal("like")
	}
	list, _ := w.uc.ListComments(ctx, e, "u2")
	if len(list) != 2 || list[0].ID != reply.ID || !list[1].LikedByMe || list[0].LikedByMe {
		t.Fatalf("newest first and likedByMe: %+v", list)
	}
	if list, _ = w.uc.ListComments(ctx, e, ""); list[1].LikedByMe {
		t.Fatal("a guest likes nothing")
	}
	if n, _ := w.uc.ToggleLike(ctx, first.ID, "u2"); *n != 0 {
		t.Fatal("unlike")
	}
	if n, _ := w.uc.ToggleLike(ctx, "nope", "u2"); n != nil {
		t.Fatal("unknown comment")
	}
	if on, _ := w.uc.ToggleReminder(ctx, "u1", e); !on {
		t.Fatal("bell on")
	}
	if on, _ := w.uc.ToggleReminder(ctx, "u1", e); on {
		t.Fatal("bell off")
	}
}

func TestPurchaseWithGuestsMarksGoingAndRemindsEveryone(t *testing.T) {
	w := setup()
	paid := w.event("soon", "paid", 2500, "org")
	friend := "u2"
	order, going, err := w.uc.Purchase(ctx, paid, "u1", []*string{&friend, nil, &friend}, "mock")
	if err != nil || order.Qty != 4 || order.Amount != 10000 || order.State != "paid" || len(order.Tickets) != 4 {
		t.Fatalf("order %+v %v", order, err)
	}
	if going != 2 {
		// Fakes count attendance only; anonymous tickets are counted by the PostgreSQL query.
		t.Fatalf("going %d", going)
	}
	if w.store.Reminders["u1|"+paid] != "ticket" || w.store.Reminders["u2|"+paid] != "ticket" {
		t.Fatalf("bells %v", w.store.Reminders)
	}
	notes := w.store.Notes
	if len(notes) != 2 || !strings.Contains(notes[0].Text, "Билеты на «Концерт» у тебя") || notes[1].UserID != "u2" {
		t.Fatalf("notifications %+v", notes)
	}
	if s, _ := w.uc.TicketStatus(ctx, paid, "u2"); s != "paid" {
		t.Fatal("guest holds a ticket")
	}
	if s, _ := w.uc.TicketStatus(ctx, paid, "u3"); s != "none" {
		t.Fatal("stranger")
	}

	nine := make([]*string, 10)
	for _, c := range []struct {
		event  string
		guests []*string
		want   string
	}{{w.event("soon", "free", 0, "org"), nil, "FREE_EVENT"}, {w.event("ended", "paid", 100, "org"), nil, "ENDED"}, {paid, nine, "TOO_MANY"}} {
		if _, _, err := w.uc.Purchase(ctx, c.event, "u1", c.guests, "mock"); code(err) != c.want {
			t.Errorf("%s: %v", c.want, err)
		}
	}
}

func TestQRAndCheckinBelongToOwnerAndOrganizer(t *testing.T) {
	w := setup()
	paid := w.event("soon", "paid", 1000, "org")
	order, _, _ := w.uc.Purchase(ctx, paid, "u1", []*string{nil}, "mock")
	mine, anon := order.Tickets[0], order.Tickets[1]
	if qr, err := w.uc.TicketQR(ctx, mine.ID, "u1"); err != nil || qr != mine.QRSecret {
		t.Fatal("owner sees the QR")
	}
	for _, c := range []struct {
		ticket, user string
		want         error
	}{{mine.ID, "u2", social.ErrForbidden}, {anon.ID, "u1", social.ErrForbidden}, {"nope", "u1", usecase.ErrNotFound}} {
		if _, err := w.uc.TicketQR(ctx, c.ticket, c.user); !errors.Is(err, c.want) {
			t.Errorf("qr %s by %s: %v", c.ticket, c.user, err)
		}
	}
	if _, err := w.uc.Checkin(ctx, mine.ID, mine.QRSecret, "u1"); !errors.Is(err, social.ErrForbidden) {
		t.Fatal("only the organizer scans")
	}
	if _, err := w.uc.Checkin(ctx, mine.ID, "wrong", "org"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal("wrong QR")
	}
	used, err := w.uc.Checkin(ctx, mine.ID, mine.QRSecret, "org")
	if err != nil || used.Status != "used" {
		t.Fatalf("checkin %+v %v", used, err)
	}
	if _, err := w.uc.Checkin(ctx, mine.ID, mine.QRSecret, "org"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal("a ticket lets one guest in")
	}
}
