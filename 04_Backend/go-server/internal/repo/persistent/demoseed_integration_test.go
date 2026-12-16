//go:build integration

package persistent_test

import (
	"sync"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
)

func TestDemoSeedOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC) // a Wednesday
	var wg sync.WaitGroup
	results := make([]bool, 3)
	for i := range results { // three instances start at once: one seeds
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := persistent.SeedDemo(ctx, pool, "$2a$10$hash", now)
			if err != nil {
				t.Error(err)
			}
			results[i] = ok
		}()
	}
	wg.Wait()
	seeded := 0
	for _, ok := range results {
		if ok {
			seeded++
		}
	}
	count := func(q string) (n int) {
		if err := pool.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(q, err)
		}
		return n
	}
	// 3 + 30 days, of which 4 or 5 Saturdays with two events: from Wednesday 16.12 there are 4.
	if seeded != 1 || count("SELECT count(*) FROM events") != 3+30+4 || count("SELECT count(*) FROM users") != 5 ||
		count("SELECT count(*) FROM friendships WHERE status = 'accepted'") != 6 || count("SELECT count(*) FROM organizer_subscriptions") != 20 ||
		count("SELECT count(*) FROM quest_points") != 9 || count("SELECT count(*) FROM event_comments") != 5 ||
		count("SELECT count(*) FROM attendance WHERE type = 'was'") != 4 {
		t.Fatal("seeded once with everything")
	}
	var start, end, status string
	_ = pool.QueryRow(ctx, "SELECT start_at, end_at, status FROM events WHERE id = 'seed-ev-nightbeats'").Scan(&start, &end, &status)
	if start != "2026-12-16T20:00" || end != "2026-12-16T23:00" || status != "live" {
		t.Fatal(start, end, status) // 20 + 4 hours is capped at 23:00, like Kotlin
	}
	if count("SELECT count(*) FROM events WHERE id = 'seed-ev-dj-2'") != 1 || count("SELECT count(*) FROM events WHERE id = 'seed-ev-kids-3' AND organizer_id IS NULL") != 1 {
		t.Fatal("Friday 18.12 is a DJ set; Saturday's kids day has no organizer")
	}
	if ok, err := persistent.SeedDemo(ctx, pool, "x", now); ok || err != nil {
		t.Fatal("a filled database is left alone")
	}
}
