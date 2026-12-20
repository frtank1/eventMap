package event_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase/event"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// Ported from the Kotlin EventChannelsTest: the same scenarios, on in-memory fakes.

var (
	ctx  = context.Background()
	now  = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	soon = now.Add(48 * time.Hour).Truncate(time.Hour)
)

func ptr[T any](v T) *T { return &v }

func setup() (*event.UseCase, *usecasetest.Events) {
	repo := usecasetest.NewEvents()
	repo.Now = func() time.Time { return now }
	venues := usecasetest.Venues{"landmark:mega": {BuildingID: "landmark:mega", Revision: "unmapped-1", Name: "Мега"}}
	return event.New(repo, venues, func() time.Time { return now }), repo
}

func draft() entity.Event {
	e := entity.NewEvent()
	e.Title, e.Category = "Ярмарка", "market"
	e.StartAt, e.EndAt = soon.Format(time.RFC3339), soon.Add(4*time.Hour).Format(time.RFC3339)
	e.Location = entity.GeoPoint{Lat: 51.128, Lng: 71.430, Name: "Парк"}
	e.OrganizerID = ptr("owner")
	return e
}

func park() *entity.Area {
	return &entity.Area{
		Polygon:   [][]float64{{71.428, 51.127}, {71.432, 51.127}, {71.432, 51.130}, {71.428, 51.130}},
		Entrances: []entity.Entrance{{Lng: 71.430, Lat: 51.127, Name: "Южный вход"}},
	}
}

func TestAccountsCannotSwitchOnScenesAndOldAppsKeepNewFields(t *testing.T) {
	uc, repo := setup()
	scene := draft()
	scene.Presentation, scene.SceneTemplate = "L", ptr("concert")
	if made, msg, err := uc.Create(ctx, scene); err != nil || msg == "" || made != nil {
		t.Fatalf("an account switched on a scene: %v %q %v", made, msg, err)
	}
	withArea := draft()
	withArea.Presentation, withArea.Area = "M", park()
	made, msg, err := uc.Create(ctx, withArea)
	if err != nil || msg != "" {
		t.Fatalf("create: %q %v", msg, err)
	}
	stored, _ := repo.ByID(ctx, made.ID)
	if !reflect.DeepEqual(stored.Area, park()) || stored.Presentation != "M" || stored.CreatedAtMs <= 0 {
		t.Fatalf("stored: %+v", stored)
	}

	// An app that predates V17 renames the event: the territory stays.
	renamed := draft()
	renamed.Title = "Ярмарка выходного дня"
	got, out, msg, err := uc.Update(ctx, "owner", made.ID, renamed, false, true)
	if err != nil || out != event.OK || !reflect.DeepEqual(got.Area, park()) || got.Presentation != "M" {
		t.Fatalf("keepV3 update: %+v %v %q %v", got, out, msg, err)
	}
	// A current app sends the full shape and may return to a point.
	got, out, _, _ = uc.Update(ctx, "owner", made.ID, draft(), false, false)
	if out != event.OK || got.Area != nil || got.Presentation != "S" {
		t.Fatalf("back to a point: %+v %v", got, out)
	}
	fair := draft()
	fair.Presentation, fair.SceneTemplate = "L", ptr("fair")
	if _, out, _, _ := uc.Update(ctx, "owner", made.ID, fair, false, false); out != event.Invalid {
		t.Fatalf("an account switched on a scene by update: %v", out)
	}
	if _, out, _, _ := uc.Update(ctx, "stranger", made.ID, draft(), false, false); out != event.Forbidden {
		t.Fatalf("a stranger edited the event: %v", out)
	}
	if out, _ := uc.Delete(ctx, "stranger", made.ID); out != event.Forbidden {
		t.Fatalf("a stranger deleted the event: %v", out)
	}
	if out, _ := uc.Delete(ctx, "owner", made.ID); out != event.OK {
		t.Fatalf("delete: %v", out)
	}
	if out, _ := uc.Delete(ctx, "owner", made.ID); out != event.NotFound {
		t.Fatalf("second delete: %v", out)
	}
}

