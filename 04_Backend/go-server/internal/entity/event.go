// Package entity is the domain: plain types and their rules. It imports nothing from the
// outer layers (no SQL, no HTTP, no JSON tags).
package entity

type GeoPoint struct {
	Lat, Lng float64
	Name     string
}

type Money struct {
	Type     string
	Amount   int
	Currency string
}

// EventVenue is a building, floor and room reference.
type EventVenue struct {
	BuildingID string
	FloorID    *string
	RoomID     *string
}

func (v *EventVenue) Equal(o *EventVenue) bool {
	if v == nil || o == nil {
		return v == nil && o == nil
	}
	return v.BuildingID == o.BuildingID && eqPtr(v.FloorID, o.FloorID) && eqPtr(v.RoomID, o.RoomID)
}

func eqPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Recurrence: ISO weekdays (1 = Monday) at the event's time of day, until an Astana date.
type Recurrence struct {
	Weekdays []int
	Until    string
}

// Area: territory polygon of [lng, lat] pairs and named entrances.
type Area struct {
	Polygon   [][]float64
	Entrances []Entrance
}

type Entrance struct {
	Lng  float64
	Lat  float64
	Name string
}

// Event is the domain event, with the Kotlin defaults set by NewEvent.
type Event struct {
	ID                string
	Title             string
	Description       string
	Category          string
	Status            string
	StartAt, EndAt    string
	Location          GeoPoint
	Price             Money
	GoingCount        int
	LiveViewers       int
	RatingAvg         float64
	RatingCount       int
	CommentsCount     int
	Cover             *string
	OrganizerID       *string
	OrganizerName     string
	Capacity          *int
	IsAdult           bool
	Visibility        string
	GeoRadiusM        int
	Kind              string
	SourceType        string
	JoinPolicy        string
	Audience          string
	MinAge            *int
	ExpiresAtMs       *int64
	ProofMediaID      *string
	ConfirmationCount int
	InterestCount     int
	Venue             *EventVenue
	ModerationStatus  string
	ReviewedBy        *string
	ReviewedAtMs      *int64
	RejectReason      *string
	CreatedAtMs       int64
	Recurrence        *Recurrence
	Area              *Area
	Presentation      string
	SceneTemplate     *string
	SceneParams       *string
	SourceURL         *string
	SourceName        *string
	Contact           *string
	ExternalID        *string
}

// NewEvent returns an event with the Kotlin data-class defaults.
func NewEvent() Event {
	return Event{
		Status: "soon", Price: Money{Type: "free", Currency: "KZT"},
		Visibility: "public", GeoRadiusM: 300, Kind: "planned", SourceType: "initiator",
		JoinPolicy: "open", Audience: "everyone", ModerationStatus: "published", Presentation: "S",
	}
}

// EventQuery: filters of the public map listing.
type EventQuery struct {
	Bbox       *[4]float64 // swLat, swLng, neLat, neLng
	Categories []string
	PriceType  *string
	BuildingID *string
}

// CuratedRow is one row of the editorial list (the format of 02_Code/web/events.json).
type CuratedRow struct {
	ID, Title, Category string
	Lat, Lng            float64
	StartAt, EndAt      string
	Place, Address      string
	Price, Description  string
	URL, Source         string
}

type ImportReport struct {
	Created, Updated int
	Skipped          []SkippedRow
}

type SkippedRow struct{ ID, Reason string }
