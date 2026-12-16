package entity

// User is an account. PasswordHash is bcrypt ($2a$, as jBCrypt wrote it).
type User struct {
	ID, Email, Name, PasswordHash string
	Username, Bio, City           string
	AvatarURL                     *string
	Interests                     []string
}

// UserProfile is the own profile with counters (H1).
type UserProfile struct {
	User                                         User
	SubscriptionsCount, SubscribersCount, Events int
	IsOrganizer, IsVerified                      bool
}

type Organizer struct {
	ID, Name, Bio string
	AvatarURL     *string
	IsVerified    bool
	EventsCount   int
	Subscribers   int
}

type Notification struct {
	ID, UserID, Type, Text string
	CreatedAtMs            int64
	Read                   bool
}

type SubscriptionRequest struct {
	ID, FromUserID, FromName string
	CreatedAtMs              int64
}

type EventRating struct {
	ID, EventID, UserID, AuthorName string
	Value                           int
	Review                          string
	Tags                            []string
	CreatedAtMs                     int64
}

type Attendance struct{ UserID, EventID, Type string }

// RefreshToken is the stored hash of an issued refresh token, so it can be revoked.
type RefreshToken struct {
	Hash, UserID string
	ExpiresAtMs  int64
	Revoked      bool
}

// SessionTokens: a fresh access/refresh pair; ExpiresIn is the access lifetime in seconds.
type SessionTokens struct {
	AccessToken, RefreshToken string
	ExpiresIn                 int64
}

// SearchHits: one of the lists is filled, by the requested type.
type SearchHits struct {
	Events     []Event
	Organizers []Organizer
	People     []User
	Genres     []string
}
