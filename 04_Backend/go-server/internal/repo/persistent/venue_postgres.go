package persistent

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// VenuePlanRepo implements usecase.VenuePlanRepo on venue_plans and venue_revisions.
type VenuePlanRepo struct {
	Pool *pgxpool.Pool
	Q    *dbq.Queries
	Now  func() time.Time
}

var _ usecase.VenuePlanRepo = (*VenuePlanRepo)(nil)

func NewVenuePlanRepo(pool *pgxpool.Pool) *VenuePlanRepo {
	return &VenuePlanRepo{Pool: pool, Q: dbq.New(pool), Now: time.Now}
}

func (r *VenuePlanRepo) EncodedSize(b entity.VenueBuilding) int { return len(encodeBuilding(b)) }

func (r *VenuePlanRepo) Published(ctx context.Context, id string) (*entity.VenueBuilding, error) {
	doc, err := r.Q.VenuePublished(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && doc == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeBuilding(*doc)
}

func (r *VenuePlanRepo) Summaries(ctx context.Context) ([]entity.VenueSummary, error) {
	rows, err := r.Q.VenueSummaries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]entity.VenueSummary, 0, len(rows))
	for _, x := range rows {
		out = append(out, entity.VenueSummary{BuildingID: x.BuildingID, Name: x.BuildingName, Version: x.EditVersion})
	}
	return out, nil
}

func state(ctx context.Context, q *dbq.Queries, row dbq.VenuePlan) (*entity.VenueEditState, error) {
	draft, err := decodeBuilding(row.DraftJson)
	if err != nil {
		return nil, err
	}
	st := &entity.VenueEditState{Version: row.EditVersion, Draft: *draft, History: []entity.VenueRevision{}}
	if row.PublishedJson != nil {
		if st.Published, err = decodeBuilding(*row.PublishedJson); err != nil {
			return nil, err
		}
	}
	hist, err := q.VenueHistory(ctx, row.BuildingID)
	if err != nil {
		return nil, err
	}
	for _, h := range hist {
		st.History = append(st.History, entity.VenueRevision{Revision: h.Revision, PublishedAtMs: h.PublishedAtMs})
	}
	return st, nil
}

func (r *VenuePlanRepo) State(ctx context.Context, id string) (*entity.VenueEditState, error) {
	row, err := r.Q.VenuePlan(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return state(ctx, r.Q, row)
}

func (r *VenuePlanRepo) SaveDraft(ctx context.Context, id string, expected int64, base *entity.VenueBuilding, draft entity.VenueBuilding) (*entity.VenueEditState, error) {
	var out *entity.VenueEditState
	err := pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		q := r.Q.WithTx(tx)
		now := r.Now().UnixMilli()
		// The conflict-safe insert and row lock also cover first saves from two instances.
		if base != nil {
			if err := q.InsertVenueBase(ctx, dbq.InsertVenueBaseParams{BuildingID: id, BuildingName: base.Name,
				DraftJson: encodeBuilding(*base), UpdatedAtMs: now}); err != nil {
				return err
			}
		}
		cur, err := q.VenuePlanForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.ErrVenueMissing
		}
		if err != nil {
			return err
		}
		if cur.EditVersion != expected {
			return entity.ErrVenueConflict
		}
		if err := q.SaveVenueDraft(ctx, dbq.SaveVenueDraftParams{BuildingID: id, DraftJson: encodeBuilding(draft),
			BuildingName: draft.Name, EditVersion: expected + 1, UpdatedAtMs: now}); err != nil {
			return err
		}
		row, err := q.VenuePlan(ctx, id)
		if err != nil {
			return err
		}
		out, err = state(ctx, q, row)
		return err
	})
	return out, err
}

func (r *VenuePlanRepo) Publish(ctx context.Context, id string, expected int64,
	prepare func(draft entity.VenueBuilding, old *entity.VenueBuilding) (entity.VenueBuilding, error)) (*entity.VenueEditState, error) {
	var out *entity.VenueEditState
	err := pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		q := r.Q.WithTx(tx)
		cur, err := q.VenuePlanForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.ErrVenueMissing
		}
		if err != nil {
			return err
		}
		if cur.EditVersion != expected {
			return entity.ErrVenueConflict
		}
		draft, err := decodeBuilding(cur.DraftJson)
		if err != nil {
			return err
		}
		var old *entity.VenueBuilding
		if cur.PublishedJson != nil {
			if old, err = decodeBuilding(*cur.PublishedJson); err != nil {
				return err
			}
		}
		published, err := prepare(*draft, old)
		if err != nil {
			return err
		}
		doc, now := encodeBuilding(published), r.Now().UnixMilli()
		if err := q.InsertVenueRevision(ctx, dbq.InsertVenueRevisionParams{Revision: published.Revision, BuildingID: id,
			DocumentJson: doc, PublishedAtMs: now}); err != nil {
			return err
		}
		if err := q.PublishVenue(ctx, dbq.PublishVenueParams{BuildingID: id, PublishedJson: &doc,
			EditVersion: expected + 1, UpdatedAtMs: now}); err != nil {
			return err
		}
		row, err := q.VenuePlan(ctx, id)
		if err != nil {
			return err
		}
		out, err = state(ctx, q, row)
		return err
	})
	return out, err
}

func (r *VenuePlanRepo) Revision(ctx context.Context, id, revision string) (*entity.VenueBuilding, error) {
	doc, err := r.Q.VenueRevision(ctx, dbq.VenueRevisionParams{BuildingID: id, Revision: revision})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeBuilding(doc)
}
