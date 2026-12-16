// Package usecasetest holds in-memory fakes of the usecase ports, so scenarios are tested
// without a database. The real adapters are checked against PostgreSQL in integration-test.
package usecasetest

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// Events is an in-memory usecase.EventRepo.
type Events struct {
	mu     sync.Mutex
	seq    int
	rows   map[string]entity.Event
	order  []string
	signal map[string]map[string]bool // eventID|type → users
	Now    func() time.Time
}

var _ usecase.EventRepo = (*Events)(nil)

func NewEvents() *Events {
	return &Events{rows: map[string]entity.Event{}, signal: map[string]map[string]bool{}, Now: time.Now}
}

func (f *Events) all() []entity.Event {
	out := make([]entity.Event, 0, len(f.order))
	for _, id := range f.order {
		if e, ok := f.rows[id]; ok {
			out = append(out, e)
		}
	}
	return out
}

func (f *Events) Search(_ context.Context, q entity.EventQuery) ([]entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []entity.Event
	for _, e := range f.all() {
		if e.ModerationStatus != "published" || e.Visibility != "public" {
			continue
		}
		if q.BuildingID != nil && (e.Venue == nil || e.Venue.BuildingID != *q.BuildingID) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (f *Events) ByID(_ context.Context, id string) (*entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.rows[id]; ok {
		return &e, nil
	}
	return nil, nil
}

func (f *Events) ByOrganizer(_ context.Context, organizerID string) ([]entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []entity.Event
	for _, e := range f.all() {
		if e.OrganizerID != nil && *e.OrganizerID == organizerID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *Events) ByModeration(_ context.Context, status string, limit int) ([]entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []entity.Event
	for _, e := range f.all() {
		if e.ModerationStatus == status && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *Events) ByExternalID(_ context.Context, externalID string) (*entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.all() {
		if e.ExternalID != nil && *e.ExternalID == externalID {
			return &e, nil
		}
	}
	return nil, nil
}

func (f *Events) Create(_ context.Context, d entity.Event) (entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	d.ID = "e" + strconv.Itoa(f.seq)
	d.CreatedAtMs = f.Now().UnixMilli()
	f.rows[d.ID] = d
	f.order = append(f.order, d.ID)
	return d, nil
}

func (f *Events) Update(_ context.Context, id string, d entity.Event) (*entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old, ok := f.rows[id]
	if !ok {
		return nil, nil
	}
	d.ID, d.CreatedAtMs = id, old.CreatedAtMs
	if d.Cover == nil {
		d.Cover = old.Cover
	}
	f.rows[id] = d
	return &d, nil
}

func (f *Events) Delete(_ context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.rows[id]
	delete(f.rows, id)
	return ok, nil
}

func (f *Events) Moderate(_ context.Context, id string, publish bool, reason *string, reviewer string) (*entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.rows[id]
	if !ok || e.ModerationStatus != "pending" {
		return nil, nil
	}
	e.ModerationStatus = "rejected"
	if publish {
		e.ModerationStatus = "published"
	}
	at := f.Now().UnixMilli()
	e.ReviewedBy, e.ReviewedAtMs, e.RejectReason, e.Contact = &reviewer, &at, reason, nil
	f.rows[id] = e
	return &e, nil
}

func (f *Events) ToggleSignal(_ context.Context, eventID, userID, typ string) (bool, int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.rows[eventID]
	if !ok || (typ != "confirm" && typ != "interest") {
		return false, 0, false, nil
	}
	key := eventID + "|" + typ
	if f.signal[key] == nil {
		f.signal[key] = map[string]bool{}
	}
	users := f.signal[key]
	users[userID] = !users[userID]
	if !users[userID] {
		delete(users, userID)
	}
	if typ == "confirm" {
		e.ConfirmationCount = len(users)
	} else {
		e.InterestCount = len(users)
	}
	f.rows[eventID] = e
	return users[userID], len(users), true, nil
}

func (f *Events) RequestJoin(context.Context, string, string, string) (string, error) { return "", nil }

func (f *Events) ReviewJoin(context.Context, string, string, string, bool) (string, error) {
	return "", nil
}

func (f *Events) FindLiveSignalCandidate(_ context.Context, d entity.Event) (*entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.all() {
		if e.Kind == "live_signal" && e.Category == d.Category &&
			abs(e.Location.Lat-d.Location.Lat) <= 0.002 && abs(e.Location.Lng-d.Location.Lng) <= 0.002 {
			return &e, nil
		}
	}
	return nil, nil
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// Reports is an in-memory usecase.MapReportRepo.
type Reports struct {
	mu   sync.Mutex
	seq  int
	rows []entity.MapReport
}

var _ usecase.MapReportRepo = (*Reports)(nil)

func (f *Reports) Create(_ context.Context, r entity.MapReport) (entity.MapReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	r.ID, r.Status, r.CreatedAtMs = "r"+strconv.Itoa(f.seq), "open", int64(f.seq)
	f.rows = append(f.rows, r)
	return r, nil
}

func (f *Reports) ByStatus(_ context.Context, status string, limit int) ([]entity.MapReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []entity.MapReport
	for _, r := range f.rows {
		if r.Status == status {
			out = append(out, r)
		}
	}
	if status != "open" {
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAtMs > out[j].CreatedAtMs })
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *Reports) Resolve(_ context.Context, id string, fixed bool, note *string) (*entity.MapReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == id && r.Status == "open" {
			r.Status = "rejected"
			if fixed {
				r.Status = "fixed"
			}
			at := int64(1)
			r.Resolution, r.ResolvedAtMs, r.Contact = note, &at, nil
			f.rows[i] = r
			return &r, nil
		}
	}
	return nil, nil
}

// Venues is a fixed usecase.VenueCatalog.
type Venues map[string]entity.VenueBuilding

func (v Venues) Building(_ context.Context, id string) (*entity.VenueBuilding, error) {
	if b, ok := v[id]; ok {
		return &b, nil
	}
	return nil, nil
}

// Defaults is a fixed usecase.VenueDefaults.
type Defaults map[string]entity.VenueBuilding

func (d Defaults) Building(id string) *entity.VenueBuilding {
	if b, ok := d[id]; ok {
		return &b
	}
	if len(id) > 4 && id[:4] == "osm:" {
		return &entity.VenueBuilding{SchemaVersion: 1, BuildingID: id, Revision: "unmapped-1", Name: "Здание"}
	}
	return nil
}

func (d Defaults) All() []entity.VenueBuilding {
	out := make([]entity.VenueBuilding, 0, len(d))
	for _, b := range d {
		out = append(out, b)
	}
	return out
}
