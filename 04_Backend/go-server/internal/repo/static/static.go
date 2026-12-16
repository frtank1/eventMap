// Package static: reviewed public data deployed atomically with the server — the 3D world
// content, the default venue catalog and the admin console. Never user-supplied file paths.
package static

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

//go:embed all:data
var data embed.FS

// World is /world content (manifest.json, places-manifest.json, assets/<sha256>.json).
func World() fs.FS { s, _ := fs.Sub(data, "data/world"); return s }

// Admin is the admin console (index.html, console.js, editor.js, editor.css).
func Admin() fs.FS { s, _ := fs.Sub(data, "data/admin"); return s }

// Venues is the default catalog: landmarks of the world manifest plus reviewed plans.
type Venues struct {
	byID map[string]entity.VenueBuilding
}

var _ usecase.VenueDefaults = (*Venues)(nil)

type point struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

type building struct {
	SchemaVersion *int    `json:"schemaVersion"`
	BuildingID    *string `json:"buildingId"`
	Revision      *string `json:"revision"`
	Name          *string `json:"name"`
	Floors        []struct {
		ID    *string `json:"id"`
		Name  *string `json:"name"`
		Order *int    `json:"order"`
		Plan  *struct {
			Width   *float64 `json:"width"`
			Height  *float64 `json:"height"`
			Outline []point  `json:"outline"`
		} `json:"plan"`
		Rooms []struct {
			ID      *string `json:"id"`
			Name    *string `json:"name"`
			Polygon []point `json:"polygon"`
		} `json:"rooms"`
	} `json:"floors"`
}

var errBad = errors.New("venue catalog: invalid")

func pts(in []point) ([]entity.PlanPoint, error) {
	var out []entity.PlanPoint
	for _, p := range in {
		if p.X == nil || p.Y == nil {
			return nil, errBad
		}
		out = append(out, entity.PlanPoint{X: *p.X, Y: *p.Y})
	}
	return out, nil
}

func (b building) toEntity() (entity.VenueBuilding, error) {
	if b.BuildingID == nil || b.Revision == nil || b.Name == nil {
		return entity.VenueBuilding{}, errBad
	}
	out := entity.VenueBuilding{SchemaVersion: 1, BuildingID: *b.BuildingID, Revision: *b.Revision, Name: *b.Name}
	if b.SchemaVersion != nil {
		out.SchemaVersion = *b.SchemaVersion
	}
	for _, f := range b.Floors {
		if f.ID == nil || f.Name == nil || f.Order == nil {
			return out, errBad
		}
		fl := entity.VenueFloor{ID: *f.ID, Name: *f.Name, Order: *f.Order}
		if f.Plan != nil {
			if f.Plan.Width == nil || f.Plan.Height == nil {
				return out, errBad
			}
			o, err := pts(f.Plan.Outline)
			if err != nil {
				return out, err
			}
			fl.Plan = &entity.VenuePlan{Width: *f.Plan.Width, Height: *f.Plan.Height, Outline: o}
		}
		for _, r := range f.Rooms {
			if r.ID == nil || r.Name == nil {
				return out, errBad
			}
			p, err := pts(r.Polygon)
			if err != nil {
				return out, err
			}
			fl.Rooms = append(fl.Rooms, entity.VenueRoom{ID: *r.ID, Name: *r.Name, Polygon: p})
		}
		out.Floors = append(out.Floors, fl)
	}
	return out, nil
}

// LoadVenues reads the embedded catalog. It fails at start rather than serving a broken catalog.
func LoadVenues() (*Venues, error) {
	raw, err := fs.ReadFile(data, "data/venues/catalog.json")
	if err != nil {
		return nil, fmt.Errorf("venue catalog: %w (run `make assets`)", err)
	}
	if len(raw) > 8*1024*1024 {
		return nil, errors.New("venue catalog too large")
	}
	var pack struct {
		SchemaVersion *int       `json:"schemaVersion"`
		Buildings     []building `json:"buildings"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pack); err != nil || pack.SchemaVersion == nil || *pack.SchemaVersion != 1 || len(pack.Buildings) > 500 {
		return nil, errBad
	}
	world, err := fs.ReadFile(data, "data/world/manifest.json")
	if err != nil {
		return nil, fmt.Errorf("world manifest: %w", err)
	}
	var manifest struct {
		Models []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"models"`
	}
	if err := json.Unmarshal(world, &manifest); err != nil || manifest.Models == nil {
		return nil, errors.New("world manifest: invalid")
	}
	v := &Venues{byID: map[string]entity.VenueBuilding{}}
	for _, m := range manifest.Models {
		b := entity.VenueBuilding{SchemaVersion: 1, BuildingID: "landmark:" + m.ID, Revision: "unmapped-1", Name: m.Title}
		if !b.IsValid() {
			return nil, fmt.Errorf("world manifest: landmark %q is not a valid venue", m.ID)
		}
		v.byID[b.BuildingID] = b
	}
	seen := map[string]bool{}
	for _, raw := range pack.Buildings {
		b, err := raw.toEntity()
		if err != nil || !b.IsValid() || seen[b.BuildingID] {
			return nil, errBad
		}
		seen[b.BuildingID] = true
		v.byID[b.BuildingID] = b
	}
	return v, nil
}

func (v *Venues) Building(id string) *entity.VenueBuilding {
	if !entity.ValidBuildingID(id) {
		return nil
	}
	if b, ok := v.byID[id]; ok {
		return &b
	}
	if strings.HasPrefix(id, "osm:") {
		return &entity.VenueBuilding{SchemaVersion: 1, BuildingID: id, Revision: "unmapped-1", Name: "Здание"}
	}
	return nil
}

func (v *Venues) All() []entity.VenueBuilding {
	out := make([]entity.VenueBuilding, 0, len(v.byID))
	for _, b := range v.byID {
		out = append(out, b)
	}
	return out
}
