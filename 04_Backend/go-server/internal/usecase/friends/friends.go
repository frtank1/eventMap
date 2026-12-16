// Package friends: mutual friendships, shared locations, «позвать с собой» and invitations with RSVP.
package friends

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

// LocationFreshMs: a friend's position older than this is not shown (the pulse ping TTL).
const LocationFreshMs = 15 * 60 * 1000

type UseCase struct {
	Friends       usecase.FriendRepo
	Invitations   usecase.InvitationRepo
	Events        usecase.EventRepo
	Users         usecase.UserRepo
	Attendance    usecase.AttendanceRepo
	Notifications usecase.NotificationRepo
	// Push is best effort, as in Kotlin: a failed push never fails the request. Nil sends nothing.
	Push usecase.Pusher
}

func (u *UseCase) push(ctx context.Context, userID, title, body string) {
	if u.Push != nil {
		_, _ = u.Push.SendToUser(ctx, userID, title, body, nil)
	}
}

// Rejection is a 422 with a code.
type Rejection struct{ Code, Message string }

func (r *Rejection) Error() string { return r.Code + ": " + r.Message }

func reject(code, msg string) error { return &Rejection{code, msg} }

var (
	ErrNotFriends = errors.New("not friends")
	ErrForbidden  = errors.New("forbidden")
)

func (u *UseCase) Request(ctx context.Context, fromID, toID string) error {
	if fromID == toID {
		return reject("SELF", "Нельзя добавить в друзья себя")
	}
	if textx.IsBlank(toID) {
		return reject("BAD_REQUEST", "userId обязателен")
	}
	created, err := u.Friends.Request(ctx, fromID, toID)
	if errors.Is(err, usecase.ErrNotFound) {
		// Kotlin: a foreign-key 500.
		return reject("USER_NOT_FOUND", "Пользователь не найден")
	}
	if err != nil {
		return err
	}
	if !created {
		return reject("ALREADY", "Заявка уже есть или вы уже друзья")
	}
	u.push(ctx, toID, "Новая заявка в друзья", "Вас добавили в друзья в EventMap")
	_ = u.Notifications.Add(ctx, toID, "subscribe", "🙂 Новая заявка в друзья")
	return nil
}

func (u *UseCase) Respond(ctx context.Context, userID, otherID string, accept bool) (bool, error) {
	return u.Friends.Respond(ctx, userID, otherID, accept)
}

func (u *UseCase) List(ctx context.Context, userID string) ([]entity.Friend, error) {
	return u.Friends.ListFor(ctx, userID)
}

func (u *UseCase) Share(ctx context.Context, userID string, lat, lng float64) error {
	return u.Friends.Share(ctx, userID, lat, lng)
}

func (u *UseCase) Stop(ctx context.Context, userID string) error { return u.Friends.Stop(ctx, userID) }

// Locations: confirmed friends only, fresh fixes only.
func (u *UseCase) Locations(ctx context.Context, userID string) ([]entity.FriendLocation, error) {
	return u.Friends.Locations(ctx, userID, LocationFreshMs)
}

// Wave: «позвать с собой», friends only.
func (u *UseCase) Wave(ctx context.Context, fromID, toID string) error {
	ok, err := u.Friends.AreFriends(ctx, fromID, toID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFriends
	}
	name := "Друг"
	if me, err := u.Users.ByID(ctx, fromID); err == nil && me != nil && me.Name != "" {
		name = me.Name
	}
	u.push(ctx, toID, "🫂 "+name+" зовёт с собой", "Открой карту — движ рядом")
	_ = u.Notifications.Add(ctx, toID, "subscribe", "🫂 "+name+" зовёт с собой — открой карту")
	return nil
}

// FriendsGoing: «N друзей уже там» — my accepted friends marked going, first three names.
func (u *UseCase) FriendsGoing(ctx context.Context, userID, eventID string) (int, []string, error) {
	list, err := u.Friends.ListFor(ctx, userID)
	if err != nil {
		return 0, nil, err
	}
	friends := map[string]bool{}
	for _, f := range list {
		if f.Status == "accepted" {
			friends[f.UserID] = true
		}
	}
	ids, err := u.Attendance.UserIDsOf(ctx, eventID, "going")
	if err != nil {
		return 0, nil, err
	}
	going, err := u.Users.ByIDs(ctx, ids)
	if err != nil {
		return 0, nil, err
	}
	names := []string{}
	n := 0
	for _, g := range going {
		if friends[g.ID] {
			if n++; n <= 3 {
				names = append(names, g.Name)
			}
		}
	}
	return n, names, nil
}

