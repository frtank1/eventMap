package entity

// Friend: the other person of a friendship, as the viewer sees it.
type Friend struct {
	UserID, Name string
	Status       string // accepted | pending_out | pending_in
}

type FriendLocation struct {
	UserID, Name string
	Lat, Lng     float64
	UpdatedAtMs  int64
}

type InvitationGuest struct {
	ID      string
	UserID  *string // nil = a guest by link
	Name    string
	RSVP    *string // yes | no | nil (silent)
	PlusOne int
}

type Invitation struct {
	ID, EventID, EventTitle, TemplateID string
	LinkToken                           *string
	Guests                              []InvitationGuest
}

// FriendPair is the stored order of a friendship: a < b.
func FriendPair(x, y string) (string, string) {
	if x < y {
		return x, y
	}
	return y, x
}
