// Package persistent: PostgreSQL adapters of the usecase ports, on pgx and sqlc-generated queries.
package persistent

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// EventRepo implements usecase.EventRepo.
type EventRepo struct {
	Pool *pgxpool.Pool
	Q    *dbq.Queries
	Now  func() time.Time
}

func NewEventRepo(pool *pgxpool.Pool) *EventRepo {
	return &EventRepo{Pool: pool, Q: dbq.New(pool), Now: time.Now}
}

func fromRow(r dbq.Event, organizerName string) entity.Event {
	e := entity.Event{
		ID: r.ID, Title: r.Title, Description: r.Description, Category: r.Category, Status: r.Status,
		StartAt: r.StartAt, EndAt: r.EndAt,
		Location:   entity.GeoPoint{Lat: r.Lat, Lng: r.Lng, Name: r.LocationName},
		Price:      entity.Money{Type: r.PriceType, Amount: int(r.PriceAmount), Currency: r.Currency},
		GoingCount: int(r.GoingCount), LiveViewers: int(r.LiveViewers), RatingAvg: r.RatingAvg,
		RatingCount: int(r.RatingCount), Cover: r.Cover, OrganizerID: r.OrganizerID, OrganizerName: organizerName,
		Capacity: intp(r.Capacity), IsAdult: r.IsAdult, Visibility: r.Visibility, GeoRadiusM: int(r.GeoRadiusM),
		Kind: r.Kind, SourceType: r.SourceType, JoinPolicy: r.JoinPolicy, Audience: r.Audience,
		MinAge: intp(r.MinAge), ExpiresAtMs: r.ExpiresAtMs, ProofMediaID: r.ProofMediaID,
		ConfirmationCount: int(r.ConfirmationCount), InterestCount: int(r.InterestCount),
		ModerationStatus: r.ModerationStatus, ReviewedBy: r.ReviewedBy, ReviewedAtMs: r.ReviewedAtMs,
		RejectReason: r.RejectReason, CreatedAtMs: r.CreatedAtMs,
		Recurrence: parseRecurrence(r.Recurrence), Area: parseArea(r.Area), Presentation: r.Presentation,
		SceneTemplate: r.SceneTemplate, SceneParams: r.SceneParams, SourceURL: r.SourceUrl, SourceName: r.SourceName,
		Contact: r.Contact, ExternalID: r.ExternalID,
	}
	if r.BuildingID != nil {
		e.Venue = &entity.EventVenue{BuildingID: *r.BuildingID, FloorID: r.FloorID, RoomID: r.RoomID}
	}
	return e
}

func intp(p *int32) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

func int32p(p *int) *int32 {
	if p == nil {
		return nil
	}
	v := int32(*p)
	return &v
}

// withLiveCounts adds real attendance to the seeded goingCount (and to liveViewers of live events)
// and counts comments honestly. One GROUP BY per batch.
func (r *EventRepo) withLiveCounts(ctx context.Context, events []entity.Event) ([]entity.Event, error) {
	if len(events) == 0 {
		return events, nil
	}
	ids := make([]string, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	att, err := r.Q.AttendanceCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	com, err := r.Q.CommentCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	a := map[string]int{}
	for _, x := range att {
		a[x.EventID] = int(x.N)
	}
	c := map[string]int{}
	for _, x := range com {
		c[x.EventID] = int(x.N)
	}
	for i := range events {
		real := a[events[i].ID]
		events[i].GoingCount += real
		if events[i].Status == "live" {
			events[i].LiveViewers += real
		}
		events[i].CommentsCount = c[events[i].ID]
	}
	return events, nil
}

func (r *EventRepo) Search(ctx context.Context, qr entity.EventQuery) ([]entity.Event, error) {
	p := dbq.SearchEventsParams{Categories: qr.Categories, PriceType: qr.PriceType, BuildingID: qr.BuildingID}
	if p.Categories == nil {
		p.Categories = []string{}
	}
	if qr.Bbox != nil {
		p.HasBbox = true
		p.SwLat, p.SwLng, p.NeLat, p.NeLng = qr.Bbox[0], qr.Bbox[1], qr.Bbox[2], qr.Bbox[3]
	}
	rows, err := r.Q.SearchEvents(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Event, 0, len(rows))
	for _, x := range rows {
		out = append(out, fromRow(x.Event, x.OrganizerName))
	}
	return r.withLiveCounts(ctx, out)
}

func (r *EventRepo) ByID(ctx context.Context, id string) (*entity.Event, error) {
	row, err := r.Q.EventByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := r.withLiveCounts(ctx, []entity.Event{fromRow(row.Event, row.OrganizerName)})
	if err != nil {
		return nil, err
	}
	return &out[0], nil
}

func (r *EventRepo) ByOrganizer(ctx context.Context, organizerID string) ([]entity.Event, error) {
	rows, err := r.Q.EventsByOrganizer(ctx, &organizerID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Event, 0, len(rows))
	for _, x := range rows {
		out = append(out, fromRow(x.Event, x.OrganizerName))
	}
	return r.withLiveCounts(ctx, out)
}

func (r *EventRepo) ByIDs(ctx context.Context, ids []string) ([]entity.Event, error) {
	if len(ids) == 0 {
		return []entity.Event{}, nil
	}
	rows, err := r.Q.EventsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Event, 0, len(rows))
	for _, x := range rows {
		out = append(out, fromRow(x.Event, x.OrganizerName))
	}
	return r.withLiveCounts(ctx, out)
}

