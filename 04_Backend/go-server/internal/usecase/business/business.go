// Package business: business accounts of legal entities, pin animations and promo quests.
package business

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

const (
	xpPoint    = 15
	xpFinish   = 100
	geoRadiusM = 300.0
	maxPoints  = 10
)

type UseCase struct {
	Business      usecase.BusinessRepo
	Quests        usecase.QuestRepo
	XP            usecase.XPRepo
	Notifications usecase.NotificationRepo
	// Secret signs the receipt QR codes of purchase points (ADMIN_KEY, as on the Kotlin server).
	Secret string
}

// Rejection is a 422 with a code.
type Rejection struct{ Code, Message string }

func (r *Rejection) Error() string { return r.Code + ": " + r.Message }

func reject(code, msg string) error { return &Rejection{code, msg} }

var (
	ErrNoBusiness = errors.New("no business account")
	ErrForbidden  = errors.New("forbidden")

	bin12    = textx.MustFull(`\d{12}`)
	hexColor = textx.MustFull(`#[0-9A-Fa-f]{6}`)
)

// Apply: one account per user, BIN/IIN of 12 digits; a rejected application may be re-filed.
func (u *UseCase) Apply(ctx context.Context, b entity.Business) (*entity.Business, error) {
	if !textx.Full(bin12, b.BIN) {
		return nil, reject("BAD_BIN", "БИН/ИИН — 12 цифр")
	}
	if textx.IsBlank(b.BrandName) || textx.IsBlank(b.LegalName) {
		return nil, reject("BAD_REQUEST", "Название бренда и юр. название обязательны")
	}
	if textx.IsBlank(b.Category) {
		return nil, reject("BAD_REQUEST", "Категория обязательна — от неё зависит набор анимаций пина")
	}
	cur, err := u.Business.ByUser(ctx, b.UserID)
	if err != nil {
		return nil, err
	}
	if cur != nil {
		switch cur.Status {
		case "approved":
			return nil, reject("ALREADY_APPROVED", "Бизнес уже подтверждён")
		case "pending":
			return nil, reject("ALREADY_EXISTS", "Заявка уже на модерации")
		}
	}
	b.LegalName, b.BrandName = textx.Trim(b.LegalName), textx.Trim(b.BrandName)
	out, err := u.Business.Apply(ctx, b)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (u *UseCase) Mine(ctx context.Context, userID string) (*entity.Business, error) {
	return u.Business.ByUser(ctx, userID)
}

// Animations: only the set of the caller's category.
func (u *UseCase) Animations(ctx context.Context, userID string) (string, []entity.PinAnimation, error) {
	b, err := u.Business.ByUser(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	if b == nil {
		return "", nil, ErrNoBusiness
	}
	list, err := u.Business.Animations(ctx, b.Category)
	return b.Category, list, err
}

func (u *UseCase) UpdatePin(ctx context.Context, userID string, logoURL, pinColor, animationID *string) (*entity.Business, error) {
	b, err := u.Business.ByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrNoBusiness
	}
	if pinColor != nil && !textx.Full(hexColor, *pinColor) {
		return nil, reject("BAD_COLOR", "Цвет — hex вида #RRGGBB")
	}
	if animationID != nil {
		a, err := u.Business.Animation(ctx, *animationID)
		if err != nil {
			return nil, err
		}
		if a == nil {
			return nil, reject("ANIMATION_NOT_FOUND", "Анимация не найдена")
		}
		if a.Category != b.Category {
			return nil, reject("WRONG_CATEGORY", "Анимация из набора «"+a.Category+"» — твоя категория «"+b.Category+"»")
		}
	}
	out, err := u.Business.UpdatePin(ctx, userID, logoURL, pinColor, animationID)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, ErrNoBusiness
	}
	return out, nil
}

func (u *UseCase) Review(ctx context.Context, id string, approved bool, reason *string) (*entity.Business, error) {
	return u.Business.Review(ctx, id, approved, reason)
}

// BusinessQueue and QuestQueue are the admin console's moderation lists. An unknown status is a
// rejection with code INVALID_STATUS (a 400, as in Kotlin).
func (u *UseCase) BusinessQueue(ctx context.Context, status string) ([]entity.Business, error) {
	if status != "pending" && status != "approved" && status != "rejected" {
		return nil, reject("INVALID_STATUS", "Неизвестный статус организации")
	}
	return u.Business.ListByStatus(ctx, status)
}

func (u *UseCase) QuestQueue(ctx context.Context, status string) ([]entity.Quest, error) {
	if status != "moderation" && status != "active" && status != "rejected" {
		return nil, reject("INVALID_STATUS", "Неизвестный статус квеста")
	}
	return u.Quests.ListByStatus(ctx, status)
}

func (u *UseCase) AddAnimation(ctx context.Context, category, name, lottieKey string) (entity.PinAnimation, error) {
	return u.Business.AddAnimation(ctx, category, name, lottieKey)
}

// ReceiptCode is the code printed on a purchase point's receipt: HMAC-SHA256(pointID), 16 hex.
func ReceiptCode(pointID, secret string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(pointID))
	return hex.EncodeToString(m.Sum(nil))[:16]
}

