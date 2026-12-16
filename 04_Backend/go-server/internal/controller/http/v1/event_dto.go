package v1

import "github.com/frtank1/eventmap/backend/internal/entity"

// Wire shapes (DTO), field for field and default for default as in the Kotlin Dto.kt.
// kdef = the Kotlin default: a field holding it is left out of the answer, as kotlinx did.

type LocationDto struct {
	Lat  float64 `json:"lat"`
	Lng  float64 `json:"lng"`
	Name string  `json:"name" kdef:""`
}

type PriceDto struct {
	Type     string `json:"type"`
	Amount   int    `json:"amount" kdef:"0"`
	Currency string `json:"currency" kdef:"KZT"`
}

type EventDto struct {
	ID                string         `json:"id"`
	Title             string         `json:"title"`
	Description       string         `json:"description"`
	Category          string         `json:"category"`
	Status            string         `json:"status"`
	StartAt           string         `json:"startAt"`
	EndAt             string         `json:"endAt"`
	Location          LocationDto    `json:"location"`
	Price             PriceDto       `json:"price"`
	GoingCount        int            `json:"goingCount"`
	LiveViewers       int            `json:"liveViewers"`
	RatingAvg         float64        `json:"ratingAvg"`
	RatingCount       int            `json:"ratingCount"`
	Cover             *string        `json:"cover" kdef:"null"`
	OrganizerID       string         `json:"organizerId" kdef:""`
	OrganizerName     string         `json:"organizerName" kdef:""`
	CommentsCount     int            `json:"commentsCount" kdef:"0"`
	Kind              string         `json:"kind" kdef:"planned"`
	SourceType        string         `json:"sourceType" kdef:"initiator"`
	Visibility        string         `json:"visibility" kdef:"public"`
	JoinPolicy        string         `json:"joinPolicy" kdef:"open"`
	Audience          string         `json:"audience" kdef:"everyone"`
	MinAge            *int           `json:"minAge" kdef:"null"`
	Capacity          *int           `json:"capacity" kdef:"null"`
	ExpiresAtMs       *int64         `json:"expiresAtMs" kdef:"null"`
	ConfirmationCount int            `json:"confirmationCount" kdef:"0"`
	InterestCount     int            `json:"interestCount" kdef:"0"`
	Venue             *VenueDto      `json:"venue" kdef:"null"`
	Presentation      string         `json:"presentation" kdef:"S"`
	Area              *AreaDto       `json:"area" kdef:"null"`
	Recurrence        *RecurrenceDto `json:"recurrence" kdef:"null"`
	SceneTemplate     *string        `json:"sceneTemplate" kdef:"null"`
	SceneParams       *string        `json:"sceneParams" kdef:"null"`
	SourceURL         *string        `json:"sourceUrl" kdef:"null"`
	SourceName        *string        `json:"sourceName" kdef:"null"`
}

func toEventDto(e *entity.Event) EventDto {
	org := ""
	if e.OrganizerID != nil {
		org = *e.OrganizerID
	}
	return EventDto{
		ID: e.ID, Title: e.Title, Description: e.Description, Category: e.Category, Status: e.Status,
		StartAt: e.StartAt, EndAt: e.EndAt,
		Location:   LocationDto{e.Location.Lat, e.Location.Lng, e.Location.Name},
		Price:      PriceDto{e.Price.Type, e.Price.Amount, e.Price.Currency},
		GoingCount: e.GoingCount, LiveViewers: e.LiveViewers, RatingAvg: e.RatingAvg, RatingCount: e.RatingCount,
		Cover: e.Cover, OrganizerID: org, OrganizerName: e.OrganizerName, CommentsCount: e.CommentsCount,
		Kind: e.Kind, SourceType: e.SourceType, Visibility: e.Visibility, JoinPolicy: e.JoinPolicy,
		Audience: e.Audience, MinAge: e.MinAge, Capacity: e.Capacity, ExpiresAtMs: e.ExpiresAtMs,
		ConfirmationCount: e.ConfirmationCount, InterestCount: e.InterestCount, Venue: venueDto(e.Venue),
		Presentation: e.Presentation, Area: areaDto(e.Area), Recurrence: recurrenceDto(e.Recurrence),
		SceneTemplate: e.SceneTemplate, SceneParams: e.SceneParams, SourceURL: e.SourceURL, SourceName: e.SourceName,
	}
}

