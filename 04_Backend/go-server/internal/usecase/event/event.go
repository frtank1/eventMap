// Package event holds the event scenarios: create, edit, delete, guest suggestion, moderation
// and editorial import. It depends only on entity and the ports in usecase/contracts.go.
package event

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

type UseCase struct {
	Repo   usecase.EventRepo
	Venues usecase.VenueCatalog
	Now    usecase.Clock
}

func New(repo usecase.EventRepo, venues usecase.VenueCatalog, now usecase.Clock) *UseCase {
	return &UseCase{Repo: repo, Venues: venues, Now: now}
}

// Result kinds shared by the use cases.
type Outcome int

const (
	OK Outcome = iota
	Invalid
	NotFound
	Forbidden
	QueueFull
	NotPending
)

func (s *UseCase) Create(ctx context.Context, d entity.Event) (*entity.Event, string, error) {
	if msg := d.ValidationError(s.Now()); msg != "" {
		return nil, msg, nil
	}
	if msg := d.AccountPolicyError(); msg != "" {
		return nil, msg, nil
	}
	if msg, err := usecase.ValidateVenue(ctx, s.Venues, d.Venue); err != nil || msg != "" {
		return nil, msg, err
	}
	if d.Kind == "live_signal" && d.SourceType == "witness" {
		creator := textx.Deref(d.OrganizerID, "")
		existing, err := s.Repo.FindLiveSignalCandidate(ctx, d)
		if err != nil {
			return nil, "", err
		}
		target := existing
		if target == nil {
			created, err := s.Repo.Create(ctx, d)
			if err != nil {
				return nil, "", err
			}
			target = &created
		}
		if !textx.IsBlank(creator) {
			if _, _, _, err := s.Repo.ToggleSignal(ctx, target.ID, creator, "confirm"); err != nil {
				return nil, "", err
			}
		}
		fresh, err := s.Repo.ByID(ctx, target.ID)
		if err != nil {
			return nil, "", err
		}
		if fresh == nil {
			fresh = target
		}
		return fresh, "", nil
	}
	created, err := s.Repo.Create(ctx, d)
	if err != nil {
		return nil, "", err
	}
	return &created, "", nil
}

// Update: keepV3 = the client sent no V17 field (an older app), so territory, recurrence,
// presentation and source stay as stored.
func (s *UseCase) Update(ctx context.Context, userID, id string, d entity.Event, clearVenue, keepV3 bool) (*entity.Event, Outcome, string, error) {
	existing, err := s.Repo.ByID(ctx, id)
	if err != nil {
		return nil, OK, "", err
	}
	if existing == nil {
		return nil, NotFound, "", nil
	}
	if textx.Deref(existing.OrganizerID, "\x00none") != userID {
		return nil, Forbidden, "", nil
	}
	if d.Venue == nil && !clearVenue && d.Location.Lat == existing.Location.Lat && d.Location.Lng == existing.Location.Lng {
		d.Venue = existing.Venue
	}
	if keepV3 {
		d.Recurrence, d.Area, d.Presentation = existing.Recurrence, existing.Area, existing.Presentation
		d.SceneTemplate, d.SceneParams = existing.SceneTemplate, existing.SceneParams
		d.SourceURL, d.SourceName = existing.SourceURL, existing.SourceName
	}
	if msg := d.ValidationError(s.Now()); msg != "" {
		return nil, Invalid, msg, nil
	}
	// A scene granted on request may stay; an account cannot switch an event to L by itself.
	if d.Presentation == "L" && existing.Presentation != "L" {
		if msg := d.AccountPolicyError(); msg != "" {
			return nil, Invalid, msg, nil
		}
	}
	if msg, err := usecase.ValidateVenue(ctx, s.Venues, d.Venue); err != nil || msg != "" {
		return nil, Invalid, msg, err
	}
	saved, err := s.Repo.Update(ctx, id, d)
	if err != nil {
		return nil, OK, "", err
	}
	if saved == nil {
		return nil, NotFound, "", nil
	}
	return saved, OK, "", nil
}

func (s *UseCase) Delete(ctx context.Context, userID, id string) (Outcome, error) {
	existing, err := s.Repo.ByID(ctx, id)
	if err != nil {
		return OK, err
	}
	if existing == nil {
		return NotFound, nil
	}
	if textx.Deref(existing.OrganizerID, "\x00none") != userID {
		return Forbidden, nil
	}
	ok, err := s.Repo.Delete(ctx, id)
	if err != nil {
		return OK, err
	}
	if !ok {
		return NotFound, nil
	}
	return OK, nil
}

