package usecase

import (
	"context"
	"errors"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

// Ports of the account, profile and feed scenarios.
type (
	UserRepo interface {
		ByEmail(ctx context.Context, email string) (*entity.User, error)
		ByID(ctx context.Context, id string) (*entity.User, error)
		ByIDs(ctx context.Context, ids []string) ([]entity.User, error)
		Create(ctx context.Context, email, name, passwordHash string) (entity.User, error)
		SearchByName(ctx context.Context, q string, limit int) ([]entity.User, error)
		// UpdateProfile: nil leaves the field as is. nil result = no such user.
		UpdateProfile(ctx context.Context, id string, name, bio *string) (*entity.User, error)
		SaveInterests(ctx context.Context, id string, interests []string) (bool, error)
	}

	RefreshTokenRepo interface {
		Save(ctx context.Context, hash, userID string, expiresAtMs int64) error
		Find(ctx context.Context, hash string) (*entity.RefreshToken, error)
		Revoke(ctx context.Context, hash string) error
	}

	// TokenIssuer signs JWTs (HS256, the Kotlin claims).
	TokenIssuer interface {
		Access(userID string) (string, error)
		Refresh(userID string) (string, error)
	}

	// PasswordHasher is bcrypt; a port so tests stay fast.
	PasswordHasher interface {
		Hash(password string) (string, error)
		Matches(hash, password string) bool
	}

	OrganizerRepo interface {
		ByID(ctx context.Context, id string) (*entity.Organizer, error)
		SearchByName(ctx context.Context, q string, limit int) ([]entity.Organizer, error)
	}

	SubscriptionRepo interface {
		Subscribe(ctx context.Context, userID, organizerID string) (bool, error)
		Unsubscribe(ctx context.Context, userID, organizerID string) error
		OrganizersOf(ctx context.Context, userID string) ([]entity.Organizer, error)
		CountFor(ctx context.Context, userID string) (int, error)
		OrganizerIDsOf(ctx context.Context, userID string) ([]string, error)
		RequestsFor(ctx context.Context, userID string) ([]entity.SubscriptionRequest, error)
		RespondRequest(ctx context.Context, id, targetUserID string, approve bool) (bool, error)
	}

	NotificationRepo interface {
		Add(ctx context.Context, userID, typ, text string) error
		ListFor(ctx context.Context, userID string, limit int) ([]entity.Notification, error)
		MarkAllRead(ctx context.Context, userID string) error
	}

	RatingRepo interface {
		// Rate upserts the user's rating; nil = no such event.
		Rate(ctx context.Context, eventID, userID string, value int, review string, tags []string) (*entity.EventRating, error)
		ByEvent(ctx context.Context, eventID string, limit int) ([]entity.EventRating, error)
	}

	AttendanceRepo interface {
		Set(ctx context.Context, userID, eventID, typ string) error
		Remove(ctx context.Context, userID, eventID string) error
		Get(ctx context.Context, userID, eventID string) (*entity.Attendance, error)
		// CountGoing = going marks + anonymous active tickets; cached in events.going_count.
		CountGoing(ctx context.Context, eventID string) (int64, error)
		EventIDsOf(ctx context.Context, userID, typ string) ([]string, error)
		UserIDsOf(ctx context.Context, eventID, typ string) ([]string, error)
	}

	// EventLists are the event reads the feed, history and search need.
	EventLists interface {
		ByIDs(ctx context.Context, ids []string) ([]entity.Event, error)
		ByOrganizer(ctx context.Context, organizerID string) ([]entity.Event, error)
		ByOrganizers(ctx context.Context, organizerIDs []string, limit int) ([]entity.Event, error)
		SearchText(ctx context.Context, text string, limit int) ([]entity.Event, error)
		CategoriesLike(ctx context.Context, text string, limit int) ([]string, error)
	}

	// BusinessStatus: the status of the user's business account, "" when there is none.
	BusinessStatus interface {
		StatusOf(ctx context.Context, userID string) (string, error)
	}
)

// Ports of comments, reminders and tickets.
type (
	CommentRepo interface {
		ByEvent(ctx context.Context, eventID, viewerID string) ([]entity.Comment, error)
		// Add: ErrNotFound when the event or the parent comment does not exist.
		Add(ctx context.Context, eventID, authorID, body string, parentID *string) (entity.Comment, error)
		// ToggleLike returns the new count; nil = no such comment.
		ToggleLike(ctx context.Context, commentID, userID string) (*int, error)
	}

	ReminderRepo interface {
		// Toggle: true = now on. ErrNotFound when the event does not exist.
		Toggle(ctx context.Context, userID, eventID, source string) (bool, error)
		IsSet(ctx context.Context, userID, eventID string) (bool, error)
	}

	TicketRepo interface {
		CreatePaidOrder(ctx context.Context, eventID, buyerID string, guests []*string, amount int, currency, provider string) (entity.TicketOrder, error)
		Mine(ctx context.Context, userID string) ([]entity.Ticket, error)
		ByID(ctx context.Context, id string) (*entity.Ticket, error)
		// Checkin marks an active ticket with this QR used; nil = no such active ticket.
		Checkin(ctx context.Context, id, qrSecret string) (*entity.Ticket, error)
	}
)

// ErrNotFound: a referenced row (event, parent comment) does not exist. Kotlin crashed with a
// foreign-key 500 there; Go answers 404/400.
var ErrNotFound = errors.New("not found")

// Ports of business accounts, quests and XP.
type (
	BusinessRepo interface {
		ByUser(ctx context.Context, userID string) (*entity.Business, error)
		// Apply inserts, or re-applies after a rejection (status back to pending, documents replaced).
		Apply(ctx context.Context, b entity.Business) (entity.Business, error)
		// Review: nil = no such application.
		Review(ctx context.Context, id string, approved bool, reason *string) (*entity.Business, error)
		UpdatePin(ctx context.Context, userID string, logoURL, pinColor, animationID *string) (*entity.Business, error)
		Animations(ctx context.Context, category string) ([]entity.PinAnimation, error)
		Animation(ctx context.Context, id string) (*entity.PinAnimation, error)
		AddAnimation(ctx context.Context, category, name, lottieKey string) (entity.PinAnimation, error)
		// ListByStatus: the admin console's queue, with documents, at most 200.
		ListByStatus(ctx context.Context, status string) ([]entity.Business, error)
	}

	QuestRepo interface {
		Create(ctx context.Context, q entity.Quest) (entity.Quest, error)
		Nearby(ctx context.Context, bbox *entity.Bbox, viewerID string) ([]entity.Quest, error)
		ByID(ctx context.Context, id, viewerID string) (*entity.Quest, error)
		Join(ctx context.Context, questID, userID string) (entity.QuestRun, error)
		// Checkin records the point; checked=false when it was already recorded (a double tap).
		Checkin(ctx context.Context, runID, pointID, proof string, mediaURL *string) (run entity.QuestRun, checked bool, err error)
		Review(ctx context.Context, id string, approved bool) (*entity.Quest, error)
		// ListByStatus: the admin console's queue as a guest sees it, at most 200.
		ListByStatus(ctx context.Context, status string) ([]entity.Quest, error)
	}

	XPRepo interface {
		Add(ctx context.Context, userID, source string, sourceID *string, amount int) error
	}
)

// Ports of friends, shared locations and invitations.
type (
	FriendRepo interface {
		// Request: false = a request or a friendship already exists.
		Request(ctx context.Context, fromID, toID string) (bool, error)
		// Respond: false = no pending request, or the responder sent it.
		Respond(ctx context.Context, userID, otherID string, accept bool) (bool, error)
		ListFor(ctx context.Context, userID string) ([]entity.Friend, error)
		AreFriends(ctx context.Context, a, b string) (bool, error)
		Share(ctx context.Context, userID string, lat, lng float64) error
		Stop(ctx context.Context, userID string) error
		Locations(ctx context.Context, userID string, maxAgeMs int64) ([]entity.FriendLocation, error)
	}

	InvitationRepo interface {
		Create(ctx context.Context, eventID, templateID string, guestUserIDs []string, linkToken *string) (entity.Invitation, error)
		ByID(ctx context.Context, id string) (*entity.Invitation, error)
		ByEvent(ctx context.Context, eventID string) (*entity.Invitation, error)
		ByLinkToken(ctx context.Context, token string) (*entity.Invitation, error)
		RSVPByUser(ctx context.Context, invitationID, userID, answer string, plusOne int) (bool, error)
		RSVPByLink(ctx context.Context, invitationID, guestName, answer string, plusOne int) error
	}
)

// Ports of the game layer: XP totals, badges, missions, districts and time capsules.
type (
	GameRepo interface {
		XPTotal(ctx context.Context, userID string) (int64, error)
		XPTotals(ctx context.Context, userIDs []string) (map[string]int64, error)
		// TopUsers: by XP, highest first.
		TopUsers(ctx context.Context, limit int) ([]entity.UserScore, error)
		Badges(ctx context.Context, userID string) ([]entity.Badge, error)
		Missions(ctx context.Context, userID string) ([]entity.Mission, error)
		DistrictsTotal(ctx context.Context) (int, error)
		VisitedDistricts(ctx context.Context, userID string) ([]string, error)
		DistrictLeaderboard(ctx context.Context) ([]entity.DistrictScore, error)
	}

	CapsuleRepo interface {
		Create(ctx context.Context, c entity.TimeCapsule) (entity.TimeCapsule, error)
		ByID(ctx context.Context, id string) (*entity.TimeCapsule, error)
		NearbyFor(ctx context.Context, userID string, bbox *entity.Bbox) ([]entity.TimeCapsule, error)
		MarkOpened(ctx context.Context, id, by string) error
	}
)

// PulseSnapshot is what one aggregation pass reads; PulsePlan is what it writes.
type PulseSnapshot struct {
	Pings     []entity.Ping
	Events    []entity.PulseEvent
	Anomalies []entity.Anomaly // open ones
}

type PulsePlan struct {
	Aggregates []entity.PulseEntry
	Open       []entity.Anomaly
	Close      []string
}

type PulseRepo interface {
	AddPing(ctx context.Context, userHash string, lat, lng float64, atMs int64) error
	Aggregates(ctx context.Context) ([]entity.PulseEntry, error)
	OpenAnomalies(ctx context.Context) ([]entity.Anomaly, error)
	// Aggregate drops pings older than dropBeforeMs, reads pings since sinceMs, and writes the plan,
	// all in one transaction. It returns false without doing anything when another pass holds the lock.
	Aggregate(ctx context.Context, dropBeforeMs, sinceMs int64, plan func(PulseSnapshot) PulsePlan, atMs int64) (bool, error)
}

type DeviceTokenRepo interface {
	Register(ctx context.Context, userID, token, platform string) error
	TokensFor(ctx context.Context, userID string) ([]string, error)
	Delete(ctx context.Context, token string) error
}

// Pusher delivers a push to every device of a user and returns how many took it.
// Without FCM settings it is a no-op that returns 0.
type Pusher interface {
	SendToUser(ctx context.Context, userID, title, body string, data map[string]string) (int, error)
}
