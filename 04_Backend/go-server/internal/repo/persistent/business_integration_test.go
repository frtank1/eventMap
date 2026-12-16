//go:build integration

package persistent_test

import (
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	"github.com/frtank1/eventmap/backend/internal/usecase/business"
)

func businessUC(pool *pgxpool.Pool) *business.UseCase {
	acc := persistent.NewAccountRepo(pool)
	return &business.UseCase{Business: acc.BusinessAccounts(), Quests: acc.Quests(), XP: acc.XP(),
		Notifications: acc.Notifications(), Secret: "it-secret"}
}

func TestBusinessApplyReapplyAndPinOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc := businessUC(pool)
	u := user(t, pool, "owner", "Дина")
	b := entity.NewBusiness()
	b.UserID, b.BIN, b.LegalName, b.BrandName, b.Category = u, "123456789012", "ТОО", "Кофейня", "cafe"
	b.Documents = []entity.BusinessDocument{{Kind: "registration", FileURL: "https://x/1.pdf"}, {Kind: "license", FileURL: "https://x/2.pdf"}}
	first, err := uc.Apply(ctx, b)
	if err != nil || first.Status != "pending" || len(first.Documents) != 2 {
		t.Fatalf("apply %+v %v", first, err)
	}
	reason := "Нет лицензии"
	got, err := uc.Review(ctx, first.ID, false, &reason)
	if err != nil || got.Status != "rejected" || *got.RejectReason != reason {
		t.Fatalf("reject %+v %v", got, err)
	}
	b.Documents = b.Documents[:1]
	again, err := uc.Apply(ctx, b)
	if err != nil || again.ID != first.ID {
		t.Fatalf("re-apply %+v %v", again, err)
	}
	var status string
	var rr *string
	var docs int
	if err := pool.QueryRow(ctx, "SELECT status, reject_reason, (SELECT count(*) FROM business_documents WHERE business_id = $1) FROM business_accounts WHERE id = $1", first.ID).Scan(&status, &rr, &docs); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || rr != nil || docs != 1 {
		t.Fatalf("after re-apply: %s %v docs=%d", status, rr, docs)
	}
	queue, err := uc.BusinessQueue(ctx, "pending")
	if err != nil || len(queue) != 1 || queue[0].ID != first.ID || len(queue[0].Documents) != 1 || queue[0].Documents[0].FileURL != "https://x/1.pdf" {
		t.Fatalf("moderation queue %+v %v", queue, err)
	}
	if _, err := uc.Review(ctx, first.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if queue, _ := uc.BusinessQueue(ctx, "pending"); len(queue) != 0 {
		t.Fatal("approved leaves the queue")
	}
	if queue, _ := uc.BusinessQueue(ctx, "approved"); len(queue) != 1 {
		t.Fatal("approved list")
	}
	anim, _ := uc.AddAnimation(ctx, "cafe", "Пар", "lottie/steam")
	_, _ = uc.AddAnimation(ctx, "club", "Диско", "lottie/disco")
	cat, list, err := uc.Animations(ctx, u)
	if err != nil || cat != "cafe" || len(list) != 1 {
		t.Fatalf("animations %s %+v %v", cat, list, err)
	}
	color := "#112233"
	out, err := uc.UpdatePin(ctx, u, nil, &color, &anim.ID)
	if err != nil || out.PinColor != color || *out.AnimationID != anim.ID || out.LogoURL != nil {
		t.Fatalf("pin %+v %v", out, err)
	}
	logo := "https://x/logo.png"
	if out, err = uc.UpdatePin(ctx, u, &logo, nil, nil); err != nil || out.PinColor != color || *out.LogoURL != logo {
		t.Fatalf("pin keeps what is not sent: %+v %v", out, err)
	}
}

func TestQuestRunOnPostgres(t *testing.T) {
	pool := pgtest.Pool(t)
	uc := businessUC(pool)
	owner, player := user(t, pool, "owner", "Дина"), user(t, pool, "player", "Аня")
	b := entity.NewBusiness()
	b.UserID, b.BIN, b.LegalName, b.BrandName, b.Category = owner, "123456789012", "ТОО", "Кофейня", "cafe"
	ap, _ := uc.Apply(ctx, b)
	_, _ = uc.Review(ctx, ap.ID, true, nil)
	place := "Кофейня на Мангилик Ел"
	q, err := uc.CreateQuest(ctx, owner, entity.Quest{Title: "Кофейный путь", PrizeTitle: "Капучино", Points: []entity.QuestPoint{
		{Lat: 51.128, Lng: 71.430, Condition: "geo", PlaceName: &place},
		{Lat: 51.090, Lng: 71.418, Condition: "purchase"},
	}})
	if err != nil || q.Status != "moderation" || q.BusinessBrand != "Кофейня" || len(q.Points) != 2 || q.Points[1].Ord != 2 {
		t.Fatalf("create %+v %v", q, err)
	}
	if list, _ := uc.Nearby(ctx, nil, ""); len(list) != 0 {
		t.Fatal("a quest in moderation is not on the map")
	}
	if _, err := uc.ReviewQuest(ctx, q.ID, true); err != nil {
		t.Fatal(err)
	}
	box := func(sw, ne float64) int {
		list, err := uc.Nearby(ctx, &entity.Bbox{SwLat: sw, SwLng: 71.0, NeLat: ne, NeLng: 72.0}, "")
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if box(51.0, 51.2) != 1 || box(51.1, 51.2) != 1 || box(43.0, 43.5) != 0 {
		t.Fatal("bbox filter")
	}

	p1, p2 := q.Points[0], q.Points[1]
	// Two first check-ins at once: one run, one check, the other is told the point is done.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = uc.Checkin(ctx, player, q.ID, p1.ID, &p1.Lat, &p1.Lng, nil, nil)
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one check-in counts: %v / %v", errs[0], errs[1])
	}
	var runs, checks, xp int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM quest_runs), (SELECT count(*) FROM quest_checkins),
		(SELECT COALESCE(sum(amount), 0) FROM xp_events WHERE user_id = $1)`, player).Scan(&runs, &checks, &xp); err != nil {
		t.Fatal(err)
	}
	if runs != 1 || checks != 1 || xp != 15 {
		t.Fatalf("runs=%d checks=%d xp=%d", runs, checks, xp)
	}

	code := business.ReceiptCode(p2.ID, "it-secret")
	r, err := uc.Checkin(ctx, player, q.ID, p2.ID, nil, nil, nil, &code)
	if err != nil || !r.Finished || r.PrizeQR == nil || len(*r.PrizeQR) != 32 || r.XPGained != 115 {
		t.Fatalf("finish %+v %v", r, err)
	}
	seen, err := uc.Quest(ctx, q.ID, player)
	if err != nil || seen.FinishersCount != 1 || !seen.MyRun.Finished || !seen.Points[0].CheckedByMe || *seen.Points[0].PlaceName != place {
		t.Fatalf("quest %+v %v", seen, err)
	}
	var notes int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1", player).Scan(&notes)
	if notes != 1 {
		t.Fatalf("finish notification: %d", notes)
	}
}