func suggestion() entity.Event {
	e := entity.NewEvent()
	e.Title, e.Description, e.Category = " Фестиваль во дворе ", "Музыка и еда", "music"
	e.StartAt, e.EndAt = soon.Format(time.RFC3339), soon.Add(3*time.Hour).Format(time.RFC3339)
	e.Location = entity.GeoPoint{Lat: 51.128, Lng: 71.43, Name: "Двор на Кенесары"}
	e.Venue = &entity.EventVenue{BuildingID: "landmark:mega"}
	e.SourceURL, e.Contact = ptr("https://example.org/fest"), ptr(" @guest ")
	// Whatever the form sends, it cannot pick these.
	e.OrganizerID, e.Presentation, e.SceneTemplate, e.Kind = ptr("someone"), "L", ptr("concert"), "gathering"
	return e
}

func TestGuestSuggestionWaitsForModeratorAndContactIsErased(t *testing.T) {
	uc, repo := setup()
	if out, msg, err := uc.Suggest(ctx, suggestion()); out != event.OK || msg != "" || err != nil {
		t.Fatalf("suggest: %v %q %v", out, msg, err)
	}
	if list, _ := repo.Search(ctx, entity.EventQuery{}); len(list) != 0 {
		t.Fatal("a suggestion reached the map before moderation")
	}
	pending, _ := repo.ByModeration(ctx, "pending", 10)
	if len(pending) != 1 {
		t.Fatalf("pending: %d", len(pending))
	}
	q := pending[0]
	want := entity.EventVenue{BuildingID: "landmark:mega"}
	if q.SourceType != "guest" || q.Presentation != "S" || q.OrganizerID != nil || q.Kind != "planned" ||
		q.SceneTemplate != nil || *q.Contact != "@guest" || q.Title != "Фестиваль во дворе" || !q.Venue.Equal(&want) {
		t.Fatalf("queued: %+v", q)
	}

	// Re-sent form: still one suggestion; wrong inputs are refused.
	_, _, _ = uc.Suggest(ctx, suggestion())
	almaty := suggestion()
	almaty.Location.Lat, almaty.Location.Lng = 43.2, 76.9
	past := suggestion()
	past.StartAt, past.EndAt = now.Add(-48*time.Hour).Format(time.RFC3339), now.Add(-45*time.Hour).Format(time.RFC3339)
	far := suggestion()
	far.StartAt, far.EndAt = now.AddDate(2, 0, 0).Format(time.RFC3339), ""
	long := suggestion()
	long.EndAt = soon.Add(40 * 24 * time.Hour).Format(time.RFC3339)
	for name, bad := range map[string]entity.Event{"almaty": almaty, "past": past, "far": far, "long": long} {
		if out, msg, _ := uc.Suggest(ctx, bad); out != event.Invalid || msg == "" {
			t.Errorf("%s: %v %q", name, out, msg)
		}
	}
	if pending, _ = repo.ByModeration(ctx, "pending", 10); len(pending) != 1 {
		t.Fatalf("pending after duplicates: %d", len(pending))
	}

	published, out, _, _ := uc.Moderate(ctx, q.ID, true, nil)
	if out != event.OK || published.ModerationStatus != "published" || published.ReviewedAtMs == nil || published.Contact != nil {
		t.Fatalf("approve: %+v %v", published, out)
	}
	if _, out, _, _ := uc.Moderate(ctx, q.ID, false, nil); out != event.NotPending {
		t.Fatalf("a decision taken twice: %v", out)
	}
	if _, out, _, _ := uc.Moderate(ctx, q.ID, false, ptr(strings.Repeat("x", 1001))); out != event.Invalid {
		t.Fatalf("long reason: %v", out)
	}

	second := suggestion()
	second.Title = "Второе предложение"
	_, _, _ = uc.Suggest(ctx, second)
	pending, _ = repo.ByModeration(ctx, "pending", 10)
	if _, out, _, _ := uc.Moderate(ctx, pending[0].ID, false, ptr(" дубль ")); out != event.OK {
		t.Fatalf("reject: %v", out)
	}
	rejected, _ := repo.ByID(ctx, pending[0].ID)
	if list, _ := repo.Search(ctx, entity.EventQuery{}); len(list) != 1 || rejected.ModerationStatus != "rejected" || *rejected.RejectReason != "дубль" {
		t.Fatalf("after reject: %d %+v", len(list), rejected)
	}
}

