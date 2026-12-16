package business_test

import (
	"context"
	"errors"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/business"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// The rules of the Kotlin BusinessUseCases and QuestUseCases (the Kotlin server had no tests for them).

var ctx = context.Background()

func setup() (*business.UseCase, *usecasetest.Biz, *usecasetest.Accounts) {
	acc, biz := usecasetest.NewAccounts(), usecasetest.NewBiz()
	return &business.UseCase{Business: biz.BusinessRepo(), Quests: biz.QuestRepo(), XP: biz.XPRepo(),
		Notifications: acc.Notifications(), Secret: "k-test"}, biz, acc
}

func code(t *testing.T, err error) string {
	t.Helper()
	var rj *business.Rejection
	if !errors.As(err, &rj) {
		t.Fatalf("want a rejection, got %v", err)
	}
	return rj.Code
}

func application(user string) entity.Business {
	b := entity.NewBusiness()
	b.UserID, b.BIN, b.LegalName, b.BrandName, b.Category = user, "123456789012", " ТОО Кофе ", " Кофейня ", "cafe"
	return b
}

// approved files an application and approves it.
func approved(t *testing.T, uc *business.UseCase, user string) *entity.Business {
	t.Helper()
	b, err := uc.Apply(ctx, application(user))
	if err != nil {
		t.Fatal(err)
	}
	b, err = uc.Review(ctx, b.ID, true, nil)
	if err != nil || b.Status != "approved" {
		t.Fatalf("review: %+v %v", b, err)
	}
	return b
}

func TestReceiptCodeIsHMACSHA256Prefix(t *testing.T) {
	// Vector from openssl: printf point-1 | openssl dgst -sha256 -hmac k-test
	if got := business.ReceiptCode("point-1", "k-test"); got != "ac46c417dd5822db" {
		t.Fatalf("receipt code = %s", got)
	}
}

func TestApplyRules(t *testing.T) {
	uc, _, _ := setup()
	for name, mut := range map[string]func(*entity.Business){
		"BAD_BIN":     func(b *entity.Business) { b.BIN = "12345678901a" },
		"BAD_REQUEST": func(b *entity.Business) { b.BrandName = "  " },
	} {
		b := application("u1")
		mut(&b)
		if _, err := uc.Apply(ctx, b); code(t, err) != name {
			t.Fatalf("%s: got %v", name, err)
		}
	}
	b := application("u1")
	b.Category = ""
	if _, err := uc.Apply(ctx, b); code(t, err) != "BAD_REQUEST" {
		t.Fatal(err)
	}

	first, err := uc.Apply(ctx, application("u1"))
	if err != nil || first.Status != "pending" || first.BrandName != "Кофейня" || first.PinColor != "#FF5C8A" {
		t.Fatalf("apply: %+v %v", first, err)
	}
	if _, err := uc.Apply(ctx, application("u1")); code(t, err) != "ALREADY_EXISTS" {
		t.Fatal(err)
	}
	reason := "Нет документов"
	if _, err := uc.Review(ctx, first.ID, false, &reason); err != nil {
		t.Fatal(err)
	}
	again, err := uc.Apply(ctx, application("u1"))
	if err != nil || again.ID != first.ID || again.Status != "pending" {
		t.Fatalf("re-apply after rejection: %+v %v", again, err)
	}
	if _, err := uc.Review(ctx, first.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Apply(ctx, application("u1")); code(t, err) != "ALREADY_APPROVED" {
		t.Fatal(err)
	}
	if b, _ := uc.Review(ctx, "nope", true, nil); b != nil {
		t.Fatal("review of a missing application must be nil")
	}
}

func TestPinOnlyOwnCategory(t *testing.T) {
	uc, _, _ := setup()
	if _, _, err := uc.Animations(ctx, "u1"); !errors.Is(err, business.ErrNoBusiness) {
		t.Fatal(err)
	}
	if _, err := uc.UpdatePin(ctx, "u1", nil, nil, nil); !errors.Is(err, business.ErrNoBusiness) {
		t.Fatal(err)
	}
	approved(t, uc, "u1")
	mine, _ := uc.AddAnimation(ctx, "cafe", "Пар", "lottie/steam")
	other, _ := uc.AddAnimation(ctx, "club", "Диско", "lottie/disco")

	cat, list, err := uc.Animations(ctx, "u1")
	if err != nil || cat != "cafe" || len(list) != 1 || list[0].ID != mine.ID {
		t.Fatalf("animations: %s %+v %v", cat, list, err)
	}
	bad := "red"
	if _, err := uc.UpdatePin(ctx, "u1", nil, &bad, nil); code(t, err) != "BAD_COLOR" {
		t.Fatal(err)
	}
	missing := "nope"
	if _, err := uc.UpdatePin(ctx, "u1", nil, nil, &missing); code(t, err) != "ANIMATION_NOT_FOUND" {
		t.Fatal(err)
	}
	var rj *business.Rejection
	_, err = uc.UpdatePin(ctx, "u1", nil, nil, &other.ID)
	if !errors.As(err, &rj) || rj.Code != "WRONG_CATEGORY" || rj.Message != "Анимация из набора «club» — твоя категория «cafe»" {
		t.Fatal(err)
	}
	color := "#00aaFF"
	b, err := uc.UpdatePin(ctx, "u1", nil, &color, &mine.ID)
	if err != nil || b.PinColor != color || *b.AnimationID != mine.ID {
		t.Fatalf("pin: %+v %v", b, err)
	}
}

func points(conds ...string) []entity.QuestPoint {
	out := make([]entity.QuestPoint, len(conds))
	for i, c := range conds {
		out[i] = entity.QuestPoint{Lat: 51.128 + float64(i)/100, Lng: 71.430, Condition: c}
	}
	return out
}

func TestCreateQuestRules(t *testing.T) {
	uc, _, _ := setup()
	q := entity.Quest{Title: "Кофейный путь", PrizeTitle: "Капучино", Points: points("geo")}
	if _, err := uc.CreateQuest(ctx, "u1", q); code(t, err) != "NO_BUSINESS" {
		t.Fatal(err)
	}
	if _, err := uc.Apply(ctx, application("u1")); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateQuest(ctx, "u1", q); code(t, err) != "NOT_APPROVED" {
		t.Fatal(err)
	}
	b, _ := uc.Mine(ctx, "u1")
	_, _ = uc.Review(ctx, b.ID, true, nil)
	for want, bad := range map[string]entity.Quest{
		"BAD_POINTS":    {Title: "x", PrizeTitle: "y", Points: nil},
		"BAD_CONDITION": {Title: "x", PrizeTitle: "y", Points: points("geo", "dance")},
	} {
		if _, err := uc.CreateQuest(ctx, "u1", bad); code(t, err) != want {
			t.Fatalf("%s: %v", want, err)
		}
	}
	eleven := entity.Quest{Title: "x", PrizeTitle: "y", Points: points("geo", "geo", "geo", "geo", "geo", "geo", "geo", "geo", "geo", "geo", "geo")}
	if _, err := uc.CreateQuest(ctx, "u1", eleven); code(t, err) != "BAD_POINTS" {
		t.Fatal(err)
	}
	if _, err := uc.CreateQuest(ctx, "u1", entity.Quest{Title: " ", PrizeTitle: "y", Points: points("geo")}); code(t, err) != "BAD_REQUEST" {
		t.Fatal(err)
	}
	out, err := uc.CreateQuest(ctx, "u1", q)
	if err != nil || out.Status != "moderation" || out.BusinessBrand != "Кофейня" || out.Points[0].Ord != 1 {
		t.Fatalf("create: %+v %v", out, err)
	}
}

func f(v float64) *float64 { return &v }
func s(v string) *string   { return &v }

func TestQuestCheckinChainProofsXPAndPrize(t *testing.T) {
	uc, biz, acc := setup()
	approved(t, uc, "owner")
	q, err := uc.CreateQuest(ctx, "owner", entity.Quest{Title: "Кофейный путь", PrizeTitle: "Капучино", OrderedChain: true,
		Points: points("geo", "photo", "purchase")})
	if err != nil {
		t.Fatal(err)
	}
	p1, p2, p3 := q.Points[0], q.Points[1], q.Points[2]

	if _, err := uc.Checkin(ctx, "u2", q.ID, p1.ID, f(p1.Lat), f(p1.Lng), nil, nil); code(t, err) != "NOT_ACTIVE" {
		t.Fatal(err)
	}
	if _, err := uc.ReviewQuest(ctx, q.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", "nope", p1.ID, nil, nil, nil, nil); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, "nope", nil, nil, nil, nil); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p2.ID, f(p2.Lat), f(p2.Lng), s("m.jpg"), nil); code(t, err) != "CHAIN_LOCKED" {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p1.ID, nil, nil, nil, nil); code(t, err) != "GEO_REQUIRED" {
		t.Fatal(err)
	}
	var rj *business.Rejection
	_, err = uc.Checkin(ctx, "u2", q.ID, p1.ID, f(p1.Lat+0.01), f(p1.Lng), nil, nil) // ~1112 m north
	if !errors.As(err, &rj) || rj.Code != "TOO_FAR" || rj.Message != "Ты в 1111 м — нужно ≤ 300 м" {
		t.Fatalf("too far: %v", err)
	}
	r, err := uc.Checkin(ctx, "u2", q.ID, p1.ID, f(p1.Lat), f(p1.Lng), nil, nil)
	if err != nil || r.Checked != 1 || r.Total != 3 || r.Finished || r.XPGained != 15 {
		t.Fatalf("point 1: %+v %v", r, err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p1.ID, f(p1.Lat), f(p1.Lng), nil, nil); code(t, err) != "ALREADY_CHECKED" {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p2.ID, f(p2.Lat), f(p2.Lng), s(" "), nil); code(t, err) != "PHOTO_REQUIRED" {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p2.ID, nil, nil, s("m.jpg"), nil); code(t, err) != "GEO_REQUIRED" {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p2.ID, f(p2.Lat), f(p2.Lng), s("m.jpg"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p3.ID, nil, nil, nil, nil); code(t, err) != "QR_REQUIRED" {
		t.Fatal(err)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p3.ID, nil, nil, nil, s("0000000000000000")); code(t, err) != "QR_INVALID" {
		t.Fatal(err)
	}
	if _, err := uc.ReceiptCodeFor(ctx, "u2", q.ID, p3.ID); !errors.Is(err, business.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := uc.ReceiptCodeFor(ctx, "owner", q.ID, "nope"); !errors.Is(err, usecase.ErrNotFound) {
		t.Fatal(err)
	}
	receipt, err := uc.ReceiptCodeFor(ctx, "owner", q.ID, p3.ID)
	if err != nil || receipt != business.ReceiptCode(p3.ID, "k-test") {
		t.Fatal(receipt, err)
	}
	r, err = uc.Checkin(ctx, "u2", q.ID, p3.ID, nil, nil, nil, &receipt)
	if err != nil || !r.Finished || r.XPGained != 115 || r.PrizeQR == nil || r.Checked != 3 {
		t.Fatalf("finish: %+v %v", r, err)
	}
	if got := biz.XPOf("u2"); got != 3*15+100 {
		t.Fatalf("xp = %d", got)
	}
	if len(acc.Notes) != 1 || acc.Notes[0].Text != "🎉 Квест «Кофейный путь» пройден! Приз и +115 XP у тебя в профиле" {
		t.Fatalf("notes: %+v", acc.Notes)
	}
	if _, err := uc.Checkin(ctx, "u2", q.ID, p1.ID, f(p1.Lat), f(p1.Lng), nil, nil); code(t, err) != "FINISHED" {
		t.Fatal(err)
	}
	seen, _ := uc.Quest(ctx, q.ID, "u2")
	if seen.FinishersCount != 1 || seen.MyRun == nil || !seen.MyRun.Finished || !seen.Points[2].CheckedByMe {
		t.Fatalf("quest view: %+v", seen)
	}
	near, _ := uc.Nearby(ctx, &entity.Bbox{SwLat: 51.0, SwLng: 71.0, NeLat: 51.2, NeLng: 71.5}, "")
	far, _ := uc.Nearby(ctx, &entity.Bbox{SwLat: 43.0, SwLng: 76.0, NeLat: 43.4, NeLng: 77.0}, "")
	if len(near) != 1 || len(far) != 0 {
		t.Fatalf("nearby: %d in box, %d elsewhere", len(near), len(far))
	}
}

func TestModerationQueues(t *testing.T) {
	uc, _, _ := setup()
	a, _ := uc.Apply(ctx, application("u1"))
	approved(t, uc, "u2")
	if list, err := uc.BusinessQueue(ctx, "pending"); err != nil || len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("%+v %v", list, err)
	}
	for _, bad := range []string{"", "nope", "PENDING"} {
		if _, err := uc.BusinessQueue(ctx, bad); code(t, err) != "INVALID_STATUS" {
			t.Fatal(bad)
		}
	}
	if list, err := uc.QuestQueue(ctx, "moderation"); err != nil || len(list) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	if _, err := uc.QuestQueue(ctx, "ended"); code(t, err) != "INVALID_STATUS" {
		t.Fatal("ended is not a moderation status")
	}
}
