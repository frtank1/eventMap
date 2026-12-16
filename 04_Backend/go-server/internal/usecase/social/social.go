// Package social: comments, likes, the reminder bell, «Приду / Я тоже здесь» and tickets.
package social

import (
	"context"
	"errors"
	"fmt"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

type UseCase struct {
	Events        usecase.EventRepo
	Comments      usecase.CommentRepo
	Reminders     usecase.ReminderRepo
	Attendance    usecase.AttendanceRepo
	Tickets       usecase.TicketRepo
	Notifications usecase.NotificationRepo
}

// Rejection is a 422 with a code, as the Kotlin Result.Rejected.
type Rejection struct{ Code, Message string }

func (r *Rejection) Error() string { return r.Code + ": " + r.Message }

func reject(code, msg string) error { return &Rejection{code, msg} }

func (u *UseCase) ListComments(ctx context.Context, eventID, viewerID string) ([]entity.Comment, error) {
	return u.Comments.ByEvent(ctx, eventID, viewerID)
}

// AddComment: trimmed, 1..2000 UTF-16 units; message = a 400 for the client.
func (u *UseCase) AddComment(ctx context.Context, eventID, authorID, body string, parentID *string) (*entity.Comment, string, error) {
	text := textx.Trim(body)
	if text == "" {
		return nil, "Пустой комментарий", nil
	}
	if textx.Len16(text) > 2000 {
		return nil, "Слишком длинный комментарий (макс 2000)", nil
	}
	c, err := u.Comments.Add(ctx, eventID, authorID, text, parentID)
	if err != nil {
		return nil, "", err
	}
	return &c, "", nil
}

func (u *UseCase) ToggleLike(ctx context.Context, commentID, userID string) (*int, error) {
	return u.Comments.ToggleLike(ctx, commentID, userID)
}

func (u *UseCase) ToggleReminder(ctx context.Context, userID, eventID string) (bool, error) {
	return u.Reminders.Toggle(ctx, userID, eventID, "bell")
}

// Attend: going (before the start, free only) | here (live and within geoRadiusM) | cancel.
// Returns the caller's mark (nil = none) and the going count; nil event = 404.
func (u *UseCase) Attend(ctx context.Context, userID, eventID, action string, lat, lng *float64) (*string, int64, error) {
	e, err := u.Events.ByID(ctx, eventID)
	if err != nil {
		return nil, 0, err
	}
	if e == nil {
		return nil, 0, usecase.ErrNotFound
	}
	switch action {
	case "cancel":
		err = u.Attendance.Remove(ctx, userID, eventID)
	case "going":
		if e.Price.Type == "paid" {
			return nil, 0, reject("PAID_ONLY", "Платное событие — отметка только через покупку билета")
		}
		if e.Status != "soon" {
			return nil, 0, reject("ALREADY_STARTED", "Событие уже идёт — используй «Я тоже здесь» на месте")
		}
		err = u.Attendance.Set(ctx, userID, eventID, "going")
	case "here":
		if e.Status != "live" {
			return nil, 0, reject("NOT_LIVE", "«Я тоже здесь» доступно только когда событие идёт")
		}
		if lat == nil || lng == nil {
			return nil, 0, reject("GEO_REQUIRED", "Нужна геолокация для отметки присутствия")
		}
		dist := entity.HaversineMeters(e.Location.Lat, e.Location.Lng, *lat, *lng)
		if dist > float64(e.GeoRadiusM) {
			return nil, 0, reject("TOO_FAR", fmt.Sprintf("Ты в %d м — кнопка активна в радиусе %d м", int64(dist), e.GeoRadiusM))
		}
		err = u.Attendance.Set(ctx, userID, eventID, "going")
	default:
		return nil, 0, reject("BAD_ACTION", "action: going | here | cancel")
	}
	if err != nil {
		return nil, 0, err
	}
	mark, err := u.Attendance.Get(ctx, userID, eventID)
	if err != nil {
		return nil, 0, err
	}
	n, err := u.Attendance.CountGoing(ctx, eventID)
	if err != nil {
		return nil, 0, err
	}
	if mark == nil {
		return nil, n, nil
	}
	return &mark.Type, n, nil
}

// Purchase: paid events only, up to 9 guests; buyer and guests with an account become «going»
// with a ticket-sourced bell, and get an in-app notification. Provider mock = paid at once.
func (u *UseCase) Purchase(ctx context.Context, eventID, buyerID string, guests []*string, provider string) (*entity.TicketOrder, int64, error) {
	e, err := u.Events.ByID(ctx, eventID)
	if err != nil {
		return nil, 0, err
	}
	if e == nil {
		return nil, 0, usecase.ErrNotFound
	}
	if e.Price.Type != "paid" {
		return nil, 0, reject("FREE_EVENT", "Событие бесплатное — используй «Приду»")
	}
	if e.Status == "ended" {
		return nil, 0, reject("ENDED", "Событие уже закончилось")
	}
	if len(guests) > 9 {
		return nil, 0, reject("TOO_MANY", "Максимум 10 билетов за заказ")
	}
	qty := len(guests) + 1
	order, err := u.Tickets.CreatePaidOrder(ctx, eventID, buyerID, guests, e.Price.Amount*qty, e.Price.Currency, provider)
	if err != nil {
		return nil, 0, err
	}
	people := []string{buyerID}
	seen := map[string]bool{buyerID: true}
	for _, g := range guests {
		if g != nil && !seen[*g] {
			seen[*g] = true
			people = append(people, *g)
		}
	}
	for _, uid := range people {
		if err := u.Attendance.Set(ctx, uid, eventID, "going"); err != nil {
			return nil, 0, err
		}
		on, err := u.Reminders.IsSet(ctx, uid, eventID)
		if err != nil {
			return nil, 0, err
		}
		if !on {
			if _, err := u.Reminders.Toggle(ctx, uid, eventID, "ticket"); err != nil {
				return nil, 0, err
			}
		}
	}
	// Notifications are best effort, as runCatching in Kotlin.
	if u.Notifications.Add(ctx, buyerID, "event", "Билеты на «"+e.Title+"» у тебя 🎟 Напоминание включено") == nil {
		for _, uid := range people[1:] {
			if u.Notifications.Add(ctx, uid, "event", "Тебе купили билет на «"+e.Title+"» 🎟") != nil {
				break
			}
		}
	}
	n, err := u.Attendance.CountGoing(ctx, eventID)
	if err != nil {
		return nil, 0, err
	}
	return &order, n, nil
}

func (u *UseCase) MyTickets(ctx context.Context, userID string) ([]entity.Ticket, error) {
	return u.Tickets.Mine(ctx, userID)
}

// TicketStatus: "paid" when the user holds an active ticket to the event, else "none".
func (u *UseCase) TicketStatus(ctx context.Context, eventID, userID string) (string, error) {
	mine, err := u.Tickets.Mine(ctx, userID)
	if err != nil {
		return "", err
	}
	for _, t := range mine {
		if t.EventID == eventID && t.Status == "active" {
			return "paid", nil
		}
	}
	return "none", nil
}

// ErrForbidden: someone else's ticket, or a scanner who is not the organizer.
var ErrForbidden = errors.New("forbidden")

// TicketQR: the owner only.
func (u *UseCase) TicketQR(ctx context.Context, ticketID, userID string) (string, error) {
	t, err := u.Tickets.ByID(ctx, ticketID)
	if err != nil {
		return "", err
	}
	if t == nil {
		return "", usecase.ErrNotFound
	}
	if t.OwnerUserID == nil || *t.OwnerUserID != userID {
		return "", ErrForbidden
	}
	return t.QRSecret, nil
}

// Checkin: the event's organizer scans; a used, unknown or mismatched ticket is not found.
func (u *UseCase) Checkin(ctx context.Context, ticketID, qrSecret, scannerID string) (*entity.Ticket, error) {
	t, err := u.Tickets.ByID(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, usecase.ErrNotFound
	}
	e, err := u.Events.ByID(ctx, t.EventID)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, usecase.ErrNotFound
	}
	if e.OrganizerID == nil || *e.OrganizerID != scannerID {
		return nil, ErrForbidden
	}
	used, err := u.Tickets.Checkin(ctx, ticketID, qrSecret)
	if err != nil {
		return nil, err
	}
	if used == nil {
		return nil, usecase.ErrNotFound
	}
	return used, nil
}
