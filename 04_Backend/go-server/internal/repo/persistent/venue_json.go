package persistent

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

// Stored plan documents (venue_plans.draft_json/published_json, venue_revisions.document_json)
// in the Kotlin format: every field written, unknown fields refused.
type planPointDoc struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type planDoc struct {
	Width   float64        `json:"width"`
	Height  float64        `json:"height"`
	Outline []planPointDoc `json:"outline"`
}

type roomDoc struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Polygon []planPointDoc `json:"polygon"`
}

type floorDoc struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Order int       `json:"order"`
	Plan  *planDoc  `json:"plan"`
	Rooms []roomDoc `json:"rooms"`
}

type buildingDoc struct {
	SchemaVersion int        `json:"schemaVersion"`
	BuildingID    string     `json:"buildingId"`
	Revision      string     `json:"revision"`
	Name          string     `json:"name"`
	Floors        []floorDoc `json:"floors"`
}

func pts(in []entity.PlanPoint) []planPointDoc {
	out := make([]planPointDoc, 0, len(in))
	for _, p := range in {
		out = append(out, planPointDoc{p.X, p.Y})
	}
	return out
}

func encodeBuilding(b entity.VenueBuilding) string {
	d := buildingDoc{SchemaVersion: b.SchemaVersion, BuildingID: b.BuildingID, Revision: b.Revision, Name: b.Name, Floors: []floorDoc{}}
	for _, f := range b.Floors {
		fd := floorDoc{ID: f.ID, Name: f.Name, Order: f.Order, Rooms: []roomDoc{}}
		if f.Plan != nil {
			fd.Plan = &planDoc{f.Plan.Width, f.Plan.Height, pts(f.Plan.Outline)}
		}
		for _, r := range f.Rooms {
			fd.Rooms = append(fd.Rooms, roomDoc{r.ID, r.Name, pts(r.Polygon)})
		}
		d.Floors = append(d.Floors, fd)
	}
	b2, _ := json.Marshal(d)
	return string(b2)
}

func decodeBuilding(s string) (*entity.VenueBuilding, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.DisallowUnknownFields()
	d := buildingDoc{SchemaVersion: 1}
	if err := dec.Decode(&d); err != nil {
		return nil, errors.New("stored venue plan: invalid document")
	}
	b := &entity.VenueBuilding{SchemaVersion: d.SchemaVersion, BuildingID: d.BuildingID, Revision: d.Revision, Name: d.Name}
	for _, f := range d.Floors {
		fl := entity.VenueFloor{ID: f.ID, Name: f.Name, Order: f.Order}
		if f.Plan != nil {
			fl.Plan = &entity.VenuePlan{Width: f.Plan.Width, Height: f.Plan.Height}
			for _, p := range f.Plan.Outline {
				fl.Plan.Outline = append(fl.Plan.Outline, entity.PlanPoint{X: p.X, Y: p.Y})
			}
		}
		for _, r := range f.Rooms {
			room := entity.VenueRoom{ID: r.ID, Name: r.Name}
			for _, p := range r.Polygon {
				room.Polygon = append(room.Polygon, entity.PlanPoint{X: p.X, Y: p.Y})
			}
			fl.Rooms = append(fl.Rooms, room)
		}
		b.Floors = append(b.Floors, fl)
	}
	return b, nil
}
