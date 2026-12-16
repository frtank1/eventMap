package usecasetest

import (
	"context"
	"sort"
	"strconv"
	"sync"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// Game is the in-memory store of XP, badges, missions, district visits and capsules.
type Game struct {
	mu        sync.Mutex
	seq       int
	accounts  *Accounts
	XP        map[string]int64
	BadgesOf  map[string][]entity.Badge
	MissionOf map[string][]entity.Mission
	Districts map[string]string          // id → name
	Visits    map[string]map[string]bool // user → districts
	Capsules  map[string]*entity.TimeCapsule
	OpenedBy  map[string]string
}

func NewGame(a *Accounts) *Game {
	return &Game{accounts: a, XP: map[string]int64{}, BadgesOf: map[string][]entity.Badge{},
		MissionOf: map[string][]entity.Mission{}, Districts: map[string]string{}, Visits: map[string]map[string]bool{},
		Capsules: map[string]*entity.TimeCapsule{}, OpenedBy: map[string]string{}}
}

type (
	gameView    struct{ *Game }
	capsuleView struct{ *Game }
)

func (g *Game) GameRepo() usecase.GameRepo       { return gameView{g} }
func (g *Game) CapsuleRepo() usecase.CapsuleRepo { return capsuleView{g} }

// Visit marks a district as opened by a user.
func (g *Game) Visit(user, district string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.Visits[user] == nil {
		g.Visits[user] = map[string]bool{}
	}
	g.Visits[user][district] = true
}

func (v gameView) XPTotal(_ context.Context, id string) (int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.XP[id], nil
}

func (v gameView) XPTotals(_ context.Context, ids []string) (map[string]int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := map[string]int64{}
	for _, id := range ids {
		if x, ok := v.XP[id]; ok {
			out[id] = x
		}
	}
	return out, nil
}

func (v gameView) TopUsers(ctx context.Context, limit int) ([]entity.UserScore, error) {
	v.mu.Lock()
	var out []entity.UserScore
	for id, x := range v.XP {
		out = append(out, entity.UserScore{UserID: id, XP: x})
	}
	v.mu.Unlock()
	for i := range out {
		if u, _ := v.accounts.ByID(ctx, out[i].UserID); u != nil {
			out[i].Name = u.Name
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].XP != out[j].XP {
			return out[i].XP > out[j].XP
		}
		return out[i].UserID < out[j].UserID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (v gameView) Badges(_ context.Context, id string) ([]entity.Badge, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]entity.Badge{}, v.BadgesOf[id]...), nil
}

func (v gameView) Missions(_ context.Context, id string) ([]entity.Mission, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]entity.Mission{}, v.MissionOf[id]...), nil
}

func (v gameView) DistrictsTotal(context.Context) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.Districts), nil
}

func (v gameView) VisitedDistricts(_ context.Context, id string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []string{}
	for d := range v.Visits[id] {
		out = append(out, d)
	}
	sort.Strings(out)
	return out, nil
}

func (v gameView) DistrictLeaderboard(context.Context) ([]entity.DistrictScore, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	count := map[string]int64{}
	for _, ds := range v.Visits {
		for d := range ds {
			count[d]++
		}
	}
	out := []entity.DistrictScore{}
	for d, n := range count {
		out = append(out, entity.DistrictScore{DistrictID: d, Name: v.Districts[d], Visits: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Visits != out[j].Visits {
			return out[i].Visits > out[j].Visits
		}
		return out[i].DistrictID < out[j].DistrictID
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}

func (v capsuleView) Create(_ context.Context, c entity.TimeCapsule) (entity.TimeCapsule, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.seq++
	c.ID = "c" + strconv.Itoa(v.seq)
	cp := c
	v.Capsules[c.ID] = &cp
	return c, nil
}

func (v capsuleView) ByID(_ context.Context, id string) (*entity.TimeCapsule, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if c, ok := v.Capsules[id]; ok {
		cp := *c
		return &cp, nil
	}
	return nil, nil
}

func (v capsuleView) NearbyFor(_ context.Context, userID string, b *entity.Bbox) ([]entity.TimeCapsule, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.TimeCapsule{}
	for _, c := range v.Capsules {
		mine := c.OwnerID == userID || (c.RecipientID != nil && *c.RecipientID == userID) || c.RecipientType == "public"
		in := b == nil || (c.Lat >= b.SwLat && c.Lat <= b.NeLat && c.Lng >= b.SwLng && c.Lng <= b.NeLng)
		if mine && in {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (v capsuleView) MarkOpened(_ context.Context, id, by string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if c, ok := v.Capsules[id]; ok && !c.Opened {
		c.Opened = true
		v.OpenedBy[id] = by
	}
	return nil
}
