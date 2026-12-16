package persistent

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// MapReportRepo implements usecase.MapReportRepo on map_reports.
type MapReportRepo struct {
	Q   *dbq.Queries
	Now func() time.Time
}

var _ usecase.MapReportRepo = (*MapReportRepo)(nil)

func NewMapReportRepo(pool *pgxpool.Pool) *MapReportRepo {
	return &MapReportRepo{Q: dbq.New(pool), Now: time.Now}
}

func reportFrom(r dbq.MapReport) entity.MapReport {
	return entity.MapReport{ID: r.ID, Kind: r.Kind, Lat: r.Lat, Lng: r.Lng, BuildingID: r.BuildingID,
		PlaceTitle: r.PlaceTitle, ShownAddress: r.ShownAddress, Comment: r.Comment, Contact: r.Contact,
		DataRelease: r.DataRelease, Status: r.Status, Resolution: r.Resolution, ResolvedAtMs: r.ResolvedAtMs,
		CreatedAtMs: r.CreatedAtMs}
}

func (r *MapReportRepo) Create(ctx context.Context, m entity.MapReport) (entity.MapReport, error) {
	m.ID, m.Status, m.CreatedAtMs = uuid.NewString(), "open", r.Now().UnixMilli()
	err := r.Q.InsertMapReport(ctx, dbq.InsertMapReportParams{ID: m.ID, Kind: m.Kind, Lat: m.Lat, Lng: m.Lng,
		BuildingID: m.BuildingID, PlaceTitle: m.PlaceTitle, ShownAddress: m.ShownAddress, Comment: m.Comment,
		Contact: m.Contact, DataRelease: m.DataRelease, CreatedAtMs: m.CreatedAtMs})
	return m, err
}

func (r *MapReportRepo) ByStatus(ctx context.Context, status string, limit int) ([]entity.MapReport, error) {
	var rows []dbq.MapReport
	var err error
	if status == "open" {
		rows, err = r.Q.MapReportsAsc(ctx, dbq.MapReportsAscParams{Status: status, Lim: int32(limit)})
	} else {
		rows, err = r.Q.MapReportsDesc(ctx, dbq.MapReportsDescParams{Status: status, Lim: int32(limit)})
	}
	if err != nil {
		return nil, err
	}
	out := make([]entity.MapReport, 0, len(rows))
	for _, x := range rows {
		out = append(out, reportFrom(x))
	}
	return out, nil
}

func (r *MapReportRepo) Resolve(ctx context.Context, id string, fixed bool, note *string) (*entity.MapReport, error) {
	status := "rejected"
	if fixed {
		status = "fixed"
	}
	now := r.Now().UnixMilli()
	n, err := r.Q.ResolveMapReport(ctx, dbq.ResolveMapReportParams{ID: id, Status: status, Resolution: note, ResolvedAtMs: &now})
	if err != nil || n == 0 {
		return nil, err
	}
	row, err := r.Q.MapReportByID(ctx, id)
	if err != nil {
		return nil, err
	}
	m := reportFrom(row)
	return &m, nil
}