const suggestionQueueLimit = 500

// Suggest: «Предложить событие» without an account. Whatever the form sends, the result is a
// public point event from a guest waiting in the moderation queue.
func (s *UseCase) Suggest(ctx context.Context, in entity.Event) (Outcome, string, error) {
	now := s.Now()
	var venue *entity.EventVenue
	if in.Venue != nil {
		msg, err := usecase.ValidateVenue(ctx, s.Venues, in.Venue)
		if err != nil {
			return OK, "", err
		}
		if msg == "" {
			// Suggestions keep at most a building; floors and rooms are confirmed by the venue later.
			venue = &entity.EventVenue{BuildingID: in.Venue.BuildingID}
		}
	}
	d := in
	d.ID, d.Status, d.Kind, d.Visibility, d.JoinPolicy = "", "soon", "planned", "public", "open"
	d.SourceType, d.OrganizerID, d.OrganizerName, d.ModerationStatus = "guest", nil, "", "pending"
	d.Presentation, d.SceneTemplate, d.SceneParams, d.Area, d.Recurrence = "S", nil, nil, nil, nil
	d.Cover, d.Capacity, d.ExpiresAtMs, d.ProofMediaID, d.ExternalID = nil, nil, nil, nil, nil
	d.ReviewedBy, d.ReviewedAtMs, d.RejectReason = nil, nil, nil
	d.Venue = venue
	d.Title, d.Description = textx.Trim(in.Title), textx.Trim(in.Description)
	d.Contact, d.SourceURL = textx.NonEmptyTrimmed(in.Contact), textx.NonEmptyTrimmed(in.SourceURL)

	if msg := d.ValidationError(now); msg != "" {
		return Invalid, msg, nil
	}
	if !entity.InPilotCity(d.Location.Lat, d.Location.Lng) {
		return Invalid, "Пока принимаем события только в Астане", nil
	}
	start, _ := textx.ParseInstant(d.StartAt)
	end := start.Add(3 * time.Hour)
	if !textx.IsBlank(d.EndAt) {
		end, _ = textx.ParseInstant(d.EndAt)
	}
	nowMs := now.UnixMilli()
	if end.UnixMilli() <= nowMs {
		return Invalid, "Это событие уже прошло", nil
	}
	if start.UnixMilli() > nowMs+366*86_400_000 {
		return Invalid, "Событие должно быть в ближайший год", nil
	}
	if end.UnixMilli()-start.UnixMilli() > 31*86_400_000 {
		return Invalid, "Событие длиннее месяца лучше разбить на даты", nil
	}
	pending, err := s.Repo.ByModeration(ctx, "pending", suggestionQueueLimit+1)
	if err != nil {
		return OK, "", err
	}
	// Double taps and re-sent forms do not fill the queue with copies.
	for _, p := range pending {
		if p.StartAt == d.StartAt && strings.EqualFold(p.Title, d.Title) {
			return OK, "", nil
		}
	}
	if len(pending) >= suggestionQueueLimit {
		return QueueFull, "", nil
	}
	_, err = s.Repo.Create(ctx, d)
	return OK, "", err
}

// Moderate publishes or rejects a pending suggestion, re-checking it at publication time.
func (s *UseCase) Moderate(ctx context.Context, id string, publish bool, reason *string) (*entity.Event, Outcome, string, error) {
	note := textx.NonEmptyTrimmed(reason)
	if note != nil && textx.Len16(*note) > 1000 {
		return nil, Invalid, "Причина: до 1000 символов", nil
	}
	existing, err := s.Repo.ByID(ctx, id)
	if err != nil {
		return nil, OK, "", err
	}
	if existing == nil || existing.ModerationStatus != "pending" {
		return nil, NotPending, "", nil
	}
	if publish {
		if msg := existing.ValidationError(s.Now()); msg != "" {
			return nil, Invalid, msg, nil
		}
	}
	saved, err := s.Repo.Moderate(ctx, id, publish, note, "admin")
	if err != nil {
		return nil, OK, "", err
	}
	if saved == nil {
		return nil, NotPending, "", nil
	}
	return saved, OK, "", nil
}

const maxImportRows = 500

