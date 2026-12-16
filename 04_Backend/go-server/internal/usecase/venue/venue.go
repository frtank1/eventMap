// Package venue: building plans — the public catalog and the admin plan editor.
package venue

import (
	"context"
	"sort"

	"github.com/google/uuid"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// UseCase is the catalog (published plan, else the deployed default) and the editor.
// No process cache: several instances immediately observe committed publications.
type UseCase struct {
	Plans    usecase.VenuePlanRepo
	Defaults usecase.VenueDefaults
}

func New(plans usecase.VenuePlanRepo, defaults usecase.VenueDefaults) *UseCase {
	return &UseCase{Plans: plans, Defaults: defaults}
}

var _ usecase.VenueCatalog = (*UseCase)(nil)

func (u *UseCase) Building(ctx context.Context, id string) (*entity.VenueBuilding, error) {
	if !entity.ValidBuildingID(id) {
		return nil, nil
	}
	b, err := u.Plans.Published(ctx, id)
	if err != nil || b != nil {
		return b, err
	}
	return u.Defaults.Building(id), nil
}

func (u *UseCase) List(ctx context.Context) ([]entity.VenueSummary, error) {
	stored, err := u.Plans.Summaries(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]entity.VenueSummary{}
	for _, b := range u.Defaults.All() {
		byID[b.BuildingID] = entity.VenueSummary{BuildingID: b.BuildingID, Name: b.Name}
	}
	for _, s := range stored {
		byID[s.BuildingID] = s
	}
	out := make([]entity.VenueSummary, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BuildingID < out[j].BuildingID })
	if len(out) > 500 {
		out = out[:500]
	}
	return out, nil
}

// Editor: the stored edit state, or the deployed default as version 0.
func (u *UseCase) Editor(ctx context.Context, id string) (*entity.VenueEditState, error) {
	if !entity.ValidBuildingID(id) {
		return nil, nil
	}
	st, err := u.Plans.State(ctx, id)
	if err != nil || st != nil {
		return st, err
	}
	if b := u.Defaults.Building(id); b != nil {
		return &entity.VenueEditState{Version: 0, Draft: *b, Published: b, History: []entity.VenueRevision{}}, nil
	}
	return nil, nil
}

var errInvalid = &entity.VenueEditError{Code: "INVALID_PLAN", Message: "Проверьте ID, размеры схемы, уникальность этажей/помещений и контуры в пределах плана"}

func (u *UseCase) Save(ctx context.Context, id string, expectedVersion int64, b entity.VenueBuilding) (*entity.VenueEditState, error) {
	b.Revision = "draft"
	if expectedVersion < 0 || b.BuildingID != id || !b.IsValid() || u.Plans.EncodedSize(b) > 1_000_000 {
		return nil, errInvalid
	}
	return u.Plans.SaveDraft(ctx, id, expectedVersion, u.Defaults.Building(id), b)
}

func (u *UseCase) Publish(ctx context.Context, id string, expectedVersion int64) (*entity.VenueEditState, error) {
	return u.Plans.Publish(ctx, id, expectedVersion, func(draft entity.VenueBuilding, old *entity.VenueBuilding) (entity.VenueBuilding, error) {
		// Keeping previously published identities prevents broken event references.
		if old != nil && entity.RemovesPublishedIDs(old, &draft) {
			return draft, &entity.VenueEditError{Code: "REFERENCES_REMOVED",
				Message: "Нельзя удалять опубликованные ID этажей или помещений. Сохраните ID; можно изменить название, контур или убрать рисунок."}
		}
		draft.Revision = "p-" + uuid.NewString()
		if !draft.IsValid() {
			return draft, &entity.VenueEditError{Code: "INVALID_PLAN", Message: "Схема не прошла проверку"}
		}
		return draft, nil
	})
}

func (u *UseCase) Revision(ctx context.Context, id, revision string) (*entity.VenueBuilding, error) {
	return u.Plans.Revision(ctx, id, revision)
}
