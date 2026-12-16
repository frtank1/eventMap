// Package account: registration, sessions, profile, feed, subscriptions, search and ratings.
package account

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

const (
	AccessTTLSeconds = 15 * 60
	refreshTTL       = 30 * 24 * time.Hour
)

type UseCase struct {
	Users         usecase.UserRepo
	Tokens        usecase.RefreshTokenRepo
	JWT           usecase.TokenIssuer
	Passwords     usecase.PasswordHasher
	Organizers    usecase.OrganizerRepo
	Subscriptions usecase.SubscriptionRepo
	Notifications usecase.NotificationRepo
	Ratings       usecase.RatingRepo
	Attendance    usecase.AttendanceRepo
	Events        usecase.EventLists
	Business      usecase.BusinessStatus
	Now           usecase.Clock
}

// Register: the Kotlin rules, message for the client when refused.
func (u *UseCase) Register(ctx context.Context, email, password, name string) (*entity.User, string, error) {
	if !strings.Contains(email, "@") {
		return nil, "Некорректный email", nil
	}
	if textx.Len16(password) < 6 {
		return nil, "Пароль минимум 6 символов", nil
	}
	existing, err := u.Users.ByEmail(ctx, email)
	if err != nil {
		return nil, "", err
	}
	if existing != nil {
		return nil, "Пользователь уже существует", nil
	}
	hash, err := u.Passwords.Hash(password)
	if err != nil {
		return nil, "", err
	}
	if textx.IsBlank(name) {
		name, _, _ = strings.Cut(email, "@")
	}
	user, err := u.Users.Create(ctx, textx.Trim(email), name, hash)
	if err != nil {
		return nil, "", err
	}
	return &user, "", nil
}

// Login: nil when the email is unknown or the password does not match.
func (u *UseCase) Login(ctx context.Context, email, password string) (*entity.User, error) {
	user, err := u.Users.ByEmail(ctx, textx.Trim(email))
	if err != nil || user == nil {
		return nil, err
	}
	if !u.Passwords.Matches(user.PasswordHash, password) {
		return nil, nil
	}
	return user, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IssueTokens: the refresh token is stored as a hash, otherwise it could not be revoked.
func (u *UseCase) IssueTokens(ctx context.Context, userID string) (entity.SessionTokens, error) {
	refresh, err := u.JWT.Refresh(userID)
	if err != nil {
		return entity.SessionTokens{}, err
	}
	if err := u.Tokens.Save(ctx, hashToken(refresh), userID, u.Now().Add(refreshTTL).UnixMilli()); err != nil {
		return entity.SessionTokens{}, err
	}
	access, err := u.JWT.Access(userID)
	if err != nil {
		return entity.SessionTokens{}, err
	}
	return entity.SessionTokens{AccessToken: access, RefreshToken: refresh, ExpiresIn: AccessTTLSeconds}, nil
}

// Refresh rotates the session: the old refresh token is revoked and a new pair issued.
// nil = unknown, revoked or expired.
func (u *UseCase) Refresh(ctx context.Context, refreshToken string) (*entity.SessionTokens, error) {
	h := hashToken(refreshToken)
	rec, err := u.Tokens.Find(ctx, h)
	if err != nil || rec == nil {
		return nil, err
	}
	if rec.Revoked || rec.ExpiresAtMs < u.Now().UnixMilli() {
		return nil, nil
	}
	if err := u.Tokens.Revoke(ctx, h); err != nil {
		return nil, err
	}
	t, err := u.IssueTokens(ctx, rec.UserID)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (u *UseCase) Logout(ctx context.Context, refreshToken string) error {
	return u.Tokens.Revoke(ctx, hashToken(refreshToken))
}

func (u *UseCase) SaveInterests(ctx context.Context, userID string, interests []string) error {
	kept := make([]string, 0, len(interests))
	for _, s := range interests {
		if !textx.IsBlank(s) && len(kept) < 30 {
			kept = append(kept, s)
		}
	}
	_, err := u.Users.SaveInterests(ctx, userID, kept)
	return err
}

func (u *UseCase) Profile(ctx context.Context, userID string) (*entity.UserProfile, error) {
	user, err := u.Users.ByID(ctx, userID)
	if err != nil || user == nil {
		return nil, err
	}
	biz, err := u.Business.StatusOf(ctx, userID)
	if err != nil {
		return nil, err
	}
	subs, err := u.Subscriptions.CountFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	own, err := u.Events.ByOrganizer(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &entity.UserProfile{User: *user, SubscriptionsCount: subs, Events: len(own),
		IsOrganizer: biz != "" || len(own) > 0, IsVerified: biz == "approved"}, nil
}

// UpdateProfile: a blank name keeps the old one; bio is trimmed. nil = no such user.
func (u *UseCase) UpdateProfile(ctx context.Context, userID string, name, bio *string) (*entity.UserProfile, error) {
	var n, b *string
	if name != nil {
		if t := textx.Trim(*name); t != "" {
			t = textx.Take16(t, 255)
			n = &t
		}
	}
	if bio != nil {
		t := textx.Trim(*bio)
		b = &t
	}
	user, err := u.Users.UpdateProfile(ctx, userID, n, b)
	if err != nil || user == nil {
		return nil, err
	}
	return u.Profile(ctx, userID)
}

// History: events the user marked as visited, newest start first.
func (u *UseCase) History(ctx context.Context, userID string) ([]entity.Event, error) {
	ids, err := u.Attendance.EventIDsOf(ctx, userID, "was")
	if err != nil {
		return nil, err
	}
	events, err := u.Events.ByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].StartAt > events[j].StartAt })
	return events, nil
}

