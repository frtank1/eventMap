package usecasetest

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// Biz is the in-memory store of business accounts, pin animations, quests and XP.
type Biz struct {
	mu       sync.Mutex
	seq      int
	ByUserID map[string]*entity.Business
	Anims    map[string]entity.PinAnimation
	Quests   map[string]*entity.Quest
	Runs     map[string]*entity.QuestRun // quest|user
	XP       []struct {
		User, Source string
		Amount       int
	}
}

func NewBiz() *Biz {
	return &Biz{ByUserID: map[string]*entity.Business{}, Anims: map[string]entity.PinAnimation{},
		Quests: map[string]*entity.Quest{}, Runs: map[string]*entity.QuestRun{}}
}

func (b *Biz) id(p string) string {
	b.seq++
	return p + strconv.Itoa(b.seq)
}

// XPOf sums a user's XP.
func (b *Biz) XPOf(user string) int {
	n := 0
	for _, x := range b.XP {
		if x.User == user {
			n += x.Amount
		}
	}
	return n
}

type (
	bizAccView struct{ *Biz }
	questView  struct{ *Biz }
	xpView     struct{ *Biz }
)

func (b *Biz) BusinessRepo() usecase.BusinessRepo { return bizAccView{b} }
func (b *Biz) QuestRepo() usecase.QuestRepo       { return questView{b} }
func (b *Biz) XPRepo() usecase.XPRepo             { return xpView{b} }

func cp(b *entity.Business) *entity.Business {
	if b == nil {
		return nil
	}
	c := *b
	return &c
}

func (v bizAccView) ByUser(_ context.Context, userID string) (*entity.Business, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return cp(v.ByUserID[userID]), nil
}

func (v bizAccView) Apply(_ context.Context, b entity.Business) (entity.Business, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := entity.NewBusiness()
	out.ID, out.UserID, out.BIN, out.LegalName, out.BrandName, out.Category, out.Phone, out.Social, out.Documents =
		v.id("b"), b.UserID, b.BIN, b.LegalName, b.BrandName, b.Category, b.Phone, b.Social, b.Documents
	if cur := v.ByUserID[b.UserID]; cur != nil {
		out.ID = cur.ID
	}
	v.ByUserID[b.UserID] = cp(&out)
	return out, nil
}

func (v bizAccView) Review(_ context.Context, id string, approved bool, reason *string) (*entity.Business, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, b := range v.ByUserID {
		if b.ID == id {
			b.Status, b.RejectReason = "rejected", reason
			if approved {
				b.Status, b.RejectReason = "approved", nil
			}
			return cp(b), nil
		}
	}
	return nil, nil
}

func (v bizAccView) UpdatePin(_ context.Context, userID string, logoURL, pinColor, animationID *string) (*entity.Business, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	b := v.ByUserID[userID]
	if b == nil {
		return nil, nil
	}
	if logoURL != nil {
		b.LogoURL = logoURL
	}
	if pinColor != nil {
		b.PinColor = *pinColor
	}
	if animationID != nil {
		b.AnimationID = animationID
	}
	return cp(b), nil
}

func (v bizAccView) Animations(_ context.Context, category string) ([]entity.PinAnimation, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.PinAnimation{}
	for _, a := range v.Anims {
		if a.Category == category {
			out = append(out, a)
		}
	}
	return out, nil
}

func (v bizAccView) Animation(_ context.Context, id string) (*entity.PinAnimation, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if a, ok := v.Anims[id]; ok {
		return &a, nil
	}
	return nil, nil
}

func (v bizAccView) AddAnimation(_ context.Context, category, name, lottieKey string) (entity.PinAnimation, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	a := entity.PinAnimation{ID: v.id("a"), Category: category, Name: name, LottieKey: lottieKey}
	v.Anims[a.ID] = a
	return a, nil
}

func (v questView) Create(_ context.Context, q entity.Quest) (entity.Quest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	q.ID, q.Status = v.id("q"), "moderation"
	for _, b := range v.ByUserID {
		if b.ID == q.BusinessID {
			q.BusinessBrand = b.BrandName
		}
	}
	for i := range q.Points {
		q.Points[i].ID, q.Points[i].Ord = v.id("p"), i+1
	}
	v.Quests[q.ID] = &q
	return v.view(q.ID, ""), nil
}

// view copies a quest with the viewer's run; the lock is held.
func (v questView) view(id, viewer string) entity.Quest {
	q := *v.Quests[id]
	q.Points = append([]entity.QuestPoint(nil), q.Points...)
	q.FinishersCount = 0
	for k, r := range v.Runs {
		if strings.HasPrefix(k, id+"|") && r.Finished {
			q.FinishersCount++
		}
	}
	if r := v.Runs[id+"|"+viewer]; viewer != "" && r != nil {
		c := *r
		c.Checked = map[string]bool{}
		for p := range r.Checked {
			c.Checked[p] = true
		}
		q.MyRun = &c
		for i := range q.Points {
			q.Points[i].CheckedByMe = c.Checked[q.Points[i].ID]
		}
	}
	return q
}

func (v questView) Nearby(_ context.Context, bbox *entity.Bbox, viewerID string) ([]entity.Quest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Quest{}
	for id, q := range v.Quests {
		if q.Status != "active" {
			continue
		}
		in := bbox == nil
		for _, p := range q.Points {
			if bbox != nil && p.Lat >= bbox.SwLat && p.Lat <= bbox.NeLat && p.Lng >= bbox.SwLng && p.Lng <= bbox.NeLng {
				in = true
			}
		}
		if in {
			out = append(out, v.view(id, viewerID))
		}
	}
	return out, nil
}

func (v questView) ByID(_ context.Context, id, viewerID string) (*entity.Quest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.Quests[id] == nil {
		return nil, nil
	}
	q := v.view(id, viewerID)
	return &q, nil
}

func (v questView) Join(_ context.Context, questID, userID string) (entity.QuestRun, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := questID + "|" + userID
	if v.Runs[k] == nil {
		v.Runs[k] = &entity.QuestRun{ID: k, QuestID: questID, UserID: userID, Checked: map[string]bool{}}
	}
	return *v.Runs[k], nil
}

func (v questView) Checkin(_ context.Context, runID, pointID, _ string, _ *string) (entity.QuestRun, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := v.Runs[runID]
	fresh := !r.Checked[pointID]
	r.Checked[pointID] = true
	if len(r.Checked) >= len(v.Quests[r.QuestID].Points) && !r.Finished {
		prize := "prize-" + runID
		r.Finished, r.PrizeQR = true, &prize
	}
	return *r, fresh, nil
}

func (v questView) Review(_ context.Context, id string, approved bool) (*entity.Quest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	q := v.Quests[id]
	if q == nil {
		return nil, nil
	}
	q.Status = "rejected"
	if approved {
		q.Status = "active"
	}
	out := v.view(id, "")
	return &out, nil
}

func (v xpView) Add(_ context.Context, userID, source string, _ *string, amount int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.XP = append(v.XP, struct {
		User, Source string
		Amount       int
	}{userID, source, amount})
	return nil
}

func (v bizAccView) ListByStatus(_ context.Context, status string) ([]entity.Business, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Business{}
	for _, b := range v.ByUserID {
		if b.Status == status {
			out = append(out, *b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (v questView) ListByStatus(_ context.Context, status string) ([]entity.Quest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Quest{}
	for _, q := range v.Quests {
		if q.Status == status {
			out = append(out, *q)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