// ToDtos never returns nil, so an empty list is written as [].
func toEventDtos(events []entity.Event) []EventDto {
	out := make([]EventDto, 0, len(events))
	for i := range events {
		out = append(out, toEventDto(&events[i]))
	}
	return out
}

type AdminEventDto struct {
	ID               string      `json:"id"`
	Title            string      `json:"title"`
	Description      string      `json:"description"`
	Category         string      `json:"category"`
	StartAt          string      `json:"startAt"`
	EndAt            string      `json:"endAt"`
	Location         LocationDto `json:"location"`
	Price            PriceDto    `json:"price"`
	SourceType       string      `json:"sourceType"`
	ModerationStatus string      `json:"moderationStatus"`
	CreatedAtMs      int64       `json:"createdAtMs"`
	SourceURL        *string     `json:"sourceUrl" kdef:"null"`
	SourceName       *string     `json:"sourceName" kdef:"null"`
	Contact          *string     `json:"contact" kdef:"null"`
	BuildingID       *string     `json:"buildingId" kdef:"null"`
	ReviewedAtMs     *int64      `json:"reviewedAtMs" kdef:"null"`
	RejectReason     *string     `json:"rejectReason" kdef:"null"`
}

func toAdminEventDto(e *entity.Event) AdminEventDto {
	var building *string
	if e.Venue != nil {
		b := e.Venue.BuildingID
		building = &b
	}
	return AdminEventDto{
		ID: e.ID, Title: e.Title, Description: e.Description, Category: e.Category,
		StartAt: e.StartAt, EndAt: e.EndAt,
		Location:   LocationDto{e.Location.Lat, e.Location.Lng, e.Location.Name},
		Price:      PriceDto{e.Price.Type, e.Price.Amount, e.Price.Currency},
		SourceType: e.SourceType, ModerationStatus: e.ModerationStatus, CreatedAtMs: e.CreatedAtMs,
		SourceURL: e.SourceURL, SourceName: e.SourceName, Contact: e.Contact, BuildingID: building,
		ReviewedAtMs: e.ReviewedAtMs, RejectReason: e.RejectReason,
	}
}

// CreateEventRequest is the body of POST /events and PATCH /events/{id}.
type CreateEventRequest struct {
	Title        *string `json:"title"`
	Description  string  `json:"description"`
	CoverMediaID *string `json:"coverMediaId"`
	Location     *struct {
		Lat  float64 `json:"lat"`
		Lng  float64 `json:"lng"`
		Name string  `json:"name"`
	} `json:"location"`
	StartAt      string    `json:"startAt"`
	EndAt        string    `json:"endAt"`
	Category     string    `json:"category"`
	Price        PriceIn   `json:"price"`
	Limit        *int      `json:"limit"`
	Kind         string    `json:"kind"`
	SourceType   string    `json:"sourceType"`
	Visibility   string    `json:"visibility"`
	JoinPolicy   string    `json:"joinPolicy"`
	Audience     string    `json:"audience"`
	MinAge       *int      `json:"minAge"`
	ExpiresAtMs  *int64    `json:"expiresAtMs"`
	ProofMediaID *string   `json:"proofMediaId"`
	Venue        *VenueDto `json:"venue"`
	ClearVenue   bool      `json:"clearVenue"`
	// V17. Absent (null) = an older client; PATCH then keeps the stored values.
	Presentation *string        `json:"presentation"`
	Area         *AreaDto       `json:"area"`
	Recurrence   *RecurrenceDto `json:"recurrence"`
	SourceURL    *string        `json:"sourceUrl"`
	SourceName   *string        `json:"sourceName"`
}

type PriceIn struct {
	Type     string `json:"type"`
	Amount   int    `json:"amount"`
	Currency string `json:"currency"`
}

