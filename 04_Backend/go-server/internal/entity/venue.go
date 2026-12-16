package entity

import (
	"math"

	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// VenueBuilding is a building plan: floors with an outline and rooms. Bounded, inert vectors only:
// no downloaded code, image URL, WebView markup or arbitrary paths.
type VenueBuilding struct {
	SchemaVersion int
	BuildingID    string
	Revision      string
	Name          string
	Floors        []VenueFloor
}

type VenueFloor struct {
	ID    string
	Name  string
	Order int
	Plan  *VenuePlan
	Rooms []VenueRoom
}

type VenuePlan struct {
	Width, Height float64
	Outline       []PlanPoint
}

type VenueRoom struct {
	ID      string
	Name    string
	Polygon []PlanPoint
}

type PlanPoint struct{ X, Y float64 }

var (
	buildingIDRe = textx.MustFull(`landmark:[a-z][a-z0-9-]{0,63}|osm:(way|relation):[1-9][0-9]{0,19}`)
	partIDRe     = textx.MustFull(`[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}`)
)

func ValidBuildingID(id string) bool { return textx.Full(buildingIDRe, id) }
func ValidPartID(id string) bool     { return textx.Full(partIDRe, id) }

func validVenueText(s string) bool {
	if textx.IsBlank(s) || textx.Len16(s) > 120 {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// StructureValid: ids are well formed and a room is never given without its floor.
func (v *EventVenue) StructureValid() bool {
	return ValidBuildingID(v.BuildingID) &&
		(v.FloorID == nil || ValidPartID(*v.FloorID)) &&
		(v.RoomID == nil || (v.FloorID != nil && ValidPartID(*v.RoomID)))
}

func finite2(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// IsValid applies the plan limits: 32 floors, 1000 rooms, 20 000 vertices, contours inside the plan.
func (b *VenueBuilding) IsValid() bool {
	if b.SchemaVersion != 1 || !ValidBuildingID(b.BuildingID) || !validVenueText(b.Name) ||
		!ValidPartID(b.Revision) || len(b.Floors) > 32 {
		return false
	}
	floorIDs, rooms := map[string]bool{}, 0
	for _, f := range b.Floors {
		if floorIDs[f.ID] {
			return false
		}
		floorIDs[f.ID] = true
		rooms += len(f.Rooms)
	}
	if rooms > 1000 {
		return false
	}
	vertices := 0
	for _, f := range b.Floors {
		if !ValidPartID(f.ID) || !validVenueText(f.Name) || f.Order < -100 || f.Order > 200 || len(f.Rooms) > 200 {
			return false
		}
		roomIDs := map[string]bool{}
		for _, r := range f.Rooms {
			if roomIDs[r.ID] {
				return false
			}
			roomIDs[r.ID] = true
		}
		p := f.Plan
		if p != nil && (!finite2(p.Width) || !finite2(p.Height) || p.Width < 1 || p.Width > 10000 || p.Height < 1 || p.Height > 10000) {
			return false
		}
		validPolygon := func(pts []PlanPoint) bool {
			vertices += len(pts)
			if vertices > 20000 {
				return false
			}
			if len(pts) == 0 {
				return true
			}
			if p == nil || len(pts) < 3 || len(pts) > 256 {
				return false
			}
			area := 0.0
			for i, a := range pts {
				if !finite2(a.X) || !finite2(a.Y) || a.X < 0 || a.X > p.Width || a.Y < 0 || a.Y > p.Height {
					return false
				}
				c := pts[(i+1)%len(pts)]
				area += a.X*c.Y - c.X*a.Y
			}
			return math.Abs(area) > .0001
		}
		if p != nil && !validPolygon(p.Outline) {
			return false
		}
		for _, r := range f.Rooms {
			if !ValidPartID(r.ID) || !validVenueText(r.Name) || !validPolygon(r.Polygon) {
				return false
			}
		}
	}
	return true
}

// Accepts: the building has the referenced floor and room.
func (b *VenueBuilding) Accepts(v *EventVenue) bool {
	if !v.StructureValid() || v.BuildingID != b.BuildingID {
		return false
	}
	if v.FloorID == nil {
		return true
	}
	for _, f := range b.Floors {
		if f.ID != *v.FloorID {
			continue
		}
		if v.RoomID == nil {
			return true
		}
		for _, r := range f.Rooms {
			if r.ID == *v.RoomID {
				return true
			}
		}
	}
	return false
}

// RemovesPublishedIDs: publishing must keep every floor and room id already published,
// or events that reference them would break.
func RemovesPublishedIDs(old, next *VenueBuilding) bool {
	for _, f := range old.Floors {
		var nf *VenueFloor
		for i := range next.Floors {
			if next.Floors[i].ID == f.ID {
				nf = &next.Floors[i]
			}
		}
		if nf == nil {
			return true
		}
		for _, r := range f.Rooms {
			found := false
			for _, nr := range nf.Rooms {
				if nr.ID == r.ID {
					found = true
				}
			}
			if !found {
				return true
			}
		}
	}
	return false
}

// MapReport: a visitor's note that the map is wrong here.
type MapReport struct {
	ID           string
	Kind         string
	Lat, Lng     float64
	BuildingID   *string
	PlaceTitle   string
	ShownAddress string
	Comment      string
	Contact      *string
	DataRelease  string
	Status       string
	Resolution   *string
	ResolvedAtMs *int64
	CreatedAtMs  int64
}

var (
	MapReportKinds    = set("wrong_address", "missing_building", "demolished", "new_building", "wrong_entrance", "other")
	MapReportStatuses = set("open", "fixed", "rejected")
)

// DistanceMeters: equirectangular distance, enough for 15 m duplicates.
func DistanceMeters(lat, lng, toLat, toLng float64) float64 {
	return math.Hypot((toLng-lng)*111_320.0*math.Cos(lat*math.Pi/180), (toLat-lat)*111_320.0)
}

// VenueSummary is one line of the plan editor's list.
type VenueSummary struct {
	BuildingID string
	Name       string
	Version    int64
}

type VenueRevision struct {
	Revision      string
	PublishedAtMs int64
}

// VenueEditState: the draft being edited, the published plan and recent publications.
type VenueEditState struct {
	Version   int64
	Draft     VenueBuilding
	Published *VenueBuilding
	History   []VenueRevision
}

// VenueEditError is a refusal the editor shows as is (code + message).
type VenueEditError struct{ Code, Message string }

func (e *VenueEditError) Error() string { return e.Code + ": " + e.Message }

var (
	ErrVenueConflict = &VenueEditError{"VERSION_CONFLICT", "План уже изменён. Загрузите актуальную версию; ваши изменения не сохранены."}
	ErrVenueMissing  = &VenueEditError{"NOT_FOUND", "Здание или сохранённый черновик не найдены"}
)