// Participants: users with the given mark on the event.
func (u *UseCase) Participants(ctx context.Context, eventID, typ string) ([]entity.User, error) {
	ids, err := u.Attendance.UserIDsOf(ctx, eventID, typ)
	if err != nil {
		return nil, err
	}
	return u.Users.ByIDs(ctx, ids)
}

// Feed: events of the organizers the user follows.
func (u *UseCase) Feed(ctx context.Context, userID string) ([]entity.Event, error) {
	ids, err := u.Subscriptions.OrganizerIDsOf(ctx, userID)
	if err != nil {
		return nil, err
	}
	return u.Events.ByOrganizers(ctx, ids, 50)
}

func (u *UseCase) ListNotifications(ctx context.Context, userID string) ([]entity.Notification, error) {
	return u.Notifications.ListFor(ctx, userID, 50)
}

func (u *UseCase) ReadAllNotifications(ctx context.Context, userID string) error {
	return u.Notifications.MarkAllRead(ctx, userID)
}

func (u *UseCase) ListSubscriptions(ctx context.Context, userID string) ([]entity.Organizer, error) {
	return u.Subscriptions.OrganizersOf(ctx, userID)
}

func (u *UseCase) SubscriptionRequests(ctx context.Context, userID string) ([]entity.SubscriptionRequest, error) {
	return u.Subscriptions.RequestsFor(ctx, userID)
}

// RespondRequest: false = no such pending request addressed to the user.
func (u *UseCase) RespondRequest(ctx context.Context, userID, requestID string, approve bool) (bool, error) {
	return u.Subscriptions.RespondRequest(ctx, requestID, userID, approve)
}

// Subscribe follows or unfollows an organizer; false = no such organizer.
func (u *UseCase) Subscribe(ctx context.Context, userID, organizerID string, subscribe bool) (bool, error) {
	org, err := u.Organizers.ByID(ctx, organizerID)
	if err != nil || org == nil {
		return false, err
	}
	if subscribe {
		_, err = u.Subscriptions.Subscribe(ctx, userID, organizerID)
	} else {
		err = u.Subscriptions.Unsubscribe(ctx, userID, organizerID)
	}
	return err == nil, err
}

func (u *UseCase) Organizer(ctx context.Context, id string) (*entity.Organizer, error) {
	return u.Organizers.ByID(ctx, id)
}

func (u *UseCase) OrganizerEvents(ctx context.Context, id string) ([]entity.Event, error) {
	return u.Events.ByOrganizer(ctx, id)
}

// Search: events (default), organizers, people or genres; under two characters finds nothing.
func (u *UseCase) Search(ctx context.Context, q, typ string) (entity.SearchHits, error) {
	query := textx.Trim(q)
	var hits entity.SearchHits
	if textx.Len16(query) < 2 {
		return hits, nil
	}
	var err error
	switch typ {
	case "organizers":
		hits.Organizers, err = u.Organizers.SearchByName(ctx, query, 20)
	case "people":
		hits.People, err = u.Users.SearchByName(ctx, query, 20)
	case "genres":
		hits.Genres, err = u.Events.CategoriesLike(ctx, query, 20)
	default:
		hits.Events, err = u.Events.SearchText(ctx, query, 20)
	}
	return hits, err
}

// Rate: 1..5 stars; rating an event marks it visited (history). nil + "" = no such event.
func (u *UseCase) Rate(ctx context.Context, eventID, userID string, value int, review string, tags []string) (*entity.EventRating, string, error) {
	if value < 1 || value > 5 {
		return nil, "Оценка — от 1 до 5 звёзд", nil
	}
	r, err := u.Ratings.Rate(ctx, eventID, userID, value, textx.Take16(review, 2000), tags)
	if err != nil || r == nil {
		return nil, "", err
	}
	if err := u.Attendance.Set(ctx, userID, eventID, "was"); err != nil {
		return nil, "", err
	}
	return r, "", nil
}

func (u *UseCase) EventRatings(ctx context.Context, eventID string) ([]entity.EventRating, error) {
	return u.Ratings.ByEvent(ctx, eventID, 50)
}