func newCreateEventRequest() CreateEventRequest {
	return CreateEventRequest{
		Price: PriceIn{Type: "free", Currency: "KZT"}, Kind: "planned", SourceType: "initiator",
		Visibility: "public", JoinPolicy: "open", Audience: "everyone",
	}
}

// SendsV3: did the client send any V17 field? Older apps do not, and their edits must not wipe them.
func (r *CreateEventRequest) SendsV3() bool {
	return r.Presentation != nil || r.Area != nil || r.Recurrence != nil || r.SourceURL != nil || r.SourceName != nil
}

// SuggestEventRequest is the body of POST /events/suggestions. `website` is a bot trap.
type SuggestEventRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	StartAt     string `json:"startAt"`
	EndAt       string `json:"endAt"`
	Location    *struct {
		Lat  float64 `json:"lat"`
		Lng  float64 `json:"lng"`
		Name string  `json:"name"`
	} `json:"location"`
	BuildingID *string `json:"buildingId"`
	Price      PriceIn `json:"price"`
	SourceURL  *string `json:"sourceUrl"`
	Contact    *string `json:"contact"`
	Website    string  `json:"website"`
}

type StatusResponse struct {
	Status string `json:"status"`
}

// CuratedRowDto is one row of the curated list (02_Code/web/events.json format).
type CuratedRowDto struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Category    string   `json:"category"`
	Lat         *float64 `json:"lat"`
	Lng         *float64 `json:"lng"`
	StartAt     string   `json:"startAt"`
	EndAt       *string  `json:"endAt"`
	Place       string   `json:"place"`
	Address     string   `json:"address"`
	Price       string   `json:"price"`
	Description string   `json:"description"`
	URL         string   `json:"url"`
	Source      string   `json:"source"`
}

type ImportReportDto struct {
	Created int             `json:"created"`
	Updated int             `json:"updated"`
	Skipped []SkippedRowDto `json:"skipped"`
}

type SkippedRowDto struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type VenueDto struct {
	BuildingID string  `json:"buildingId"`
	FloorID    *string `json:"floorId" kdef:"null"`
	RoomID     *string `json:"roomId" kdef:"null"`
}

type RecurrenceDto struct {
	Weekdays []int  `json:"weekdays"`
	Until    string `json:"until"`
}

type AreaDto struct {
	Polygon   [][]float64   `json:"polygon"`
	Entrances []EntranceDto `json:"entrances" kdef:"[]"`
}

type EntranceDto struct {
	Lng  float64 `json:"lng"`
	Lat  float64 `json:"lat"`
	Name string  `json:"name" kdef:""`
}

func venueDto(v *entity.EventVenue) *VenueDto {
	if v == nil {
		return nil
	}
	return &VenueDto{v.BuildingID, v.FloorID, v.RoomID}
}

func (v *VenueDto) toEntity() *entity.EventVenue {
	if v == nil {
		return nil
	}
	return &entity.EventVenue{BuildingID: v.BuildingID, FloorID: v.FloorID, RoomID: v.RoomID}
}

func recurrenceDto(r *entity.Recurrence) *RecurrenceDto {
	if r == nil {
		return nil
	}
	return &RecurrenceDto{r.Weekdays, r.Until}
}

func (r *RecurrenceDto) toEntity() *entity.Recurrence {
	if r == nil {
		return nil
	}
	return &entity.Recurrence{Weekdays: r.Weekdays, Until: r.Until}
}

func areaDto(a *entity.Area) *AreaDto {
	if a == nil {
		return nil
	}
	out := &AreaDto{Polygon: a.Polygon}
	for _, e := range a.Entrances {
		out.Entrances = append(out.Entrances, EntranceDto(e))
	}
	return out
}

func (a *AreaDto) toEntity() *entity.Area {
	if a == nil {
		return nil
	}
	out := &entity.Area{Polygon: a.Polygon}
	for _, e := range a.Entrances {
		out.Entrances = append(out.Entrances, entity.Entrance(e))
	}
	return out
}
