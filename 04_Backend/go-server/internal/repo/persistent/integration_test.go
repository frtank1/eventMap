//go:build integration

package persistent_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	eventuc "github.com/frtank1/eventmap/backend/internal/usecase/event"
	"github.com/frtank1/eventmap/backend/internal/usecase/mapreport"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
	"github.com/frtank1/eventmap/backend/internal/usecase/venue"
	"github.com/frtank1/eventmap/backend/migrations"
	"github.com/frtank1/eventmap/backend/pkg/postgres"
)

// The Kotlin repository tests (EventChannelsTest, VenueEditorTest, MapReportsTest), run against
// real PostgreSQL with the goose migrations instead of H2.

var ctx = context.Background()

func ptr[T any](v T) *T { return &v }

var soon = time.Now().Add(48 * time.Hour).Truncate(time.Hour)

func draft() entity.Event {
	e := entity.NewEvent()
	e.Title, e.Category = "Ярмарка", "market"
	e.StartAt, e.EndAt = soon.UTC().Format(time.RFC3339), soon.Add(4*time.Hour).UTC().Format(time.RFC3339)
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

func TestMigrationsAreIdempotent(t *testing.T) {
	pool := pgtest.Pool(t)
	if err := postgres.Prepare(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("second run: %v", err)
	}
	var v int
	if err := pool.QueryRow(ctx, `SELECT MAX(version_id) FROM goose_db_version WHERE is_applied`).Scan(&v); err != nil || v != postgres.SchemaVersion {
		t.Fatalf("version %d, %v", v, err)
	}
}

func TestFlywayOwnedSchemaIsCheckedNotMigrated(t *testing.T) {
	pool := pgtest.Pool(t)
	// Simulate the Kotlin-migrated production database: Flyway history, no goose table.
	if _, err := pool.Exec(ctx, `DROP TABLE goose_db_version;
		CREATE TABLE flyway_schema_history (version varchar(50), success boolean NOT NULL);
		INSERT INTO flyway_schema_history VALUES ('17', true)`); err != nil {
		t.Fatal(err)
	}
	if err := postgres.Prepare(ctx, pool, migrations.FS); err == nil {
		t.Fatal("V17 accepted by a V18 server")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO flyway_schema_history VALUES ('18', true)`); err != nil {
		t.Fatal(err)
	}
	if err := postgres.Prepare(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("V18: %v", err)
	}
	var goose bool
	_ = pool.QueryRow(ctx, `SELECT to_regclass('goose_db_version') IS NOT NULL`).Scan(&goose)
	if goose {
		t.Fatal("goose touched a Flyway-owned schema")
	}
	if err := postgres.AdoptFlyway(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if err := postgres.AdoptFlyway(ctx, pool, migrations.FS); err == nil {
		t.Fatal("adopted twice")
	}
	if err := postgres.Prepare(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("after adoption goose must see V18 and do nothing: %v", err)
	}
}

func TestEventsRoundTripAndModerationOnPostgres(t *testing.T) {
	repo := persistent.NewEventRepo(pgtest.Pool(t))
	uc := eventuc.New(repo, usecasetest.Venues{"landmark:mega": {BuildingID: "landmark:mega"}}, time.Now)

	withArea := draft()
	withArea.Presentation, withArea.Area = "M", park()
	withArea.Recurrence = &entity.Recurrence{Weekdays: []int{6, 7}, Until: soon.AddDate(0, 0, 42).Format("2006-01-02")}
	made, msg, err := uc.Create(ctx, withArea)
	if err != nil || msg != "" {
		t.Fatalf("create: %q %v", msg, err)
	}
	stored, err := repo.ByID(ctx, made.ID)
	if err != nil || !reflect.DeepEqual(stored.Area, park()) || !reflect.DeepEqual(stored.Recurrence, withArea.Recurrence) ||
		stored.Presentation != "M" || stored.CreatedAtMs <= 0 {
		t.Fatalf("stored: %+v %v", stored, err)
	}
	renamed := draft()
	renamed.Title = "Ярмарка выходного дня"
	got, out, _, err := uc.Update(ctx, "owner", made.ID, renamed, false, true)
	if err != nil || out != eventuc.OK || !reflect.DeepEqual(got.Area, park()) || got.Title != "Ярмарка выходного дня" {
		t.Fatalf("keepV3 update: %+v %v %v", got, out, err)
	}

	guest := draft()
	guest.Title, guest.Category, guest.Contact, guest.OrganizerID = "Фестиваль во дворе", "music", ptr("@guest"), nil
	guest.Venue = &entity.EventVenue{BuildingID: "landmark:mega"}
	if out, msg, err := uc.Suggest(ctx, guest); out != eventuc.OK || msg != "" || err != nil {
		t.Fatalf("suggest: %v %q %v", out, msg, err)
	}
	if list, _ := repo.Search(ctx, entity.EventQuery{}); len(list) != 1 {
		t.Fatalf("a suggestion reached the map: %d", len(list))
	}
	if found, _ := repo.SearchText(ctx, "фестиваль", 20); len(found) != 0 {
		t.Fatal("a suggestion reached search")
	}
	if cats, _ := repo.CategoriesLike(ctx, "mus", 20); len(cats) != 0 {
		t.Fatalf("a suggestion reached categories: %v", cats)
	}
	pending, _ := repo.ByModeration(ctx, "pending", 10)
	if len(pending) != 1 || *pending[0].Contact != "@guest" || pending[0].SourceType != "guest" {
		t.Fatalf("queue: %+v", pending)
	}
	published, out, _, err := uc.Moderate(ctx, pending[0].ID, true, nil)
	if err != nil || out != eventuc.OK || published.ModerationStatus != "published" || published.ReviewedAtMs == nil {
		t.Fatalf("approve: %+v %v %v", published, out, err)
	}
	if _, out, _, _ := uc.Moderate(ctx, pending[0].ID, false, nil); out != eventuc.NotPending {
		t.Fatalf("decided twice: %v", out)
	}
	after, _ := repo.ByID(ctx, pending[0].ID)
	if after.Contact != nil {
		t.Fatal("the guest contact outlived the decision")
	}
	if list, _ := repo.Search(ctx, entity.EventQuery{BuildingID: ptr("landmark:mega")}); len(list) != 1 {
		t.Fatalf("building filter: %d", len(list))
	}
}

func TestEditorialImportUpdatesByIDOnPostgres(t *testing.T) {
	repo := persistent.NewEventRepo(pgtest.Pool(t))
	uc := eventuc.New(repo, usecasetest.Venues{}, time.Now)
	row := func(price string) entity.CuratedRow {
		return entity.CuratedRow{ID: "a1", Title: "Концерт", Category: "music", Lat: 51.128, Lng: 71.43,
			StartAt: soon.UTC().Format(time.RFC3339), Place: "Филармония", Price: price,
			URL: "https://sxodim.com/astana/event/a1", Source: "sxodim.com"}
	}
	if rep, err := uc.Import(ctx, []entity.CuratedRow{row("от 2 500 ₸")}); err != nil || rep.Created != 1 {
		t.Fatalf("import: %+v %v", rep, err)
	}
	if rep, err := uc.Import(ctx, []entity.CuratedRow{row("от 3 000 ₸")}); err != nil || rep.Updated != 1 {
		t.Fatalf("re-import: %+v %v", rep, err)
	}
	a1, _ := repo.ByExternalID(ctx, "editorial:a1")
	if a1 == nil || a1.Price.Amount != 3000 || *a1.SourceName != "sxodim.com" {
		t.Fatalf("a1: %+v", a1)
	}
	if list, _ := repo.Search(ctx, entity.EventQuery{}); len(list) != 1 {
		t.Fatalf("duplicated: %d", len(list))
	}
}

func TestWitnessSignalsToggleOnPostgres(t *testing.T) {
	repo := persistent.NewEventRepo(pgtest.Pool(t))
	e := draft()
	e.Kind, e.SourceType, e.EndAt, e.ExpiresAtMs = "live_signal", "witness", "", ptr(time.Now().Add(time.Hour).UnixMilli())
	made, _ := repo.Create(ctx, e)
	if on, n, ok, err := repo.ToggleSignal(ctx, made.ID, "u1", "confirm"); !on || n != 1 || !ok || err != nil {
		t.Fatalf("on: %v %d %v %v", on, n, ok, err)
	}
	if on, n, _, _ := repo.ToggleSignal(ctx, made.ID, "u1", "confirm"); on || n != 0 {
		t.Fatalf("off: %v %d", on, n)
	}
	if _, _, ok, _ := repo.ToggleSignal(ctx, made.ID, "u1", "nonsense"); ok {
		t.Fatal("an unknown signal type was accepted")
	}
	near := e
	near.Location.Lat += 0.001
	if c, _ := repo.FindLiveSignalCandidate(ctx, near); c == nil || c.ID != made.ID {
		t.Fatalf("candidate: %+v", c)
	}
}

// ---------- venue plan editor (VenueEditorTest) ----------

const megaID = "landmark:mega"

var plan = entity.VenueBuilding{SchemaVersion: 1, BuildingID: megaID, Revision: "draft", Name: "Синтетический тест, не план MEGA",
	Floors: []entity.VenueFloor{{ID: "l1", Name: "Первый этаж", Order: 1, Plan: &entity.VenuePlan{Width: 100, Height: 60},
		Rooms: []entity.VenueRoom{{ID: "hall", Name: "Зал", Polygon: []entity.PlanPoint{{X: 5, Y: 5}, {X: 50, Y: 5}, {X: 50, Y: 50}, {X: 5, Y: 50}}}}}}}

func venues(t *testing.T) (*venue.UseCase, func() *venue.UseCase) {
	pool := pgtest.Pool(t)
	defaults := usecasetest.Defaults{megaID: {SchemaVersion: 1, BuildingID: megaID, Revision: "unmapped-1", Name: "Мега"}}
	mk := func() *venue.UseCase { return venue.New(persistent.NewVenuePlanRepo(pool), defaults) }
	return mk(), mk
}

func code(err error) string {
	var ve *entity.VenueEditError
	if errors.As(err, &ve) {
		return ve.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestDraftsStayPrivateAndPublicationsSurviveNewInstance(t *testing.T) {
	first, mk := venues(t)
	second := mk()
	if st, _ := first.Editor(ctx, megaID); st.Version != 0 {
		t.Fatalf("version %d", st.Version)
	}
	if b, _ := first.Building(ctx, megaID); len(b.Floors) != 0 {
		t.Fatal("default has floors")
	}
	saved, err := first.Save(ctx, megaID, 0, plan)
	if err != nil || saved.Version != 1 {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if b, _ := second.Building(ctx, megaID); len(b.Floors) != 0 {
		t.Fatal("a draft became public")
	}
	pub, err := first.Publish(ctx, megaID, 1)
	if err != nil || pub.Version != 2 || pub.Published.Revision == "draft" {
		t.Fatalf("publish: %+v %v", pub, err)
	}
	if b, _ := second.Building(ctx, megaID); !reflect.DeepEqual(b.Floors, plan.Floors) {
		t.Fatalf("published floors: %+v", b.Floors)
	}
	if r, _ := second.Revision(ctx, megaID, pub.Published.Revision); !reflect.DeepEqual(r, pub.Published) {
		t.Fatalf("revision: %+v", r)
	}
	changed := plan
	changed.Name = "Changed draft"
	if _, err := first.Save(ctx, megaID, 2, changed); err != nil {
		t.Fatal(err)
	}
	if b, _ := second.Building(ctx, megaID); b.Name != plan.Name {
		t.Fatalf("public name: %s", b.Name)
	}
	if st, _ := mk().Editor(ctx, megaID); st.Draft.Name != "Changed draft" {
		t.Fatalf("draft name: %s", st.Draft.Name)
	}
	b, _ := second.Building(ctx, megaID)
	if !b.Accepts(&entity.EventVenue{BuildingID: megaID, FloorID: ptr("l1"), RoomID: ptr("hall")}) ||
		b.Accepts(&entity.EventVenue{BuildingID: megaID, FloorID: ptr("l2"), RoomID: ptr("hall")}) {
		t.Fatal("venue references")
	}
}

func TestStaleWritesAndRepeatPublishNeverOverwrite(t *testing.T) {
	uc, _ := venues(t)
	if _, err := uc.Save(ctx, megaID, 0, plan); err != nil {
		t.Fatal(err)
	}
	stale := plan
	stale.Name = "stale"
	if _, err := uc.Save(ctx, megaID, 0, stale); code(err) != "VERSION_CONFLICT" {
		t.Fatalf("stale save: %v", err)
	}
	pub, _ := uc.Publish(ctx, megaID, 1)
	if _, err := uc.Publish(ctx, megaID, 1); code(err) != "VERSION_CONFLICT" {
		t.Fatalf("repeat publish: %v", err)
	}
	st, _ := uc.Editor(ctx, megaID)
	b, _ := uc.Building(ctx, megaID)
	if len(st.History) != 1 || !reflect.DeepEqual(b, pub.Published) {
		t.Fatalf("history %d", len(st.History))
	}
}

func TestConcurrentFirstSavesHaveExactlyOneWinner(t *testing.T) {
	_, mk := venues(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, name := range []string{"A", "B"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := plan
			p.Name = name
			_, errs[i] = mk().Save(ctx, megaID, 0, p)
		}()
	}
	wg.Wait()
	ok, conflicts := 0, 0
	for _, err := range errs {
		switch code(err) {
		case "":
			ok++
		case "VERSION_CONFLICT":
			conflicts++
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatalf("winners %d, conflicts %d", ok, conflicts)
	}
	if st, _ := mk().Editor(ctx, megaID); st.Version != 1 {
		t.Fatalf("version %d", st.Version)
	}
}

func TestPublishedReferencesCannotBeRemovedButDrawingCanBeCleared(t *testing.T) {
	uc, _ := venues(t)
	_, _ = uc.Save(ctx, megaID, 0, plan)
	pub, _ := uc.Publish(ctx, megaID, 1)
	empty := plan
	empty.Floors = []entity.VenueFloor{}
	if _, err := uc.Save(ctx, megaID, 2, empty); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Publish(ctx, megaID, 3); code(err) != "REFERENCES_REMOVED" {
		t.Fatalf("removed ids published: %v", err)
	}
	if b, _ := uc.Building(ctx, megaID); !reflect.DeepEqual(b, pub.Published) {
		t.Fatal("a refused publication changed the public plan")
	}
	noDrawing := plan
	noDrawing.Floors = []entity.VenueFloor{{ID: "l1", Name: "Первый этаж", Order: 1,
		Rooms: []entity.VenueRoom{{ID: "hall", Name: "Зал", Polygon: []entity.PlanPoint{}}}}}
	if _, err := uc.Save(ctx, megaID, 3, noDrawing); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Publish(ctx, megaID, 4); err != nil {
		t.Fatal(err)
	}
	b, _ := uc.Building(ctx, megaID)
	st, _ := uc.Editor(ctx, megaID)
	if b.Floors[0].Plan != nil || len(st.History) != 2 {
		t.Fatalf("plan %+v, history %d", b.Floors[0].Plan, len(st.History))
	}
	if r, _ := uc.Revision(ctx, megaID, pub.Published.Revision); !reflect.DeepEqual(r, pub.Published) {
		t.Fatal("old revision lost")
	}
	if r, _ := uc.Revision(ctx, "landmark:arena", pub.Published.Revision); r != nil {
		t.Fatal("a revision leaked to another building")
	}
}

func TestMalformedAndUnknownTargetsLeaveNoPartialDraft(t *testing.T) {
	uc, _ := venues(t)
	other := plan
	other.BuildingID = "landmark:arena"
	v2 := plan
	v2.SchemaVersion = 2
	unknown := plan
	unknown.BuildingID = "landmark:unknown"
	for name, c := range map[string]struct {
		id string
		b  entity.VenueBuilding
	}{"other id": {megaID, other}, "schema 2": {megaID, v2}, "unknown": {"landmark:unknown", unknown}} {
		if _, err := uc.Save(ctx, c.id, 0, c.b); err == nil {
			t.Errorf("%s saved", name)
		}
	}
	if st, _ := uc.Editor(ctx, megaID); st.Version != 0 {
		t.Fatalf("partial draft: %d", st.Version)
	}
	osm := plan
	osm.BuildingID = "osm:way:123"
	if _, err := uc.Save(ctx, osm.BuildingID, 0, osm); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Publish(ctx, osm.BuildingID, 1); err != nil {
		t.Fatal(err)
	}
	list, _ := uc.List(ctx)
	found := false
	for _, s := range list {
		found = found || s.BuildingID == osm.BuildingID
	}
	if b, _ := uc.Building(ctx, osm.BuildingID); !found || b.BuildingID != osm.BuildingID {
		t.Fatal("osm building not published")
	}
}

// ---------- map reports (MapReportsTest) ----------

func TestMapReportsOnPostgres(t *testing.T) {
	repo := persistent.NewMapReportRepo(pgtest.Pool(t))
	uc := mapreport.New(repo)
	r := entity.MapReport{Kind: "other", Lat: 51.13, Lng: 71.42, Comment: "x", Contact: ptr("@me"), BuildingID: ptr("osm:way:1")}
	if out, _, err := uc.Submit(ctx, r); out != mapreport.Accepted || err != nil {
		t.Fatalf("submit: %v %v", out, err)
	}
	if out, _, _ := uc.Submit(ctx, r); out != mapreport.Accepted {
		t.Fatal("duplicate refused")
	}
	open, _ := uc.List(ctx, "open")
	if len(open) != 1 || *open[0].Contact != "@me" || open[0].Status != "open" {
		t.Fatalf("open: %+v", open)
	}
	done, err := uc.Resolve(ctx, open[0].ID, false, ptr("не подтвердилось"))
	if err != nil || done.Status != "rejected" || done.Contact != nil || done.ResolvedAtMs == nil {
		t.Fatalf("resolve: %+v %v", done, err)
	}
	if again, _ := uc.Resolve(ctx, open[0].ID, true, nil); again != nil {
		t.Fatal("closed twice")
	}
	if again, _ := uc.Resolve(ctx, "00000000-0000-0000-0000-000000000000", true, nil); again != nil {
		t.Fatal("unknown id resolved")
	}
}
