//go:build integration

package persistent_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/pulse"
)

func TestPulseAggregationOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	now := time.Now()
	uc := &pulse.UseCase{Repo: persistent.NewEventRepo(pool).Pulse(), Secret: "k", Now: func() time.Time { return now }}
	if _, err := pool.Exec(ctx, `
		INSERT INTO events (id, title, category, status, lat, lng, going_count, live_viewers) VALUES
		  ('live', 'Концерт', 'music', 'live', 51.1, 71.4, 30, 40),
		  ('past', 'Было', 'music', 'past', 51.3, 71.6, 900, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO location_pings (user_hash, lat, lng, created_at_ms) VALUES ('old', 51.1, 71.4, $1)",
		now.Add(-16*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := uc.RecordPing(ctx, fmt.Sprintf("u%d", i), 51.1, 71.4); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 30; i++ {
		_ = uc.RecordPing(ctx, fmt.Sprintf("p%d", i), 51.2, 71.5)
	}
	// Two instances run the job at once: the advisory lock lets one pass through.
	var wg sync.WaitGroup
	ran := make([]bool, 2)
	for i := range ran {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			ran[i], err = uc.Repo.Aggregate(ctx, now.Add(-pulse.PingTTL).UnixMilli(), now.Add(-pulse.CrowdWindow).UnixMilli(),
				func(s usecase.PulseSnapshot) usecase.PulsePlan {
					time.Sleep(200 * time.Millisecond)
					return uc.Plan(s, now.UnixMilli())
				},
				now.UnixMilli())
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ran[0] == ran[1] {
		t.Fatalf("exactly one pass must run: %v", ran)
	}
	entries, anomalies, err := uc.Pulse(ctx, nil)
	if err != nil || len(entries) != 1 || entries[0].EventID != "live" || entries[0].Crowd10m != 12 || entries[0].Viewers != 40 {
		t.Fatalf("entries %+v %v", entries, err)
	}
	if len(anomalies) != 1 || anomalies[0].UserCount != 30 {
		t.Fatalf("anomalies %+v", anomalies)
	}
	var pings, old int
	_ = pool.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE user_hash = 'old') FROM location_pings").Scan(&pings, &old)
	if pings != 42 || old != 0 {
		t.Fatalf("pings %d, expired left %d", pings, old)
	}
	now = now.Add(11 * time.Minute)
	if err := uc.AggregateOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var ended *int64
	_ = pool.QueryRow(ctx, "SELECT ended_at_ms FROM pulse_anomalies").Scan(&ended)
	if ended == nil || *ended != now.UnixMilli() {
		t.Fatalf("a cooled-down anomaly closes: %v", ended)
	}
	if entries, _, _ := uc.Pulse(ctx, nil); entries[0].Crowd10m != 0 || entries[0].Glow < 0.2999 || entries[0].Glow > 0.3001 {
		t.Fatalf("the glow follows the crowd: %+v", entries)
	}
}