// ByOrganizers: feed — upcoming public events of followed organizers.
func (r *EventRepo) ByOrganizers(ctx context.Context, organizerIDs []string, limit int) ([]entity.Event, error) {
	if len(organizerIDs) == 0 {
		return []entity.Event{}, nil
	}
	rows, err := r.Q.EventsByOrganizers(ctx, dbq.EventsByOrganizersParams{OrganizerIds: organizerIDs, Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]entity.Event, 0, len(rows))
	for _, x := range rows {
		out = append(out, fromRow(x.Event, x.OrganizerName))
	}
	return r.withLiveCounts(ctx, out)
}

// SearchText: case-insensitive match in title, description or place.
func (r *EventRepo) SearchText(ctx context.Context, text string, limit int) ([]entity.Event, error) {
	rows, err := r.Q.SearchEventsText(ctx, dbq.SearchEventsTextParams{Pattern: "%" + strings.ToLower(text) + "%", Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]entity.Event, 0, len(rows))
	for _, x := range rows {
		out = append(out, fromRow(x.Event, x.OrganizerName))
	}
	return r.withLiveCounts(ctx, out)
}

func (r *EventRepo) CategoriesLike(ctx context.Context, text string, limit int) ([]string, error) {
	return r.Q.CategoriesLike(ctx, dbq.CategoriesLikeParams{Pattern: "%" + strings.ToLower(text) + "%", Lim: int32(limit)})
}

func venueCols(v *entity.EventVenue) (b, f, rm *string) {
	if v == nil {
		return nil, nil, nil
	}
	return &v.BuildingID, v.FloorID, v.RoomID
}

func (r *EventRepo) Create(ctx context.Context, d entity.Event) (entity.Event, error) {
	d.ID = uuid.NewString()
	d.CreatedAtMs = r.Now().UnixMilli()
	b, f, rm := venueCols(d.Venue)
	err := r.Q.InsertEvent(ctx, dbq.InsertEventParams{
		ID: d.ID, Title: d.Title, Description: d.Description, Category: d.Category, Status: d.Status,
		StartAt: d.StartAt, EndAt: d.EndAt, Lat: d.Location.Lat, Lng: d.Location.Lng, LocationName: d.Location.Name,
		PriceType: d.Price.Type, PriceAmount: int32(d.Price.Amount), Currency: d.Price.Currency,
		Cover: d.Cover, OrganizerID: d.OrganizerID, Capacity: int32p(d.Capacity), IsAdult: d.IsAdult,
		Visibility: d.Visibility, Kind: d.Kind, SourceType: d.SourceType, JoinPolicy: d.JoinPolicy,
		Audience: d.Audience, MinAge: int32p(d.MinAge), ExpiresAtMs: d.ExpiresAtMs, ProofMediaID: d.ProofMediaID,
		BuildingID: b, FloorID: f, RoomID: rm, ModerationStatus: d.ModerationStatus, CreatedAtMs: d.CreatedAtMs,
		Contact: d.Contact, ExternalID: d.ExternalID,
		Recurrence: storedJSON(d.Recurrence), Area: storedJSON(d.Area), Presentation: d.Presentation,
		SceneTemplate: d.SceneTemplate, SceneParams: d.SceneParams, SourceUrl: d.SourceURL, SourceName: d.SourceName,
	})
	return d, err
}

