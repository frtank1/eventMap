package persistent

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

var (
	_ usecase.GameRepo    = gameRepo{}
	_ usecase.CapsuleRepo = capsuleRepo{}
)

func (r *AccountRepo) Game() usecase.GameRepo        { return gameRepo{r} }
func (r *AccountRepo) Capsules() usecase.CapsuleRepo { return capsuleRepo{r} }

type gameRepo struct{ r *AccountRepo }

func (g gameRepo) XPTotal(ctx context.Context, userID string) (int64, error) {
	return g.r.Q.XPTotal(ctx, userID)
}

func (g gameRepo) XPTotals(ctx context.Context, ids []string) (map[string]int64, error) {
	rows, err := g.r.Q.XPTotals(ctx, ids)
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.UserID] = r.Total
	}
	return out, err
}

func (g gameRepo) TopUsers(ctx context.Context, limit int) ([]entity.UserScore, error) {
	rows, err := g.r.Q.XPTop(ctx, int32(limit))
	out := make([]entity.UserScore, len(rows))
	for i, r := range rows {
		out[i] = entity.UserScore{UserID: r.UserID, Name: r.Name, XP: r.Total}
	}
	return out, err
}

func (g gameRepo) Badges(ctx context.Context, userID string) ([]entity.Badge, error) {
	rows, err := g.r.Q.BadgesOf(ctx, userID)
	out := make([]entity.Badge, len(rows))
	for i, b := range rows {
		out[i] = entity.Badge{Code: b.Code, Title: b.Title, Emoji: b.Emoji}
	}
	return out, err
}

func (g gameRepo) Missions(ctx context.Context, userID string) ([]entity.Mission, error) {
	rows, err := g.r.Q.ActiveMissions(ctx, userID)
	out := make([]entity.Mission, len(rows))
	for i, m := range rows {
		out[i] = entity.Mission{ID: m.ID, Kind: m.Kind, Progress: int(m.Progress), Target: int(m.Target),
			RewardXP: int(m.RewardXp), Multiplier: m.Multiplier}
	}
	return out, err
}

func (g gameRepo) DistrictsTotal(ctx context.Context) (int, error) {
	n, err := g.r.Q.CountDistricts(ctx)
	return int(n), err
}

func (g gameRepo) VisitedDistricts(ctx context.Context, userID string) ([]string, error) {
	ids, err := g.r.Q.VisitedDistrictIDs(ctx, userID)
	if ids == nil {
		ids = []string{}
	}
	return ids, err
}

func (g gameRepo) DistrictLeaderboard(ctx context.Context) ([]entity.DistrictScore, error) {
	rows, err := g.r.Q.DistrictLeaderboard(ctx)
	out := make([]entity.DistrictScore, len(rows))
	for i, d := range rows {
		out[i] = entity.DistrictScore{DistrictID: d.ID, Name: d.Name, Visits: d.Visits}
	}
	return out, err
}

// Time capsules. The Flyway schema keeps opens_at and opened_at as timestamptz; the Kotlin table
// mapping asks for opens_at_ms and opened_at_ms, which do not exist (see README).
type capsuleRepo struct{ r *AccountRepo }

func msOf(t pgtype.Timestamptz) *int64 {
	if !t.Valid {
		return nil
	}
	ms := t.Time.UnixMilli()
	return &ms
}

func capsuleFrom(c dbq.TimeCapsule) entity.TimeCapsule {
	return entity.TimeCapsule{ID: c.ID, OwnerID: c.OwnerID, Lat: c.Lat, Lng: c.Lng, MediaURL: c.MediaUrl, BodyText: c.BodyText,
		RecipientType: c.RecipientType, RecipientID: c.RecipientID, OpensAtMs: msOf(c.OpensAt), Opened: c.OpenedAt.Valid}
}

func (s capsuleRepo) Create(ctx context.Context, c entity.TimeCapsule) (entity.TimeCapsule, error) {
	c.ID = uuid.NewString()
	var opens pgtype.Timestamptz
	if c.OpensAtMs != nil {
		opens = pgtype.Timestamptz{Time: time.UnixMilli(*c.OpensAtMs), Valid: true}
	}
	return c, s.r.Q.InsertCapsule(ctx, dbq.InsertCapsuleParams{ID: c.ID, OwnerID: c.OwnerID, Lat: c.Lat, Lng: c.Lng,
		MediaUrl: c.MediaURL, BodyText: c.BodyText, RecipientType: c.RecipientType, RecipientID: c.RecipientID, OpensAt: opens})
}

func (s capsuleRepo) ByID(ctx context.Context, id string) (*entity.TimeCapsule, error) {
	c, err := s.r.Q.CapsuleByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := capsuleFrom(c)
	return &out, nil
}

func (s capsuleRepo) NearbyFor(ctx context.Context, userID string, bbox *entity.Bbox) ([]entity.TimeCapsule, error) {
	p := dbq.CapsulesForParams{UserID: userID}
	if bbox != nil {
		p.Boxed, p.SwLat, p.SwLng, p.NeLat, p.NeLng = true, bbox.SwLat, bbox.SwLng, bbox.NeLat, bbox.NeLng
	}
	rows, err := s.r.Q.CapsulesFor(ctx, p)
	out := make([]entity.TimeCapsule, len(rows))
	for i, c := range rows {
		out[i] = capsuleFrom(c)
	}
	return out, err
}

func (s capsuleRepo) MarkOpened(ctx context.Context, id, by string) error {
	return s.r.Q.MarkCapsuleOpened(ctx, dbq.MarkCapsuleOpenedParams{ID: id, OpenedBy: &by})
}

var _ usecase.DeviceTokenRepo = deviceTokens{}

func (r *AccountRepo) DeviceTokens() usecase.DeviceTokenRepo { return deviceTokens{r} }

type deviceTokens struct{ r *AccountRepo }

func (d deviceTokens) Register(ctx context.Context, userID, token, platform string) error {
	return d.r.Q.RegisterDeviceToken(ctx, dbq.RegisterDeviceTokenParams{Token: token, UserID: userID, Platform: platform,
		CreatedAtMs: time.Now().UnixMilli()})
}

func (d deviceTokens) TokensFor(ctx context.Context, userID string) ([]string, error) {
	return d.r.Q.DeviceTokensOf(ctx, userID)
}

func (d deviceTokens) Delete(ctx context.Context, token string) error {
	return d.r.Q.DeleteDeviceToken(ctx, token)
}
