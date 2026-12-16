package persistent

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

var (
	_ usecase.CommentRepo  = comments{}
	_ usecase.ReminderRepo = reminders{}
	_ usecase.TicketRepo   = tickets{}
)

func (r *AccountRepo) Comments() usecase.CommentRepo   { return comments{r} }
func (r *AccountRepo) Reminders() usecase.ReminderRepo { return reminders{r} }
func (r *AccountRepo) Tickets() usecase.TicketRepo     { return tickets{r} }

// missingRef: a foreign key points at a row that does not exist.
func missingRef(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23503"
}

type comments struct{ r *AccountRepo }

func (c comments) ByEvent(ctx context.Context, eventID, viewerID string) ([]entity.Comment, error) {
	liked := map[string]bool{}
	if viewerID != "" {
		ids, err := c.r.Q.LikedCommentIDs(ctx, viewerID)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			liked[id] = true
		}
	}
	rows, err := c.r.Q.CommentsByEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Comment, len(rows))
	for i, x := range rows {
		out[i] = entity.Comment{ID: x.ID, EventID: x.EventID, AuthorID: x.AuthorID, AuthorName: x.AuthorName, ParentID: x.ParentID,
			Body: x.Body, LikeCount: int(x.LikeCount), LikedByMe: liked[x.ID], CreatedAtMs: x.CreatedAtMs}
	}
	return out, nil
}

func (c comments) Add(ctx context.Context, eventID, authorID, body string, parentID *string) (entity.Comment, error) {
	id, now := uuid.NewString(), c.r.Now().UnixMilli()
	err := c.r.Q.AddComment(ctx, dbq.AddCommentParams{ID: id, EventID: eventID, AuthorID: authorID, ParentID: parentID, Body: body, CreatedAtMs: now})
	if missingRef(err) {
		return entity.Comment{}, usecase.ErrNotFound
	}
	if err != nil {
		return entity.Comment{}, err
	}
	name, err := c.r.Q.UserName(ctx, authorID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return entity.Comment{}, err
	}
	return entity.Comment{ID: id, EventID: eventID, AuthorID: authorID, AuthorName: name, ParentID: parentID, Body: body, CreatedAtMs: now}, nil
}

// ToggleLike locks the comment row, so concurrent likes keep like_count equal to the likes.
func (c comments) ToggleLike(ctx context.Context, commentID, userID string) (*int, error) {
	var out *int
	err := pgx.BeginFunc(ctx, c.r.Pool, func(tx pgx.Tx) error {
		q := c.r.Q.WithTx(tx)
		count, err := q.CommentLikeCountForUpdate(ctx, commentID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		n, err := q.Unlike(ctx, dbq.UnlikeParams{CommentID: commentID, UserID: userID})
		if err != nil {
			return err
		}
		delta := int32(-1)
		if n == 0 {
			if err := q.Like(ctx, dbq.LikeParams{CommentID: commentID, UserID: userID}); err != nil {
				return err
			}
			delta = 1
		}
		if err := q.AddLikeCount(ctx, dbq.AddLikeCountParams{ID: commentID, LikeCount: delta}); err != nil {
			return err
		}
		v := int(max(count+delta, 0))
		out = &v
		return nil
	})
	return out, err
}

type reminders struct{ r *AccountRepo }

func (m reminders) Toggle(ctx context.Context, userID, eventID, source string) (bool, error) {
	on := false
	err := pgx.BeginFunc(ctx, m.r.Pool, func(tx pgx.Tx) error {
		q := m.r.Q.WithTx(tx)
		n, err := q.DeleteReminder(ctx, dbq.DeleteReminderParams{UserID: userID, EventID: eventID})
		if err != nil || n > 0 {
			return err
		}
		on = true
		return q.AddReminder(ctx, dbq.AddReminderParams{UserID: userID, EventID: eventID, Source: source})
	})
	if missingRef(err) {
		return false, usecase.ErrNotFound
	}
	return on, err
}

func (m reminders) IsSet(ctx context.Context, userID, eventID string) (bool, error) {
	return m.r.Q.ReminderExists(ctx, dbq.ReminderExistsParams{UserID: userID, EventID: eventID})
}

type tickets struct{ r *AccountRepo }

func qrSecret() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "") + strings.ReplaceAll(uuid.NewString(), "-", "")
}

func (t tickets) CreatePaidOrder(ctx context.Context, eventID, buyerID string, guests []*string, amount int, currency, provider string) (entity.TicketOrder, error) {
	order := entity.TicketOrder{ID: uuid.NewString(), EventID: eventID, BuyerID: buyerID, Qty: len(guests) + 1, Amount: amount,
		Currency: currency, Provider: provider, State: "paid"}
	err := pgx.BeginFunc(ctx, t.r.Pool, func(tx pgx.Tx) error {
		q := t.r.Q.WithTx(tx)
		if err := q.CreateOrder(ctx, dbq.CreateOrderParams{ID: order.ID, EventID: eventID, BuyerID: buyerID, Qty: int32(order.Qty),
			Amount: int32(amount), Currency: currency, Provider: provider}); err != nil {
			return err
		}
		owners := append([]*string{&buyerID}, guests...)
		order.Tickets = make([]entity.Ticket, 0, len(owners))
		for _, owner := range owners {
			tk := entity.Ticket{ID: uuid.NewString(), OrderID: order.ID, EventID: eventID, OwnerUserID: owner, QRSecret: qrSecret(), Status: "active"}
			if err := q.CreateTicket(ctx, dbq.CreateTicketParams{ID: tk.ID, OrderID: order.ID, EventID: eventID, OwnerUserID: owner, QrSecret: tk.QRSecret}); err != nil {
				return err
			}
			order.Tickets = append(order.Tickets, tk)
		}
		return nil
	})
	return order, err
}

func ticketFrom(id, orderID, eventID, title string, owner *string, qr, status string) entity.Ticket {
	return entity.Ticket{ID: id, OrderID: orderID, EventID: eventID, EventTitle: title, OwnerUserID: owner, QRSecret: qr, Status: status}
}

func (t tickets) Mine(ctx context.Context, userID string) ([]entity.Ticket, error) {
	rows, err := t.r.Q.TicketsOf(ctx, &userID)
	out := make([]entity.Ticket, len(rows))
	for i, x := range rows {
		out[i] = ticketFrom(x.ID, x.OrderID, x.EventID, x.EventTitle, x.OwnerUserID, x.QrSecret, x.Status)
	}
	return out, err
}

func (t tickets) ByID(ctx context.Context, id string) (*entity.Ticket, error) {
	x, err := t.r.Q.TicketByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tk := ticketFrom(x.ID, x.OrderID, x.EventID, x.EventTitle, x.OwnerUserID, x.QrSecret, x.Status)
	return &tk, nil
}

func (t tickets) Checkin(ctx context.Context, id, qr string) (*entity.Ticket, error) {
	n, err := t.r.Q.UseTicket(ctx, dbq.UseTicketParams{ID: id, QrSecret: qr})
	if err != nil || n == 0 {
		return nil, err
	}
	return t.ByID(ctx, id)
}