// CreateInvitation: the event's organizer, one invitation per event, guests or a link.
func (u *UseCase) CreateInvitation(ctx context.Context, organizerID, eventID, templateID string, guests []string, allowLink bool) (*entity.Invitation, error) {
	e, err := u.Events.ByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, usecase.ErrNotFound
	}
	if e.OrganizerID == nil || *e.OrganizerID != organizerID {
		return nil, reject("FORBIDDEN", "Приглашения рассылает организатор события")
	}
	cur, err := u.Invitations.ByEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if cur != nil {
		return nil, reject("ALREADY_EXISTS", "У события уже есть приглашение — редактируй его")
	}
	if len(guests) == 0 && !allowLink {
		return nil, reject("NO_GUESTS", "Добавь гостей или включи ссылку")
	}
	var token *string
	if allowLink {
		t := strings.ReplaceAll(uuid.NewString(), "-", "")
		token = &t
	}
	if textx.IsBlank(templateID) {
		templateID = "classic"
	}
	inv, err := u.Invitations.Create(ctx, eventID, templateID, guests, token)
	if errors.Is(err, usecase.ErrNotFound) {
		// Kotlin: a foreign-key 500 on a guest id that is no account.
		return nil, reject("USER_NOT_FOUND", "Гость не найден")
	}
	if err != nil {
		return nil, err
	}
	for _, g := range guests {
		u.push(ctx, g, "Вас пригласили на событие", e.Title)
	}
	return &inv, nil
}

// InvitationForGuest: the in-app card, only for someone on the list.
func (u *UseCase) InvitationForGuest(ctx context.Context, id, userID string) (*entity.Invitation, error) {
	inv, err := u.Invitations.ByID(ctx, id)
	if err != nil || inv == nil {
		return nil, err
	}
	for _, g := range inv.Guests {
		if g.UserID != nil && *g.UserID == userID {
			return inv, nil
		}
	}
	return nil, nil
}

func (u *UseCase) InvitationByToken(ctx context.Context, token string) (*entity.Invitation, error) {
	return u.Invitations.ByLinkToken(ctx, token)
}

func validAnswer(a string) bool { return a == "yes" || a == "no" }

func (u *UseCase) RSVPByUser(ctx context.Context, invitationID, userID, answer string, plusOne int) error {
	if !validAnswer(answer) {
		return reject("BAD_ANSWER", "answer: yes | no")
	}
	if plusOne < 0 || plusOne > 5 {
		return reject("BAD_PLUS_ONE", "plusOne: 0..5")
	}
	ok, err := u.Invitations.RSVPByUser(ctx, invitationID, userID, answer, plusOne)
	if err != nil {
		return err
	}
	if !ok {
		return usecase.ErrNotFound
	}
	return nil
}

// RSVPByLink: a guest without the app names themselves; plusOne is clamped to 0..5.
func (u *UseCase) RSVPByLink(ctx context.Context, token, guestName, answer string, plusOne int) error {
	if !validAnswer(answer) {
		return reject("BAD_ANSWER", "answer: yes | no")
	}
	if textx.IsBlank(guestName) {
		return reject("NAME_REQUIRED", "Представься — имя обязательно")
	}
	inv, err := u.Invitations.ByLinkToken(ctx, token)
	if err != nil {
		return err
	}
	if inv == nil {
		return usecase.ErrNotFound
	}
	return u.Invitations.RSVPByLink(ctx, inv.ID, textx.Trim(guestName), answer, min(max(plusOne, 0), 5))
}

// Dashboard: the full guest list, for the organizer.
func (u *UseCase) Dashboard(ctx context.Context, eventID, userID string) (*entity.Invitation, error) {
	e, err := u.Events.ByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, usecase.ErrNotFound
	}
	if e.OrganizerID == nil || *e.OrganizerID != userID {
		return nil, ErrForbidden
	}
	inv, err := u.Invitations.ByEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if inv == nil {
		return nil, usecase.ErrNotFound
	}
	return inv, nil
}