// Update writes the draft; a nil cover keeps the stored one. Contact and external id are set only at creation.
func (r *EventRepo) Update(ctx context.Context, id string, d entity.Event) (*entity.Event, error) {
	b, f, rm := venueCols(d.Venue)
	n, err := r.Q.UpdateEvent(ctx, dbq.UpdateEventParams{
		ID: id, Title: d.Title, Description: d.Description, Category: d.Category, StartAt: d.StartAt, EndAt: d.EndAt,
		Lat: d.Location.Lat, Lng: d.Location.Lng, LocationName: d.Location.Name,
		PriceType: d.Price.Type, PriceAmount: int32(d.Price.Amount), Currency: d.Price.Currency,
		Cover: d.Cover, Capacity: int32p(d.Capacity), Kind: d.Kind, SourceType: d.SourceType,
		Visibility: d.Visibility, JoinPolicy: d.JoinPolicy, Audience: d.Audience, MinAge: int32p(d.MinAge),
		ExpiresAtMs: d.ExpiresAtMs, ProofMediaID: d.ProofMediaID, BuildingID: b, FloorID: f, RoomID: rm,
		Recurrence: storedJSON(d.Recurrence), Area: storedJSON(d.Area), Presentation: d.Presentation,
		SceneTemplate: d.SceneTemplate, SceneParams: d.SceneParams, SourceUrl: d.SourceURL, SourceName: d.SourceName,
	})
	if err != nil || n == 0 {
		return nil, err
	}
	// Kotlin re-read the bare row here: no organizer name, no live counts.
	row, err := r.Q.EventByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e := fromRow(row.Event, "")
	return &e, nil
}

// ByModeration: the queue — pending oldest first, the rest newest first. No live counts.
func (r *EventRepo) ByModeration(ctx context.Context, status string, limit int) ([]entity.Event, error) {
	var out []entity.Event
	if status == "pending" {
		rows, err := r.Q.EventsByModerationAsc(ctx, dbq.EventsByModerationAscParams{ModerationStatus: status, Lim: int32(limit)})
		if err != nil {
			return nil, err
		}
		for _, x := range rows {
			out = append(out, fromRow(x.Event, x.OrganizerName))
		}
	} else {
		rows, err := r.Q.EventsByModerationDesc(ctx, dbq.EventsByModerationDescParams{ModerationStatus: status, Lim: int32(limit)})
		if err != nil {
			return nil, err
		}
		for _, x := range rows {
			out = append(out, fromRow(x.Event, x.OrganizerName))
		}
	}
	if out == nil {
		out = []entity.Event{}
	}
	return out, nil
}

func (r *EventRepo) Moderate(ctx context.Context, id string, publish bool, reason *string, reviewer string) (*entity.Event, error) {
	status := "rejected"
	if publish {
		status = "published"
		reason = nil
	}
	now := r.Now().UnixMilli()
	n, err := r.Q.ModerateEvent(ctx, dbq.ModerateEventParams{ID: id, ModerationStatus: status, ReviewedBy: &reviewer,
		ReviewedAtMs: &now, RejectReason: reason})
	if err != nil || n == 0 {
		return nil, err
	}
	row, err := r.Q.EventByID(ctx, id)
	if err != nil {
		return nil, err
	}
	e := fromRow(row.Event, row.OrganizerName)
	return &e, nil
}

