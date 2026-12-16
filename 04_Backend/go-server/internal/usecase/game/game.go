// Package game: the player profile, missions, the fog of war, leaderboards and time capsules.
package game

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

const (
	openRadiusM = 100.0
	yearMs      = 365 * 24 * 60 * 60 * 1000
	topUsers    = 50
)

type UseCase struct {
	Game     usecase.GameRepo
	Capsules usecase.CapsuleRepo
	Friends  usecase.FriendRepo
	Users    usecase.UserRepo
	Now      func() time.Time
}

// Rejection is a 422 with a code.
type Rejection struct{ Code, Message string }

func (r *Rejection) Error() string { return r.Code + ": " + r.Message }

func reject(code, msg string) error { return &Rejection{code, msg} }

func (u *UseCase) Profile(ctx context.Context, userID string) (entity.GameProfile, error) {
	xp, err := u.Game.XPTotal(ctx, userID)
	if err != nil {
		return entity.GameProfile{}, err
	}
	p := entity.GameProfile{XP: xp}
	p.Level, p.LevelTitle, p.NextLevelXP = entity.LevelFor(xp)
	if p.Badges, err = u.Game.Badges(ctx, userID); err != nil {
		return p, err
	}
	visited, err := u.Game.VisitedDistricts(ctx, userID)
	if err != nil {
		return p, err
	}
	p.DistrictsVisited = len(visited)
	p.DistrictsTotal, err = u.Game.DistrictsTotal(ctx)
	return p, err
}

func (u *UseCase) Missions(ctx context.Context, userID string) ([]entity.Mission, error) {
	return u.Game.Missions(ctx, userID)
}

// Fog: the districts the player has opened.
func (u *UseCase) Fog(ctx context.Context, userID string) ([]string, error) {
	return u.Game.VisitedDistricts(ctx, userID)
}

func (u *UseCase) DistrictLeaderboard(ctx context.Context) ([]entity.DistrictScore, error) {
	return u.Game.DistrictLeaderboard(ctx)
}

// UserLeaderboard: scope=friends — accepted friends and me, by XP; anything else — the global top 50.
func (u *UseCase) UserLeaderboard(ctx context.Context, userID, scope string) ([]entity.UserScore, error) {
	var rows []entity.UserScore
	if scope == "friends" {
		list, err := u.Friends.ListFor(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			if f.Status == "accepted" {
				rows = append(rows, entity.UserScore{UserID: f.UserID, Name: f.Name})
			}
		}
		myName := "Я"
		if me, err := u.Users.ByID(ctx, userID); err != nil {
			return nil, err
		} else if me != nil {
			myName = me.Name
		}
		rows = append(rows, entity.UserScore{UserID: userID, Name: myName})
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.UserID
		}
		totals, err := u.Game.XPTotals(ctx, ids)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			rows[i].XP = totals[rows[i].UserID]
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].XP > rows[j].XP })
	} else {
		var err error
		if rows, err = u.Game.TopUsers(ctx, topUsers); err != nil {
			return nil, err
		}
	}
	for i := range rows {
		rows[i].Level, _, _ = entity.LevelFor(rows[i].XP)
		rows[i].IsMe = rows[i].UserID == userID
	}
	return rows, nil
}

// CreateCapsule: for a friend (opens any time on the spot), for myself in a year, or for everyone.
func (u *UseCase) CreateCapsule(ctx context.Context, c entity.TimeCapsule) (entity.TimeCapsule, error) {
	if (c.MediaURL == nil || textx.IsBlank(*c.MediaURL)) && (c.BodyText == nil || textx.IsBlank(*c.BodyText)) {
		return c, reject("EMPTY", "Капсула пуста — добавь фото или послание")
	}
	switch c.RecipientType {
	case "user":
		if c.RecipientID == nil || textx.IsBlank(*c.RecipientID) {
			return c, reject("RECIPIENT_REQUIRED", "Укажи друга")
		}
		ok, err := u.Friends.AreFriends(ctx, c.OwnerID, *c.RecipientID)
		if err != nil {
			return c, err
		}
		if !ok {
			return c, reject("NOT_FRIEND", "Капсулу можно оставить только другу")
		}
		c.OpensAtMs = nil
	case "self_1y":
		at := u.Now().UnixMilli() + yearMs
		owner := c.OwnerID
		c.OpensAtMs, c.RecipientID = &at, &owner
	case "public":
		c.OpensAtMs, c.RecipientID = nil, nil
	default:
		return c, reject("BAD_RECIPIENT", "recipientType: user | self_1y | public")
	}
	return u.Capsules.Create(ctx, c)
}

// NearbyCapsules: mine, addressed to me and public ones; others' content stays hidden until opened.
func (u *UseCase) NearbyCapsules(ctx context.Context, userID string, bbox *entity.Bbox) ([]entity.TimeCapsule, error) {
	list, err := u.Capsules.NearbyFor(ctx, userID, bbox)
	for i := range list {
		if list[i].OwnerID != userID {
			list[i].MediaURL, list[i].BodyText = nil, nil
		}
	}
	return list, err
}

// OpenCapsule: by its addressee, on the spot (100 m), not before its time.
func (u *UseCase) OpenCapsule(ctx context.Context, userID, id string, lat, lng *float64) (*entity.TimeCapsule, error) {
	c, err := u.Capsules.ByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, usecase.ErrNotFound
	}
	allowed := false
	switch c.RecipientType {
	case "user":
		allowed = c.RecipientID != nil && *c.RecipientID == userID
	case "self_1y":
		allowed = c.OwnerID == userID
	case "public":
		allowed = true
	}
	if !allowed {
		return nil, reject("FORBIDDEN", "Эта капсула не для тебя")
	}
	if c.OpensAtMs != nil && u.Now().UnixMilli() < *c.OpensAtMs {
		return nil, reject("TOO_EARLY", "Капсула ещё закрыта — откроется позже")
	}
	if lat == nil || lng == nil {
		return nil, reject("GEO_REQUIRED", "Капсула открывается только на месте")
	}
	if d := entity.HaversineMeters(c.Lat, c.Lng, *lat, *lng); d > openRadiusM {
		return nil, reject("TOO_FAR", fmt.Sprintf("Ты в %d м — подойди ближе (≤ %d м)", int64(d), int64(openRadiusM)))
	}
	if !c.Opened {
		if err := u.Capsules.MarkOpened(ctx, id, userID); err != nil {
			return nil, err
		}
	}
	c.Opened = true
	return c, nil
}
