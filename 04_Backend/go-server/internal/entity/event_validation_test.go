package entity_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

// Ported from the Kotlin EventValidationTest and EventChannelsTest.oneValidatorCovers….

var now = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

func base() entity.Event {
	e := entity.NewEvent()
	e.ID, e.Title, e.Category = "test", "Football", "Спорт"
	e.StartAt = "2030-06-01T15:00:00Z"
	e.Location = entity.GeoPoint{Lat: 51.1, Lng: 71.4, Name: "Field"}
	return e
}

var soon = now.Add(48 * time.Hour).Truncate(time.Hour)

func draft() entity.Event {
	e := entity.NewEvent()
	e.Title, e.Category = "Ярмарка", "market"
	e.StartAt, e.EndAt = soon.Format(time.RFC3339), soon.Add(4*time.Hour).Format(time.RFC3339)
	e.Location = entity.GeoPoint{Lat: 51.128, Lng: 71.430, Name: "Парк"}
	owner := "owner"
	e.OrganizerID = &owner
	return e
}

func park() *entity.Area {
	return &entity.Area{
		Polygon:   [][]float64{{71.428, 51.127}, {71.432, 51.127}, {71.432, 51.130}, {71.428, 51.130}},
		Entrances: []entity.Entrance{{Lng: 71.430, Lat: 51.127, Name: "Южный вход"}},
	}
}

func ptr[T any](v T) *T { return &v }

func check(t *testing.T, name string, e entity.Event, wantValid bool) {
	t.Helper()
	msg := e.ValidationError(now)
	if wantValid && msg != "" {
		t.Errorf("%s: want valid, got %q", name, msg)
	}
	if !wantValid && msg == "" {
		t.Errorf("%s: want an error, got none", name)
	}
}

func TestEventValidation(t *testing.T) {
	type tc struct {
		name  string
		edit  func(*entity.Event)
		valid bool
	}
	nowMs := now.UnixMilli()
	cases := []tc{
		{"valid", func(*entity.Event) {}, true},
		{"NaN lat", func(e *entity.Event) { e.Location.Lat = math.NaN() }, false},
		{"lat 91", func(e *entity.Event) { e.Location.Lat = 91 }, false},
		{"lng 181", func(e *entity.Event) { e.Location.Lng = 181 }, false},
		{"time without zone", func(e *entity.Event) { e.StartAt = "2030-06-01T20:00:00" }, false},
		{"end before start", func(e *entity.Event) { e.EndAt = "2030-06-01T14:00:00Z" }, false},
		{"gathering without capacity", func(e *entity.Event) { e.Kind = "gathering" }, false},
		{"gathering with capacity", func(e *entity.Event) { e.Kind, e.Capacity = "gathering", ptr(10) }, true},
		{"unknown visibility", func(e *entity.Event) { e.Visibility = "unknown" }, false},
		{"unknown join policy", func(e *entity.Event) { e.JoinPolicy = "unknown" }, false},
		{"free with amount", func(e *entity.Event) { e.Price = entity.Money{Type: "free", Amount: 100, Currency: "KZT"} }, false},
		{"paid without amount", func(e *entity.Event) { e.Price = entity.Money{Type: "paid", Currency: "KZT"} }, false},
		{"live signal expired", func(e *entity.Event) { e.Kind, e.ExpiresAtMs = "live_signal", ptr(nowMs-1000) }, false},
		{"live signal beyond a day", func(e *entity.Event) { e.Kind, e.ExpiresAtMs = "live_signal", ptr(nowMs+90_000_000) }, false},
		{"live signal soon", func(e *entity.Event) { e.Kind, e.ExpiresAtMs = "live_signal", ptr(nowMs+1000) }, true},
	}
	for _, c := range cases {
		e := base()
		c.edit(&e)
		check(t, c.name, e, c.valid)
	}
}

