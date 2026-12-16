package usecasetest

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

type friendship struct{ A, B, Status, By string }

// Friends is the in-memory store of friendships, shared locations and invitations.
type Friends struct {
	mu          sync.Mutex
	seq         int
	accounts    *Accounts
	Pairs       []*friendship
	Locs        map[string]entity.FriendLocation
	Invitations []*entity.Invitation
	Now         func() time.Time
}

func NewFriends(a *Accounts) *Friends {
	return &Friends{accounts: a, Locs: map[string]entity.FriendLocation{}, Now: time.Now}
}

type (
	friendsView     struct{ *Friends }
	invitationsView struct{ *Friends }
)

func (f *Friends) FriendRepo() usecase.FriendRepo         { return friendsView{f} }
func (f *Friends) InvitationRepo() usecase.InvitationRepo { return invitationsView{f} }

func (f *Friends) find(x, y string) *friendship {
	a, b := entity.FriendPair(x, y)
	for _, p := range f.Pairs {
		if p.A == a && p.B == b {
			return p
		}
	}
	return nil
}

func (f *Friends) name(id string) (string, bool) {
	u, _ := f.accounts.ByID(context.Background(), id)
	if u == nil {
		return "", false
	}
	return u.Name, true
}

func (v friendsView) Request(_ context.Context, from, to string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.name(to); !ok {
		return false, usecase.ErrNotFound
	}
	if v.find(from, to) != nil {
		return false, nil
	}
	a, b := entity.FriendPair(from, to)
	v.Pairs = append(v.Pairs, &friendship{a, b, "pending", from})
	return true, nil
}

func (v friendsView) Respond(_ context.Context, userID, other string, accept bool) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.find(userID, other)
	if p == nil || p.Status != "pending" || p.By == userID {
		return false, nil
	}
	if accept {
		p.Status = "accepted"
		return true, nil
	}
	for i, q := range v.Pairs {
		if q == p {
			v.Pairs = append(v.Pairs[:i], v.Pairs[i+1:]...)
		}
	}
	return true, nil
}

func (v friendsView) ListFor(_ context.Context, userID string) ([]entity.Friend, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.list(userID), nil
}

func (f *Friends) list(userID string) []entity.Friend {
	out := []entity.Friend{}
	for _, p := range f.Pairs {
		if p.A != userID && p.B != userID {
			continue
		}
		other := p.A
		if p.A == userID {
			other = p.B
		}
		status := "pending_in"
		switch {
		case p.Status == "accepted":
			status = "accepted"
		case p.By == userID:
			status = "pending_out"
		}
		name, _ := f.name(other)
		out = append(out, entity.Friend{UserID: other, Name: name, Status: status})
	}
	return out
}

func (v friendsView) AreFriends(_ context.Context, x, y string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.find(x, y)
	return p != nil && p.Status == "accepted", nil
}

func (v friendsView) Share(_ context.Context, userID string, lat, lng float64) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	name, _ := v.name(userID)
	v.Locs[userID] = entity.FriendLocation{UserID: userID, Name: name, Lat: lat, Lng: lng, UpdatedAtMs: v.Now().UnixMilli()}
	return nil
}

func (v friendsView) Stop(_ context.Context, userID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.Locs, userID)
	return nil
}

func (v friendsView) Locations(_ context.Context, userID string, maxAgeMs int64) ([]entity.FriendLocation, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.FriendLocation{}
	for _, fr := range v.list(userID) {
		if l, ok := v.Locs[fr.UserID]; ok && fr.Status == "accepted" && l.UpdatedAtMs >= v.Now().UnixMilli()-maxAgeMs {
			out = append(out, l)
		}
	}
	return out, nil
}

func (v invitationsView) Create(_ context.Context, eventID, templateID string, guests []string, token *string) (entity.Invitation, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.seq++
	inv := &entity.Invitation{ID: "inv" + strconv.Itoa(v.seq), EventID: eventID, TemplateID: templateID, LinkToken: token}
	seen := map[string]bool{}
	for _, g := range guests {
		if seen[g] {
			continue
		}
		seen[g] = true
		name, ok := v.name(g)
		if !ok {
			return entity.Invitation{}, usecase.ErrNotFound
		}
		v.seq++
		id := g
		inv.Guests = append(inv.Guests, entity.InvitationGuest{ID: "g" + strconv.Itoa(v.seq), UserID: &id, Name: name})
	}
	v.Invitations = append(v.Invitations, inv)
	return v.copyOf(inv), nil
}

func (f *Friends) copyOf(inv *entity.Invitation) entity.Invitation {
	c := *inv
	c.Guests = append([]entity.InvitationGuest(nil), inv.Guests...)
	return c
}

func (v invitationsView) by(match func(*entity.Invitation) bool) *entity.Invitation {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, inv := range v.Invitations {
		if match(inv) {
			c := v.copyOf(inv)
			return &c
		}
	}
	return nil
}

func (v invitationsView) ByID(_ context.Context, id string) (*entity.Invitation, error) {
	return v.by(func(i *entity.Invitation) bool { return i.ID == id }), nil
}

func (v invitationsView) ByEvent(_ context.Context, eventID string) (*entity.Invitation, error) {
	return v.by(func(i *entity.Invitation) bool { return i.EventID == eventID }), nil
}

func (v invitationsView) ByLinkToken(_ context.Context, token string) (*entity.Invitation, error) {
	return v.by(func(i *entity.Invitation) bool { return i.LinkToken != nil && *i.LinkToken == token }), nil
}

func (v invitationsView) RSVPByUser(_ context.Context, invitationID, userID, answer string, plusOne int) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, inv := range v.Invitations {
		if inv.ID != invitationID {
			continue
		}
		for i := range inv.Guests {
			if g := &inv.Guests[i]; g.UserID != nil && *g.UserID == userID {
				a := answer
				g.RSVP, g.PlusOne = &a, plusOne
				return true, nil
			}
		}
	}
	return false, nil
}

func (v invitationsView) RSVPByLink(_ context.Context, invitationID, guestName, answer string, plusOne int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, inv := range v.Invitations {
		if inv.ID == invitationID {
			v.seq++
			a := answer
			inv.Guests = append(inv.Guests, entity.InvitationGuest{ID: "g" + strconv.Itoa(v.seq), Name: guestName, RSVP: &a, PlusOne: plusOne})
		}
	}
	return nil
}