// CreateQuest: approved businesses only, 1..10 points with geo | photo | purchase; goes to moderation.
func (u *UseCase) CreateQuest(ctx context.Context, userID string, q entity.Quest) (*entity.Quest, error) {
	b, err := u.Business.ByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, reject("NO_BUSINESS", "Квесты создаёт бизнес-аккаунт — подай заявку")
	}
	if b.Status != "approved" {
		return nil, reject("NOT_APPROVED", "Бизнес-аккаунт ещё на модерации")
	}
	if textx.IsBlank(q.Title) {
		return nil, reject("BAD_REQUEST", "Название обязательно")
	}
	if textx.IsBlank(q.PrizeTitle) {
		return nil, reject("BAD_REQUEST", "Награда обязательна")
	}
	if len(q.Points) < 1 || len(q.Points) > maxPoints {
		return nil, reject("BAD_POINTS", "Точек должно быть от 1 до 10")
	}
	for _, p := range q.Points {
		if p.Condition != "geo" && p.Condition != "photo" && p.Condition != "purchase" {
			return nil, reject("BAD_CONDITION", "condition: geo | photo | purchase")
		}
	}
	q.BusinessID, q.Title, q.PrizeTitle = b.ID, textx.Trim(q.Title), textx.Trim(q.PrizeTitle)
	out, err := u.Quests.Create(ctx, q)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (u *UseCase) Nearby(ctx context.Context, bbox *entity.Bbox, viewerID string) ([]entity.Quest, error) {
	return u.Quests.Nearby(ctx, bbox, viewerID)
}

func (u *UseCase) Quest(ctx context.Context, id, viewerID string) (*entity.Quest, error) {
	return u.Quests.ByID(ctx, id, viewerID)
}

// CheckinResult is what the client shows after a point.
type CheckinResult struct {
	Checked, Total int
	Finished       bool
	PrizeQR        *string
	XPGained       int
}

// Checkin: the point's condition is checked, chains open in order; +15 XP a point, +100 at the finish.
func (u *UseCase) Checkin(ctx context.Context, userID, questID, pointID string, lat, lng *float64, mediaURL, qrPayload *string) (*CheckinResult, error) {
	q, err := u.Quests.ByID(ctx, questID, userID)
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, usecase.ErrNotFound
	}
	if q.Status != "active" {
		return nil, reject("NOT_ACTIVE", "Квест не активен")
	}
	var point *entity.QuestPoint
	for i := range q.Points {
		if q.Points[i].ID == pointID {
			point = &q.Points[i]
		}
	}
	if point == nil {
		return nil, usecase.ErrNotFound
	}
	run := q.MyRun
	if run == nil {
		r, err := u.Quests.Join(ctx, questID, userID)
		if err != nil {
			return nil, err
		}
		run = &r
	}
	if run.Finished {
		return nil, reject("FINISHED", "Квест уже пройден")
	}
	if run.Checked[point.ID] {
		return nil, reject("ALREADY_CHECKED", "Точка уже отмечена")
	}
	if q.OrderedChain {
		for _, p := range q.Points {
			if p.Ord < point.Ord && !run.Checked[p.ID] {
				return nil, reject("CHAIN_LOCKED", "Сначала пройди предыдущие точки — квест по цепочке")
			}
		}
	}
	switch point.Condition {
	case "geo":
		if lat == nil || lng == nil {
			return nil, reject("GEO_REQUIRED", "Нужна геолокация")
		}
		if d := entity.HaversineMeters(point.Lat, point.Lng, *lat, *lng); d > geoRadiusM {
			return nil, reject("TOO_FAR", fmt.Sprintf("Ты в %d м — нужно ≤ %d м", int64(d), int64(geoRadiusM)))
		}
	case "photo":
		if mediaURL == nil || textx.IsBlank(*mediaURL) {
			return nil, reject("PHOTO_REQUIRED", "Нужно фото на месте")
		}
		if lat == nil || lng == nil {
			return nil, reject("GEO_REQUIRED", "Фото-чекин требует геолокацию")
		}
		if d := entity.HaversineMeters(point.Lat, point.Lng, *lat, *lng); d > geoRadiusM {
			return nil, reject("TOO_FAR", fmt.Sprintf("Ты в %d м — фото принимается только на месте", int64(d)))
		}
	case "purchase":
		if qrPayload == nil || textx.IsBlank(*qrPayload) {
			return nil, reject("QR_REQUIRED", "Сканируй QR на чеке")
		}
		if *qrPayload != ReceiptCode(point.ID, u.Secret) {
			return nil, reject("QR_INVALID", "QR не распознан — проверь чек этой точки")
		}
	}
	updated, fresh, err := u.Quests.Checkin(ctx, run.ID, point.ID, point.Condition, mediaURL)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return nil, reject("ALREADY_CHECKED", "Точка уже отмечена")
	}
	gained := xpPoint
	if err := u.XP.Add(ctx, userID, "quest_point", &point.ID, xpPoint); err != nil {
		return nil, err
	}
	if updated.Finished {
		if err := u.XP.Add(ctx, userID, "quest_finish", &questID, xpFinish); err != nil {
			return nil, err
		}
		gained += xpFinish
		_ = u.Notifications.Add(ctx, userID, "info", fmt.Sprintf("🎉 Квест «%s» пройден! Приз и +%d XP у тебя в профиле", q.Title, gained))
	}
	return &CheckinResult{Checked: len(updated.Checked), Total: len(q.Points), Finished: updated.Finished,
		PrizeQR: updated.PrizeQR, XPGained: gained}, nil
}

// ReceiptCodeFor: the quest owner prints it.
func (u *UseCase) ReceiptCodeFor(ctx context.Context, userID, questID, pointID string) (string, error) {
	q, err := u.Quests.ByID(ctx, questID, "")
	if err != nil {
		return "", err
	}
	if q == nil {
		return "", usecase.ErrNotFound
	}
	b, err := u.Business.ByUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if b == nil || q.BusinessID != b.ID {
		return "", ErrForbidden
	}
	for _, p := range q.Points {
		if p.ID == pointID {
			return ReceiptCode(pointID, u.Secret), nil
		}
	}
	return "", usecase.ErrNotFound
}

func (u *UseCase) ReviewQuest(ctx context.Context, id string, approved bool) (*entity.Quest, error) {
	return u.Quests.Review(ctx, id, approved)
}