func TestOneValidatorCoversTerritoryRecurrencePresentationAndSource(t *testing.T) {
	until := soon.In(time.FixedZone("", 5*3600)).AddDate(0, 0, 42).Format("2006-01-02")
	type tc struct {
		name  string
		edit  func(*entity.Event)
		valid bool
	}
	cases := []tc{
		{"draft", func(*entity.Event) {}, true},
		{"M with area", func(e *entity.Event) { e.Presentation, e.Area = "M", park() }, true},
		{"M without area", func(e *entity.Event) { e.Presentation = "M" }, false},
		{"two-point polygon", func(e *entity.Event) { a := park(); a.Polygon = a.Polygon[:2]; e.Area = a }, false},
		{"huge polygon", func(e *entity.Event) {
			a := park()
			a.Polygon = [][]float64{{71.0, 51.0}, {71.3, 51.0}, {71.3, 51.3}}
			e.Area = a
		}, false},
		{"point far from area", func(e *entity.Event) { e.Area, e.Location = park(), entity.GeoPoint{Lat: 51.2, Lng: 71.5, Name: "Far"} }, false},
		{"entrance far from area", func(e *entity.Event) {
			a := park()
			a.Entrances = []entity.Entrance{{Lng: 71.6, Lat: 51.3}}
			e.Area = a
		}, false},
		{"weekend recurrence", func(e *entity.Event) { e.Recurrence = &entity.Recurrence{Weekdays: []int{6, 7}, Until: until} }, true},
		{"weekday 0", func(e *entity.Event) { e.Recurrence = &entity.Recurrence{Weekdays: []int{0}, Until: until} }, false},
		{"repeated weekday", func(e *entity.Event) { e.Recurrence = &entity.Recurrence{Weekdays: []int{6, 6}, Until: until} }, false},
		{"until in the past", func(e *entity.Event) { e.Recurrence = &entity.Recurrence{Weekdays: []int{6}, Until: "2020-01-01"} }, false},
		{"recurring gathering", func(e *entity.Event) {
			e.Kind, e.Capacity = "gathering", ptr(10)
			e.Recurrence = &entity.Recurrence{Weekdays: []int{6}, Until: until}
		}, false},
		{"L concert", func(e *entity.Event) {
			e.Presentation, e.SceneTemplate, e.SceneParams = "L", ptr("concert"), ptr(`{"stage":"north"}`)
		}, true},
		{"L without scene", func(e *entity.Event) { e.Presentation = "L" }, false},
		{"unknown scene", func(e *entity.Event) { e.Presentation, e.SceneTemplate = "L", ptr("rocket") }, false},
		{"scene params not an object", func(e *entity.Event) {
			e.Presentation, e.SceneTemplate, e.SceneParams = "L", ptr("concert"), ptr("[1,2]")
		}, false},
		{"scene on S", func(e *entity.Event) { e.SceneTemplate = ptr("concert") }, false},
		{"XL", func(e *entity.Event) { e.Presentation = "XL" }, false},
		{"editorial without source", func(e *entity.Event) { e.SourceType = "editorial" }, false},
		{"editorial with source", func(e *entity.Event) {
			e.SourceType, e.SourceURL, e.SourceName = "editorial", ptr("https://astana.kz/afisha/1"), ptr("Акимат")
		}, true},
		{"long contact", func(e *entity.Event) { e.Contact = ptr(strings.Repeat("x", 201)) }, false},
		{"hidden moderation", func(e *entity.Event) { e.ModerationStatus = "hidden" }, false},
		{"admin source", func(e *entity.Event) { e.SourceType = "admin" }, false},
		{"unknown price outside editorial", func(e *entity.Event) { e.Price = entity.Money{Type: "unknown", Currency: "KZT"} }, false},
	}
	for _, bad := range []string{"javascript:alert(1)", "ftp://x.kz/a", "https://user@x.kz/", "https://x.kz/a b", "notaurl"} {
		u := bad
		cases = append(cases, tc{"source url " + bad, func(e *entity.Event) { e.SourceURL = &u }, false})
	}
	for _, c := range cases {
		e := draft()
		c.edit(&e)
		check(t, c.name, e, c.valid)
	}
}