func TestSuggestionQueueIsBounded(t *testing.T) {
	uc, repo := setup()
	for i := 0; i < 500; i++ {
		e := suggestion()
		e.Title = "Событие " + string(rune('А'+i%32)) + strings.Repeat("!", i/32)
		e.Venue = nil
		if _, err := repo.Create(ctx, func() entity.Event { e.ModerationStatus = "pending"; return e }()); err != nil {
			t.Fatal(err)
		}
	}
	extra := suggestion()
	extra.Title = "Ещё одно"
	if out, _, _ := uc.Suggest(ctx, extra); out != event.QueueFull {
		t.Fatalf("full queue: %v", out)
	}
}

func row(id string, edit func(*entity.CuratedRow)) entity.CuratedRow {
	r := entity.CuratedRow{ID: id, Title: "Концерт " + id, Category: "music", Lat: 51.128, Lng: 71.43,
		StartAt: soon.Format(time.RFC3339), Place: "Филармония", Address: "ул. Кенесары, 32",
		URL: "https://sxodim.com/astana/event/" + id, Source: "sxodim.com"}
	if edit != nil {
		edit(&r)
	}
	return r
}

func TestEditorialImportPublishesWithSourceAndUpdatesByID(t *testing.T) {
	uc, repo := setup()
	rep, err := uc.Import(ctx, []entity.CuratedRow{
		row("a1", func(r *entity.CuratedRow) { r.Price = "от 2 500 ₸" }),
		row("a2", func(r *entity.CuratedRow) { r.Price = "Бесплатно" }),
		row("a3", nil),
		row("no-url", func(r *entity.CuratedRow) { r.URL = "" }),
		row("bad id!", nil),
		row("old", func(r *entity.CuratedRow) { r.StartAt = "2020-01-01T19:00:00+05:00" }),
		row("almaty", func(r *entity.CuratedRow) { r.Lat, r.Lng = 43.2, 76.9 }),
	})
	if err != nil || rep.Created != 3 || rep.Updated != 0 {
		t.Fatalf("first import: %+v %v", rep, err)
	}
	var skipped []string
	for _, s := range rep.Skipped {
		skipped = append(skipped, s.ID)
	}
	if strings.Join(skipped, ",") != "no-url,bad id!,old,almaty" {
		t.Fatalf("skipped: %v", skipped)
	}
	a1, _ := repo.ByExternalID(ctx, "editorial:a1")
	if a1.SourceType != "editorial" || a1.ModerationStatus != "published" || a1.OrganizerID != nil ||
		a1.Price != (entity.Money{Type: "paid", Amount: 2500, Currency: "KZT"}) || a1.Location.Name != "Филармония · ул. Кенесары, 32" {
		t.Fatalf("a1: %+v", a1)
	}
	if a2, _ := repo.ByExternalID(ctx, "editorial:a2"); a2.Price.Type != "free" {
		t.Fatalf("a2 price: %+v", a2.Price)
	}
	if a3, _ := repo.ByExternalID(ctx, "editorial:a3"); a3.Price.Type != "unknown" {
		t.Fatalf("a3 price: %+v", a3.Price)
	}

	again, _ := uc.Import(ctx, []entity.CuratedRow{row("a1", func(r *entity.CuratedRow) { r.Price = "от 3 000 ₸" })})
	if again.Created != 0 || again.Updated != 1 {
		t.Fatalf("re-import: %+v", again)
	}
	if list, _ := repo.Search(ctx, entity.EventQuery{}); len(list) != 3 {
		t.Fatalf("re-import duplicated: %d", len(list))
	}
	if a1, _ = repo.ByExternalID(ctx, "editorial:a1"); a1.Price.Amount != 3000 {
		t.Fatalf("a1 not updated: %+v", a1.Price)
	}

	rows := make([]entity.CuratedRow, 501)
	for i := range rows {
		rows[i] = row("bulk", nil)
	}
	big, _ := uc.Import(ctx, rows)
	if last := big.Skipped[len(big.Skipped)-1]; last.ID != "…" {
		t.Fatalf("over the row limit: %+v", last)
	}
}

