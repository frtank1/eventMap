package v1

import "github.com/frtank1/eventmap/backend/internal/entity"

// Plan documents. Defaults (kdef) are left out of /venues/{id}; the plan editor writes every field.
type PlanPointDto struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type VenuePlanDto struct {
	Width   float64        `json:"width"`
	Height  float64        `json:"height"`
	Outline []PlanPointDto `json:"outline" kdef:"[]"`
}

type VenueRoomDto struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Polygon []PlanPointDto `json:"polygon" kdef:"[]"`
}

type VenueFloorDto struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Order int            `json:"order"`
	Plan  *VenuePlanDto  `json:"plan" kdef:"null"`
	Rooms []VenueRoomDto `json:"rooms" kdef:"[]"`
}

type VenueBuildingDto struct {
	SchemaVersion int             `json:"schemaVersion" kdef:"1"`
	BuildingID    string          `json:"buildingId"`
	Revision      string          `json:"revision"`
	Name          string          `json:"name"`
	Floors        []VenueFloorDto `json:"floors" kdef:"[]"`
}

type VenueSummaryDto struct {
	BuildingID string `json:"buildingId"`
	Name       string `json:"name"`
	Version    int64  `json:"version"`
}

type VenueRevisionDto struct {
	Revision      string `json:"revision"`
	PublishedAtMs int64  `json:"publishedAtMs"`
}

type VenueEditStateDto struct {
	Version   int64              `json:"version"`
	Draft     VenueBuildingDto   `json:"draft"`
	Published *VenueBuildingDto  `json:"published"`
	History   []VenueRevisionDto `json:"history" kdef:"[]"`
}

func pointsDto(in []entity.PlanPoint) []PlanPointDto {
	out := make([]PlanPointDto, 0, len(in))
	for _, p := range in {
		out = append(out, PlanPointDto{p.X, p.Y})
	}
	return out
}

func buildingDto(b *entity.VenueBuilding) *VenueBuildingDto {
	if b == nil {
		return nil
	}
	out := &VenueBuildingDto{SchemaVersion: b.SchemaVersion, BuildingID: b.BuildingID, Revision: b.Revision, Name: b.Name, Floors: []VenueFloorDto{}}
	for _, f := range b.Floors {
		fd := VenueFloorDto{ID: f.ID, Name: f.Name, Order: f.Order, Rooms: []VenueRoomDto{}}
		if f.Plan != nil {
			fd.Plan = &VenuePlanDto{f.Plan.Width, f.Plan.Height, pointsDto(f.Plan.Outline)}
		}
		for _, r := range f.Rooms {
			fd.Rooms = append(fd.Rooms, VenueRoomDto{r.ID, r.Name, pointsDto(r.Polygon)})
		}
		out.Floors = append(out.Floors, fd)
	}
	return out
}

func editStateDto(s *entity.VenueEditState) *VenueEditStateDto {
	if s == nil {
		return nil
	}
	out := &VenueEditStateDto{Version: s.Version, Draft: *buildingDto(&s.Draft), Published: buildingDto(s.Published), History: []VenueRevisionDto{}}
	for _, h := range s.History {
		out.History = append(out.History, VenueRevisionDto(h))
	}
	return out
}

// Plan editor input: required fields are pointers, so a missing one is refused like kotlinx did.
type pointIn struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

type buildingIn struct {
	SchemaVersion *int    `json:"schemaVersion"`
	BuildingID    *string `json:"buildingId"`
	Revision      *string `json:"revision"`
	Name          *string `json:"name"`
	Floors        []struct {
		ID    *string `json:"id"`
		Name  *string `json:"name"`
		Order *int    `json:"order"`
		Plan  *struct {
			Width   *float64  `json:"width"`
			Height  *float64  `json:"height"`
			Outline []pointIn `json:"outline"`
		} `json:"plan"`
		Rooms []struct {
			ID      *string   `json:"id"`
			Name    *string   `json:"name"`
			Polygon []pointIn `json:"polygon"`
		} `json:"rooms"`
	} `json:"floors"`
}

