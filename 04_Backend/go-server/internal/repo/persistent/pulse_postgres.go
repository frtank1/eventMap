package persistent

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

var _ usecase.PulseRepo = pulseRepo{}

func (r *EventRepo) Pulse() usecase.PulseRepo { return pulseRepo{r} }

type pulseRepo struct{ r *EventRepo }

func (p pulseRepo) AddPing(ctx context.Context, hash string, lat, lng float64, atMs int64) error {
	return p.r.Q.InsertPing(ctx, dbq.InsertPingParams{UserHash: hash, Lat: lat, Lng: lng, CreatedAtMs: atMs})
}

func (p pulseRepo) Aggregates(ctx context.Context) ([]entity.PulseEntry, error) {
	rows, err := p.r.Q.PulseAggregates(ctx)
	out := make([]entity.PulseEntry, len(rows))
	for i, a := range rows {
		out[i] = entity.PulseEntry{EventID: a.EventID, Glow: a.Glow, Crowd10m: int(a.Crowd10m), Viewers: int(a.Viewers)}
	}
	return out, err
}

func anomaliesOf(q *dbq.Queries, ctx context.Context) ([]entity.Anomaly, error) {
	rows, err := q.OpenAnomalies(ctx)
	out := make([]entity.Anomaly, len(rows))
	for i, a := range rows {
		out[i] = entity.Anomaly{ID: a.ID, Lat: a.Lat, Lng: a.Lng, UserCount: int(a.UserCount), StartedAtMs: a.StartedAtMs}
	}
	return out, err
}

func (p pulseRepo) OpenAnomalies(ctx context.Context) ([]entity.Anomaly, error) {
	return anomaliesOf(p.r.Q, ctx)
}

func (p pulseRepo) Aggregate(ctx context.Context, dropBefore, since int64, plan func(usecase.PulseSnapshot) usecase.PulsePlan, at int64) (bool, error) {
	ran := false
	err := pgx.BeginFunc(ctx, p.r.Pool, func(tx pgx.Tx) error {
		q := p.r.Q.WithTx(tx)
		got, err := q.TryPulseLock(ctx)
		if err != nil || !got {
			return err
		}
		ran = true
		if err := q.DeleteOldPings(ctx, dropBefore); err != nil {
			return err
		}
		var s usecase.PulseSnapshot
		pings, err := q.RecentPings(ctx, since)
		if err != nil {
			return err
		}
		for _, x := range pings {
			s.Pings = append(s.Pings, entity.Ping{UserHash: x.UserHash, Lat: x.Lat, Lng: x.Lng})
		}
		events, err := q.PulseEvents(ctx)
		if err != nil {
			return err
		}
		for _, e := range events {
			s.Events = append(s.Events, entity.PulseEvent{ID: e.ID, Lat: e.Lat, Lng: e.Lng, Going: int(e.GoingCount), LiveViewers: int(e.LiveViewers)})
		}
		if s.Anomalies, err = anomaliesOf(q, ctx); err != nil {
			return err
		}
		out := plan(s)
		for _, a := range out.Aggregates {
			if err := q.UpsertPulseAggregate(ctx, dbq.UpsertPulseAggregateParams{EventID: a.EventID, Glow: a.Glow,
				Crowd10m: int32(a.Crowd10m), Viewers: int32(a.Viewers), UpdatedAtMs: at}); err != nil {
				return err
			}
		}
		for _, a := range out.Open {
			if err := q.InsertAnomaly(ctx, dbq.InsertAnomalyParams{ID: a.ID, Lat: a.Lat, Lng: a.Lng,
				UserCount: int32(a.UserCount), StartedAtMs: a.StartedAtMs}); err != nil {
				return err
			}
		}
		for _, id := range out.Close {
			if err := q.CloseAnomaly(ctx, dbq.CloseAnomalyParams{ID: id, EndedAtMs: &at}); err != nil {
				return err
			}
		}
		return nil
	})
	return ran, err
}