func (r *EventRepo) ByExternalID(ctx context.Context, externalID string) (*entity.Event, error) {
	row, err := r.Q.EventByExternalID(ctx, &externalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e := fromRow(row.Event, row.OrganizerName)
	return &e, nil
}

func (r *EventRepo) Delete(ctx context.Context, id string) (bool, error) {
	n, err := r.Q.DeleteEvent(ctx, id)
	return n > 0, err
}

// ToggleSignal: confirm | interest. ok=false for an unknown type or event.
func (r *EventRepo) ToggleSignal(ctx context.Context, eventID, userID, typ string) (enabled bool, count int, ok bool, err error) {
	if typ != "confirm" && typ != "interest" {
		return false, 0, false, nil
	}
	err = pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		qq := r.Q.WithTx(tx)
		exists, err := qq.EventExists(ctx, eventID)
		if err != nil || !exists {
			return err
		}
		had, err := qq.SignalExists(ctx, dbq.SignalExistsParams{EventID: eventID, UserID: userID, SignalType: typ})
		if err != nil {
			return err
		}
		if had {
			err = qq.DeleteSignal(ctx, dbq.DeleteSignalParams{EventID: eventID, UserID: userID, SignalType: typ})
		} else {
			err = qq.InsertSignal(ctx, dbq.InsertSignalParams{EventID: eventID, UserID: userID, SignalType: typ, CreatedAtMs: r.Now().UnixMilli()})
		}
		if err != nil {
			return err
		}
		total, err := qq.CountSignals(ctx, dbq.CountSignalsParams{EventID: eventID, SignalType: typ})
		if err != nil {
			return err
		}
		if typ == "confirm" {
			err = qq.SetConfirmationCount(ctx, dbq.SetConfirmationCountParams{ID: eventID, ConfirmationCount: total})
		} else {
			err = qq.SetInterestCount(ctx, dbq.SetInterestCountParams{ID: eventID, InterestCount: total})
		}
		enabled, count, ok = !had, int(total), true
		return err
	})
	return
}

// RequestJoin returns the request status, "invite_required", or "" when there is no such event.
func (r *EventRepo) RequestJoin(ctx context.Context, eventID, userID, message string) (string, error) {
	policy, err := r.Q.EventJoinPolicy(ctx, eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if policy == "invite" {
		return "invite_required", nil
	}
	status := "approved"
	if policy == "approval" {
		status = "pending"
	}
	err = r.Q.UpsertJoinRequest(ctx, dbq.UpsertJoinRequestParams{EventID: eventID, UserID: userID, Status: status,
		Message: textx.Take16(message, 500), CreatedAtMs: r.Now().UnixMilli()})
	return status, err
}

// ReviewJoin returns "" when the caller does not own the event or there is no request.
func (r *EventRepo) ReviewJoin(ctx context.Context, eventID, ownerID, userID string, approve bool) (string, error) {
	owned, err := r.Q.EventOwnedBy(ctx, dbq.EventOwnedByParams{ID: eventID, OrganizerID: &ownerID})
	if err != nil || !owned {
		return "", err
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	n, err := r.Q.ReviewJoinRequest(ctx, dbq.ReviewJoinRequestParams{EventID: eventID, UserID: userID, Status: status})
	if err != nil || n == 0 {
		return "", err
	}
	return status, nil
}

var (
	nonWord = regexp.MustCompile(`[^а-яa-z0-9 ]`)
	spaces  = regexp.MustCompile(`\s+`)
)

func normalizeSignalTitle(v string) map[string]bool {
	out := map[string]bool{}
	for _, w := range spaces.Split(nonWord.ReplaceAllString(strings.ToLower(v), " "), -1) {
		if len([]rune(w)) > 2 {
			out[w] = true
		}
	}
	return out
}

func titleDistance(a, b map[string]bool) int {
	if len(a) == 0 || len(b) == 0 {
		return 99
	}
	inter := 0
	for w := range a {
		if b[w] {
			inter++
		}
	}
	return len(a) + len(b) - 2*inter
}

// FindLiveSignalCandidate: a witness signal close by, same category, venue and similar title.
func (r *EventRepo) FindLiveSignalCandidate(ctx context.Context, d entity.Event) (*entity.Event, error) {
	const radius = 0.002
	rows, err := r.Q.LiveSignalCandidates(ctx, dbq.LiveSignalCandidatesParams{Category: d.Category,
		MinLat: d.Location.Lat - radius, MaxLat: d.Location.Lat + radius,
		MinLng: d.Location.Lng - radius, MaxLng: d.Location.Lng + radius})
	if err != nil {
		return nil, err
	}
	now := r.Now().UnixMilli()
	want := normalizeSignalTitle(d.Title)
	var best *entity.Event
	bestD := 1 << 30
	for _, x := range rows {
		e := fromRow(x.Event, x.OrganizerName)
		if !e.Venue.Equal(d.Venue) || (e.ExpiresAtMs != nil && *e.ExpiresAtMs <= now) {
			continue
		}
		if dist := titleDistance(want, normalizeSignalTitle(e.Title)); dist < bestD {
			bestD, best = dist, &e
		}
	}
	if best == nil || bestD > 2 {
		return nil, nil
	}
	return best, nil
}

var _ usecase.EventRepo = (*EventRepo)(nil)