func pointsOK(ps []pointIn) bool {
	for _, p := range ps {
		if p.X == nil || p.Y == nil {
			return false
		}
	}
	return true
}

func (b *buildingIn) complete() bool {
	if b == nil || b.BuildingID == nil || b.Revision == nil || b.Name == nil {
		return false
	}
	for _, f := range b.Floors {
		if f.ID == nil || f.Name == nil || f.Order == nil {
			return false
		}
		if f.Plan != nil && (f.Plan.Width == nil || f.Plan.Height == nil || !pointsOK(f.Plan.Outline)) {
			return false
		}
		for _, r := range f.Rooms {
			if r.ID == nil || r.Name == nil || !pointsOK(r.Polygon) {
				return false
			}
		}
	}
	return true
}

func pointsIn(ps []pointIn) []entity.PlanPoint {
	var out []entity.PlanPoint
	for _, p := range ps {
		out = append(out, entity.PlanPoint{X: *p.X, Y: *p.Y})
	}
	return out
}

func (b *buildingIn) toEntity() entity.VenueBuilding {
	out := entity.VenueBuilding{SchemaVersion: 1, BuildingID: *b.BuildingID, Revision: *b.Revision, Name: *b.Name}
	if b.SchemaVersion != nil {
		out.SchemaVersion = *b.SchemaVersion
	}
	for _, f := range b.Floors {
		fl := entity.VenueFloor{ID: *f.ID, Name: *f.Name, Order: *f.Order}
		if f.Plan != nil {
			fl.Plan = &entity.VenuePlan{Width: *f.Plan.Width, Height: *f.Plan.Height, Outline: pointsIn(f.Plan.Outline)}
		}
		for _, r := range f.Rooms {
			fl.Rooms = append(fl.Rooms, entity.VenueRoom{ID: *r.ID, Name: *r.Name, Polygon: pointsIn(r.Polygon)})
		}
		out.Floors = append(out.Floors, fl)
	}
	return out
}

type saveVenueRequest struct {
	ExpectedVersion *int64      `json:"expectedVersion"`
	Building        *buildingIn `json:"building"`
}

func (s *saveVenueRequest) complete() bool { return s.ExpectedVersion != nil && s.Building.complete() }

type publishVenueRequest struct {
	ExpectedVersion *int64 `json:"expectedVersion"`
}

func (p *publishVenueRequest) complete() bool { return p.ExpectedVersion != nil }

// «Неточность на карте». `website` is a bot trap: people never see that field.
type mapReportRequest struct {
	Kind         string   `json:"kind"`
	Lat          *float64 `json:"lat"`
	Lng          *float64 `json:"lng"`
	BuildingID   *string  `json:"buildingId"`
	PlaceTitle   string   `json:"placeTitle"`
	ShownAddress string   `json:"shownAddress"`
	Comment      string   `json:"comment"`
	Contact      *string  `json:"contact"`
	DataRelease  string   `json:"dataRelease"`
	Website      string   `json:"website"`
}

type AdminMapReportDto struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind"`
	Lat          float64 `json:"lat"`
	Lng          float64 `json:"lng"`
	BuildingID   *string `json:"buildingId" kdef:"null"`
	PlaceTitle   string  `json:"placeTitle"`
	ShownAddress string  `json:"shownAddress"`
	Comment      string  `json:"comment"`
	Contact      *string `json:"contact" kdef:"null"`
	DataRelease  string  `json:"dataRelease"`
	Status       string  `json:"status"`
	Resolution   *string `json:"resolution" kdef:"null"`
	ResolvedAtMs *int64  `json:"resolvedAtMs" kdef:"null"`
	CreatedAtMs  int64   `json:"createdAtMs"`
}

func adminReportDto(m *entity.MapReport) AdminMapReportDto {
	return AdminMapReportDto{m.ID, m.Kind, m.Lat, m.Lng, m.BuildingID, m.PlaceTitle, m.ShownAddress, m.Comment,
		m.Contact, m.DataRelease, m.Status, m.Resolution, m.ResolvedAtMs, m.CreatedAtMs}
}