var importIDRe = textx.MustFull(`[A-Za-z0-9_-]{1,90}`)

// Import: editorial picks — published at once, marked editorial, with a mandatory source link.
// Re-importing the same file updates rows by their stable id instead of duplicating them.
func (s *UseCase) Import(ctx context.Context, rows []entity.CuratedRow) (entity.ImportReport, error) {
	rep := entity.ImportReport{Skipped: []entity.SkippedRow{}}
	now := s.Now()
	limit := len(rows)
	if limit > maxImportRows {
		limit = maxImportRows
	}
	for _, row := range rows[:limit] {
		if !textx.Full(importIDRe, row.ID) {
			rep.Skipped = append(rep.Skipped, entity.SkippedRow{ID: textx.Take16(row.ID, 40), Reason: "Некорректный id"})
			continue
		}
		d := draftFromRow(row)
		msg := d.ValidationError(now)
		if msg == "" && !entity.InPilotCity(d.Location.Lat, d.Location.Lng) {
			msg = "Вне Астаны"
		}
		if msg != "" {
			rep.Skipped = append(rep.Skipped, entity.SkippedRow{ID: row.ID, Reason: msg})
			continue
		}
		start, _ := textx.ParseInstant(d.StartAt)
		end := start.Add(3 * time.Hour)
		if !textx.IsBlank(d.EndAt) {
			end, _ = textx.ParseInstant(d.EndAt)
		}
		if end.UnixMilli() <= now.UnixMilli() {
			rep.Skipped = append(rep.Skipped, entity.SkippedRow{ID: row.ID, Reason: "Уже прошло"})
			continue
		}
		existing, err := s.Repo.ByExternalID(ctx, *d.ExternalID)
		if err != nil {
			return rep, err
		}
		if existing == nil {
			if _, err := s.Repo.Create(ctx, d); err != nil {
				return rep, err
			}
			rep.Created++
		} else {
			if _, err := s.Repo.Update(ctx, existing.ID, d); err != nil {
				return rep, err
			}
			rep.Updated++
		}
	}
	if len(rows) > maxImportRows {
		rep.Skipped = append(rep.Skipped, entity.SkippedRow{ID: "…", Reason: "Больше " + strconv.Itoa(maxImportRows) + " строк — остальные не загружены"})
	}
	return rep, nil
}

var priceDigits = regexp.MustCompile(`\d[\d\s\x{00a0}]*`)

// ParsePriceText: "от 2 500 ₸" → paid 2500, "Бесплатно" → free, empty or unclear → unknown.
func ParsePriceText(text string) entity.Money {
	t := strings.ToLower(text)
	if strings.Contains(t, "бесплат") || strings.Contains(t, "свободн") || strings.Contains(t, "free") {
		return entity.Money{Type: "free", Amount: 0, Currency: "KZT"}
	}
	if m := priceDigits.FindString(t); m != "" {
		digits := strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return r
			}
			return -1
		}, m)
		if n, err := strconv.ParseInt(digits, 10, 32); err == nil && n >= 1 && n <= 10_000_000 {
			return entity.Money{Type: "paid", Amount: int(n), Currency: "KZT"}
		}
	}
	return entity.Money{Type: "unknown", Amount: 0, Currency: "KZT"}
}

func draftFromRow(row entity.CuratedRow) entity.Event {
	d := entity.NewEvent()
	d.Title, d.Description, d.Category = textx.Trim(row.Title), textx.Trim(row.Description), row.Category
	d.StartAt, d.EndAt = row.StartAt, row.EndAt
	var parts []string
	for _, p := range []string{textx.Trim(row.Place), textx.Trim(row.Address)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	name := strings.Join(parts, " · ")
	if textx.IsBlank(name) {
		name = "Точка на карте"
	}
	d.Location = entity.GeoPoint{Lat: row.Lat, Lng: row.Lng, Name: textx.Take16(name, 255)}
	d.Price = ParsePriceText(row.Price)
	d.Kind, d.Visibility, d.SourceType, d.ModerationStatus = "planned", "public", "editorial", "published"
	d.SourceURL = textx.NonEmptyTrimmed(&row.URL)
	if src := textx.NonEmptyTrimmed(&row.Source); src != nil {
		v := textx.Take16(*src, 120)
		d.SourceName = &v
	}
	ext := "editorial:" + row.ID
	d.ExternalID = &ext
	return d
}