func TestParsePriceText(t *testing.T) {
	cases := map[string]entity.Money{
		"от 2 500 ₸":         {Type: "paid", Amount: 2500, Currency: "KZT"},
		"3 000 тенге":        {Type: "paid", Amount: 3000, Currency: "KZT"},
		"Бесплатно":          {Type: "free", Currency: "KZT"},
		"вход свободный":     {Type: "free", Currency: "KZT"},
		"":                   {Type: "unknown", Currency: "KZT"},
		"0 ₸":                {Type: "unknown", Currency: "KZT"},
		"99 999 999 999 ₸":   {Type: "unknown", Currency: "KZT"},
		"уточняйте на месте": {Type: "unknown", Currency: "KZT"},
	}
	for in, want := range cases {
		if got := event.ParsePriceText(in); got != want {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
}

func TestWitnessSignalsMergeNearbyAndCountTheCreator(t *testing.T) {
	uc, repo := setup()
	signal := func(user string, lat float64) entity.Event {
		e := draft()
		e.Kind, e.SourceType, e.Category = "live_signal", "witness", "community"
		e.EndAt, e.ExpiresAtMs = "", ptr(now.Add(time.Hour).UnixMilli())
		e.Location.Lat, e.OrganizerID = lat, ptr(user)
		return e
	}
	first, msg, err := uc.Create(ctx, signal("u1", 51.128))
	if err != nil || msg != "" || first.ConfirmationCount != 1 {
		t.Fatalf("first: %+v %q %v", first, msg, err)
	}
	second, _, _ := uc.Create(ctx, signal("u2", 51.1285))
	if second.ID != first.ID || second.ConfirmationCount != 2 {
		t.Fatalf("nearby witness made a new point: %+v", second)
	}
	other, _, _ := uc.Create(ctx, signal("u3", 51.2))
	if other.ID == first.ID {
		t.Fatal("a distant witness joined the first point")
	}
	if list, _ := repo.Search(ctx, entity.EventQuery{}); len(list) != 2 {
		t.Fatalf("signals: %d", len(list))
	}
}

func TestVenueReferencesAreChecked(t *testing.T) {
	uc, _ := setup()
	e := draft()
	e.Venue = &entity.EventVenue{BuildingID: "osm:way:404"}
	if _, msg, _ := uc.Create(ctx, e); msg != "Здание не найдено в каталоге" {
		t.Fatalf("unknown building: %q", msg)
	}
	e.Venue = &entity.EventVenue{BuildingID: "landmark:mega", FloorID: ptr("f9")}
	if _, msg, _ := uc.Create(ctx, e); !strings.HasPrefix(msg, "Этаж или помещение изменились") {
		t.Fatalf("missing floor: %q", msg)
	}
	e.Venue = &entity.EventVenue{BuildingID: "../etc"}
	if _, msg, _ := uc.Create(ctx, e); msg == "" {
		t.Fatal("a malformed building id passed")
	}
	e.Venue = &entity.EventVenue{BuildingID: "landmark:mega"}
	if made, msg, _ := uc.Create(ctx, e); msg != "" || made.Venue.BuildingID != "landmark:mega" {
		t.Fatalf("known building: %q", msg)
	}
}
