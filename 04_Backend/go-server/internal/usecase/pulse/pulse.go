// Package pulse is the living map: opt-in pings, the glow of each live event and crowds with
// no event behind them (G1/G2/G9). Privacy rules from the Kotlin PulseService:
//   - pings are sent only when the user turned analytics on (the client checks the toggle);
//   - the user is stored as HMAC(userId, secret:day), so days cannot be linked;
//   - pings live 15 minutes; only aggregates leave the server, anomalies need k >= 30 people.
package pulse

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

const (
	PingTTL        = 15 * time.Minute
	CrowdWindow    = 10 * time.Minute
	NearEventDeg   = 0.003 // ~300 m
	CellDeg        = 0.003 // clustering cell
	KAnomaly       = 30    // k-anonymity of an anomaly
	CloseBelow     = 10    // an open anomaly closes when no cell nearby keeps this many
	AggregateEvery = 30 * time.Second
	dayMs          = 24 * 60 * 60 * 1000
)

type UseCase struct {
	Repo   usecase.PulseRepo
	Secret string
	Now    func() time.Time
	NewID  func() string // uuid by default; tests pin it
}

// DailyHash is HMAC-SHA256(userId) keyed with "secret:day", hex, first 48 chars.
func DailyHash(secret, userID string, nowMs int64) string {
	mac := hmac.New(sha256.New, []byte(secret+":"+strconv.FormatInt(nowMs/dayMs, 10)))
	mac.Write([]byte(userID))
	return hex.EncodeToString(mac.Sum(nil))[:48]
}

func (uc *UseCase) RecordPing(ctx context.Context, userID string, lat, lng float64) error {
	now := uc.Now().UnixMilli()
	return uc.Repo.AddPing(ctx, DailyHash(uc.Secret, userID, now), lat, lng, now)
}

// Pulse: the glow of every aggregated event and the open anomalies inside the box.
func (uc *UseCase) Pulse(ctx context.Context, bbox *entity.Bbox) ([]entity.PulseEntry, []entity.Anomaly, error) {
	entries, err := uc.Repo.Aggregates(ctx)
	if err != nil {
		return nil, nil, err
	}
	all, err := uc.Repo.OpenAnomalies(ctx)
	if err != nil {
		return nil, nil, err
	}
	anomalies := []entity.Anomaly{}
	for _, a := range all {
		if bbox == nil || bbox.Contains(a.Lat, a.Lng) {
			anomalies = append(anomalies, a)
		}
	}
	return entries, anomalies, nil
}

// AggregateOnce is one pass of the job. With several instances only one pass runs at a time.
func (uc *UseCase) AggregateOnce(ctx context.Context) error {
	now := uc.Now().UnixMilli()
	_, err := uc.Repo.Aggregate(ctx, now-PingTTL.Milliseconds(), now-CrowdWindow.Milliseconds(),
		func(s usecase.PulseSnapshot) usecase.PulsePlan { return uc.Plan(s, now) }, now)
	return err
}

// Run aggregates every 30 seconds until ctx ends. A failed pass is logged and the loop goes on.
func (uc *UseCase) Run(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(AggregateEvery)
	defer t.Stop()
	for {
		if err := uc.AggregateOnce(ctx); err != nil && ctx.Err() == nil {
			log.Warn("pulse aggregation failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type cell struct{ lat, lng int }

// round is Kotlin's roundToInt: halves go up, also for negative numbers.
func round(x float64) int { return int(math.Floor(x + 0.5)) }

//nolint:unparam // the two radii (NearEventDeg, CellDeg) are separate settings that happen to be equal now
func near(a, b, within float64) bool { return math.Abs(a-b) < within }

// Plan is the pure part of a pass: per-event glow and crowd, anomalies to open and to close.
func (uc *UseCase) Plan(s usecase.PulseSnapshot, now int64) usecase.PulsePlan {
	var plan usecase.PulsePlan
	for _, e := range s.Events {
		people := map[string]bool{}
		for _, p := range s.Pings {
			if near(p.Lat, e.Lat, NearEventDeg) && near(p.Lng, e.Lng, NearEventDeg) {
				people[p.UserHash] = true
			}
		}
		crowd := len(people)
		glow := min(float32(1), float32(e.Going)/150+float32(crowd)/60+float32(e.LiveViewers)/400)
		plan.Aggregates = append(plan.Aggregates, entity.PulseEntry{EventID: e.ID, Glow: glow, Crowd10m: crowd, Viewers: e.LiveViewers})
	}

	cells := map[cell]map[string]bool{}
	var order []cell // first-seen order keeps a pass deterministic
	for _, p := range s.Pings {
		k := cell{round(p.Lat / CellDeg), round(p.Lng / CellDeg)}
		if cells[k] == nil {
			cells[k] = map[string]bool{}
			order = append(order, k)
		}
		cells[k][p.UserHash] = true
	}
	for _, k := range order {
		users := cells[k]
		clat, clng := float64(k.lat)*CellDeg, float64(k.lng)*CellDeg
		if len(users) < KAnomaly {
			continue
		}
		atEvent := false
		for _, e := range s.Events {
			if near(e.Lat, clat, NearEventDeg) && near(e.Lng, clng, NearEventDeg) {
				atEvent = true
				break
			}
		}
		if atEvent {
			continue
		}
		exists := false
		for _, a := range s.Anomalies {
			if near(a.Lat, clat, CellDeg) && near(a.Lng, clng, CellDeg) {
				exists = true
				break
			}
		}
		if !exists {
			id := uuid.NewString()
			if uc.NewID != nil {
				id = uc.NewID()
			}
			plan.Open = append(plan.Open, entity.Anomaly{ID: id, Lat: clat, Lng: clng, UserCount: len(users), StartedAtMs: now})
		}
	}
	for _, a := range s.Anomalies {
		hot := false
		for k, users := range cells {
			if len(users) >= CloseBelow && near(float64(k.lat)*CellDeg, a.Lat, CellDeg) && near(float64(k.lng)*CellDeg, a.Lng, CellDeg) {
				hot = true
				break
			}
		}
		if !hot {
			plan.Close = append(plan.Close, a.ID)
		}
	}
	return plan
}
