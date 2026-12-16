// Package usecase holds the application scenarios. contracts.go is the list of ports: what a
// scenario needs from the outside (storage, catalogs, clock). Adapters in internal/repo implement
// them; internal/controller calls the scenarios. Dependencies point inward only.
package usecase

import (
	"context"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

type (
	// EventRepo stores events.
	EventRepo interface {
		Search(ctx context.Context, q entity.EventQuery) ([]entity.Event, error)
		ByID(ctx context.Context, id string) (*entity.Event, error)
		ByOrganizer(ctx context.Context, organizerID string) ([]entity.Event, error)
		ByModeration(ctx context.Context, status string, limit int) ([]entity.Event, error)
		ByExternalID(ctx context.Context, externalID string) (*entity.Event, error)
		Create(ctx context.Context, draft entity.Event) (entity.Event, error)
		// Update writes the draft; a nil cover keeps the stored one. nil = no such event.
		Update(ctx context.Context, id string, draft entity.Event) (*entity.Event, error)
		Delete(ctx context.Context, id string) (bool, error)
		// Moderate decides a pending event once. nil = not pending any more.
		Moderate(ctx context.Context, id string, publish bool, reason *string, reviewer string) (*entity.Event, error)
		// ToggleSignal: ok=false for an unknown type or event.
		ToggleSignal(ctx context.Context, eventID, userID, typ string) (enabled bool, count int, ok bool, err error)
		// RequestJoin: status, "invite_required", or "" for no such event.
		RequestJoin(ctx context.Context, eventID, userID, message string) (string, error)
		// ReviewJoin: "" when the caller does not own the event or there is no request.
		ReviewJoin(ctx context.Context, eventID, ownerID, userID string, approve bool) (string, error)
		FindLiveSignalCandidate(ctx context.Context, draft entity.Event) (*entity.Event, error)
	}

	// VenueCatalog answers what is known about a building (published plan or a default).
	VenueCatalog interface {
		Building(ctx context.Context, id string) (*entity.VenueBuilding, error)
	}

	// Clock is injected so scenarios are testable.
	Clock func() time.Time
)

type (
	// VenueDefaults is the reviewed catalog deployed with the server (landmarks and known plans).
	VenueDefaults interface {
		Building(id string) *entity.VenueBuilding
		All() []entity.VenueBuilding
	}

	// VenuePlanRepo stores edited and published plans. Save and Publish run in one transaction
	// with the row locked; the callbacks hold the domain rules.
	VenuePlanRepo interface {
		Published(ctx context.Context, id string) (*entity.VenueBuilding, error)
		Summaries(ctx context.Context) ([]entity.VenueSummary, error)
		State(ctx context.Context, id string) (*entity.VenueEditState, error)
		// SaveDraft creates the row from base when missing, checks the version and stores draft.
		SaveDraft(ctx context.Context, id string, expectedVersion int64, base *entity.VenueBuilding, draft entity.VenueBuilding) (*entity.VenueEditState, error)
		// Publish checks the version, lets prepare turn the draft into the published plan and stores it.
		Publish(ctx context.Context, id string, expectedVersion int64,
			prepare func(draft entity.VenueBuilding, old *entity.VenueBuilding) (entity.VenueBuilding, error)) (*entity.VenueEditState, error)
		Revision(ctx context.Context, id, revision string) (*entity.VenueBuilding, error)
		// EncodedSize is the stored size of a plan, for the 1 MB limit.
		EncodedSize(b entity.VenueBuilding) int
	}

	// MapReportRepo stores «Неточность на карте».
	MapReportRepo interface {
		Create(ctx context.Context, r entity.MapReport) (entity.MapReport, error)
		// ByStatus: open — oldest first, the rest newest first.
		ByStatus(ctx context.Context, status string, limit int) ([]entity.MapReport, error)
		// Resolve closes an open report. nil = no such report or already closed.
		Resolve(ctx context.Context, id string, fixed bool, note *string) (*entity.MapReport, error)
	}
)
