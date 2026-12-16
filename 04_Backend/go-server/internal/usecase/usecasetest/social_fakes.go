package usecasetest

import (
	"context"
	"strconv"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// Social is the in-memory store of comments, likes, reminders and tickets.
type Social struct {
	*Accounts
	Comments  []entity.Comment
	Likes     map[string]bool   // comment|user
	Reminders map[string]string // user|event → source
	Tickets   []entity.Ticket
	Orders    []entity.TicketOrder
	seq       int
}

func NewSocial(a *Accounts) *Social {
	return &Social{Accounts: a, Likes: map[string]bool{}, Reminders: map[string]string{}}
}

func (s *Social) id(p string) string {
	s.seq++
	return p + strconv.Itoa(s.seq)
}

type (
	commentsView  struct{ *Social }
	remindersView struct{ *Social }
	ticketsView   struct{ *Social }
)

func (s *Social) CommentRepo() usecase.CommentRepo   { return commentsView{s} }
func (s *Social) ReminderRepo() usecase.ReminderRepo { return remindersView{s} }
func (s *Social) TicketRepo() usecase.TicketRepo     { return ticketsView{s} }

func (v commentsView) ByEvent(_ context.Context, eventID, viewer string) ([]entity.Comment, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Comment{}
	for i := len(v.Comments) - 1; i >= 0; i-- {
		c := v.Comments[i]
		if c.EventID == eventID {
			c.LikedByMe = viewer != "" && v.Likes[c.ID+"|"+viewer]
			out = append(out, c)
		}
	}
	return out, nil
}

func (v commentsView) Add(_ context.Context, eventID, authorID, body string, parentID *string) (entity.Comment, error) {
	if !v.EventExists(eventID) {
		return entity.Comment{}, usecase.ErrNotFound
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if parentID != nil {
		found := false
		for _, c := range v.Comments {
			found = found || c.ID == *parentID
		}
		if !found {
			return entity.Comment{}, usecase.ErrNotFound
		}
	}
	c := entity.Comment{ID: v.id("c"), EventID: eventID, AuthorID: authorID, AuthorName: v.Users[authorID].Name, ParentID: parentID,
		Body: body, CreatedAtMs: v.Now().UnixMilli()}
	v.Comments = append(v.Comments, c)
	return c, nil
}

func (v commentsView) ToggleLike(_ context.Context, commentID, userID string) (*int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i := range v.Comments {
		if v.Comments[i].ID != commentID {
			continue
		}
		k := commentID + "|" + userID
		if v.Likes[k] {
			delete(v.Likes, k)
			v.Comments[i].LikeCount--
		} else {
			v.Likes[k] = true
			v.Comments[i].LikeCount++
		}
		n := max(v.Comments[i].LikeCount, 0)
		return &n, nil
	}
	return nil, nil
}

func (v remindersView) Toggle(_ context.Context, userID, eventID, source string) (bool, error) {
	if !v.EventExists(eventID) {
		return false, usecase.ErrNotFound
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	k := userID + "|" + eventID
	if _, on := v.Reminders[k]; on {
		delete(v.Reminders, k)
		return false, nil
	}
	v.Reminders[k] = source
	return true, nil
}

func (v remindersView) IsSet(_ context.Context, userID, eventID string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, on := v.Reminders[userID+"|"+eventID]
	return on, nil
}

func (v ticketsView) CreatePaidOrder(_ context.Context, eventID, buyerID string, guests []*string, amount int, currency, provider string) (entity.TicketOrder, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	o := entity.TicketOrder{ID: v.id("o"), EventID: eventID, BuyerID: buyerID, Qty: len(guests) + 1, Amount: amount,
		Currency: currency, Provider: provider, State: "paid"}
	for _, owner := range append([]*string{&buyerID}, guests...) {
		t := entity.Ticket{ID: v.id("t"), OrderID: o.ID, EventID: eventID, OwnerUserID: owner, QRSecret: v.id("qr"), Status: "active"}
		o.Tickets = append(o.Tickets, t)
		v.Tickets = append(v.Tickets, t)
	}
	v.Orders = append(v.Orders, o)
	return o, nil
}

func (v ticketsView) Mine(_ context.Context, userID string) ([]entity.Ticket, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Ticket{}
	for _, t := range v.Tickets {
		if t.OwnerUserID != nil && *t.OwnerUserID == userID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (v ticketsView) ByID(_ context.Context, id string) (*entity.Ticket, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, t := range v.Tickets {
		if t.ID == id {
			return &t, nil
		}
	}
	return nil, nil
}

func (v ticketsView) Checkin(_ context.Context, id, qr string) (*entity.Ticket, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i, t := range v.Tickets {
		if t.ID == id && t.QRSecret == qr && t.Status == "active" {
			v.Tickets[i].Status = "used"
			t.Status = "used"
			return &t, nil
		}
	}
	return nil, nil
}
