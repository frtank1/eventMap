package pulse_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase/pulse"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// The rules of the Kotlin PulseService (the Kotlin server had no tests for them).

var ctx = context.Background()

const day = 20800 * 24 * 3600 * 1000

func TestDailyHash(t *testing.T) {
	// openssl: printf u1 | openssl dgst -sha256 -hmac "k:20800"
	if h := pulse.DailyHash("k", "u1", day+123); h != "4d9161d81b303fb0d316d9219b85528eab6be32259b2d757" {
		t.Fatal(h)
	}
	if pulse.DailyHash("k", "u1", day) == pulse.DailyHash("k", "u1", day+24*3600*1000) {
		t.Fatal("the salt must change every day")
	}
}

func setup() (*pulse.UseCase, *usecasetest.Pulse, *time.Time) {
	repo := usecasetest.NewPulse()
	now := time.UnixMilli(day + 12*3600*1000)
	n := 0
	uc := &pulse.UseCase{Repo: repo, Secret: "k", Now: func() time.Time { return now },
		NewID: func() string { n++; return fmt.Sprintf("a%d", n) }}
	return uc, repo, &now
}

// crowd sends one ping from each of n people at the point.
func crowd(t *testing.T, uc *pulse.UseCase, prefix string, n int, lat, lng float64) {
	for i := 0; i < n; i++ {
		if err := uc.RecordPing(ctx, fmt.Sprintf("%s%d", prefix, i), lat, lng); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGlowAndCrowdPerEvent(t *testing.T) {
	uc, repo, _ := setup()
	repo.Events = []entity.PulseEvent{{ID: "e1", Lat: 51.1, Lng: 71.4, Going: 30, LiveViewers: 40}, {ID: "e2", Lat: 43.2, Lng: 76.9, Going: 900}}
	crowd(t, uc, "u", 12, 51.1015, 71.4) // ~170 m away: counted
	crowd(t, uc, "u", 3, 51.1, 71.4)     // the same people again: counted once
	crowd(t, uc, "far", 5, 51.11, 71.4)  // ~1 km: not counted
	if err := uc.AggregateOnce(ctx); err != nil {
		t.Fatal(err)
	}
	e1, e2 := repo.Entries["e1"], repo.Entries["e2"]
	// 30/150 + 12/60 + 40/400 = 0.5
	if e1.Crowd10m != 12 || e1.Viewers != 40 || e1.Glow < 0.4999 || e1.Glow > 0.5001 || e2.Glow != 1 {
		t.Fatalf("e1 %+v, e2 %+v", e1, e2)
	}
}

func TestAnomaliesNeedThirtyPeopleAwayFromEvents(t *testing.T) {
	uc, repo, now := setup()
	repo.Events = []entity.PulseEvent{{ID: "e1", Lat: 51.1, Lng: 71.4}}
	crowd(t, uc, "x", 29, 51.2, 71.5) // one short of k
	crowd(t, uc, "y", 40, 51.1, 71.4) // a crowd at an event is the event's crowd
	_ = uc.AggregateOnce(ctx)
	if _, list, _ := uc.Pulse(ctx, nil); len(list) != 0 {
		t.Fatalf("no anomaly yet: %+v", list)
	}
	crowd(t, uc, "z", 1, 51.2, 71.5)
	_ = uc.AggregateOnce(ctx)
	_, list, _ := uc.Pulse(ctx, nil) // the centre snaps to the 0.003° grid
	if len(list) != 1 || list[0].UserCount != 30 || list[0].StartedAtMs != now.UnixMilli() || list[0].Lat < 51.198 || list[0].Lat > 51.202 {
		t.Fatalf("anomaly %+v", list)
	}
	_ = uc.AggregateOnce(ctx) // still hot: no second anomaly for the same place
	if _, again, _ := uc.Pulse(ctx, nil); len(again) != 1 {
		t.Fatalf("one anomaly per place: %+v", again)
	}
	if _, out, _ := uc.Pulse(ctx, &entity.Bbox{SwLat: 43, SwLng: 76, NeLat: 44, NeLng: 77}); len(out) != 0 {
		t.Fatal("the box filters anomalies")
	}
	*now = now.Add(11 * time.Minute) // pings leave the 10-minute window: it cools down and closes
	_ = uc.AggregateOnce(ctx)
	if _, closed, _ := uc.Pulse(ctx, nil); len(closed) != 0 {
		t.Fatalf("closed: %+v", closed)
	}
	*now = now.Add(5 * time.Minute)
	_ = uc.AggregateOnce(ctx)
	if len(repo.Pings) != 0 {
		t.Fatalf("pings older than 15 minutes are deleted: %d left", len(repo.Pings))
	}
}

func TestRunStopsWithContext(t *testing.T) {
	uc, _, _ := setup()
	c, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { uc.Run(c, nil); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the job did not stop")
	}
}
