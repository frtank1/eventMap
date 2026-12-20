// Package webapi: adapters that call other services over HTTP.
package webapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

func unavailable(status int) error {
	return fmt.Errorf("%w: map data service answered %d", usecase.ErrCatalogUnavailable, status)
}

// Venues is core's view of buildings when the map-data service runs separately (MAPDATA_URL):
// GET {base}/venues/{id}, cached for a minute.
type Venues struct {
	Base   string
	TTL    time.Duration
	Client *http.Client
	Now    func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at time.Time
	b  *entity.VenueBuilding
}

var _ usecase.VenueCatalog = (*Venues)(nil)

func NewVenues(base string) *Venues {
	return &Venues{Base: base, TTL: time.Minute, Client: &http.Client{Timeout: 5 * time.Second}, Now: time.Now, cache: map[string]cached{}}
}

type point struct{ X, Y float64 }

type doc struct {
	SchemaVersion *int   `json:"schemaVersion"`
	BuildingID    string `json:"buildingId"`
	Revision      string `json:"revision"`
	Name          string `json:"name"`
	Floors        []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Order int    `json:"order"`
		Plan  *struct {
			Width   float64 `json:"width"`
			Height  float64 `json:"height"`
			Outline []point `json:"outline"`
		} `json:"plan"`
		Rooms []struct {
			ID      string  `json:"id"`
			Name    string  `json:"name"`
			Polygon []point `json:"polygon"`
		} `json:"rooms"`
	} `json:"floors"`
}

func conv(ps []point) []entity.PlanPoint {
	var out []entity.PlanPoint
	for _, p := range ps {
		out = append(out, entity.PlanPoint{X: p.X, Y: p.Y})
	}
	return out
}

func (v *Venues) Building(ctx context.Context, id string) (*entity.VenueBuilding, error) {
	if !entity.ValidBuildingID(id) {
		return nil, nil
	}
	v.mu.Lock()
	if c, ok := v.cache[id]; ok && v.Now().Sub(c.at) < v.TTL {
		v.mu.Unlock()
		return c.b, nil
	}
	v.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.Base+"/venues/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.Client.Do(req)
	if err != nil {
		return nil, unavailable(0)
	}
	defer func() { _ = resp.Body.Close() }()
	var b *entity.VenueBuilding
	switch resp.StatusCode {
	case 200:
		var d doc
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, unavailable(200)
		}
		if d.BuildingID == id {
			b = &entity.VenueBuilding{SchemaVersion: 1, BuildingID: d.BuildingID, Revision: d.Revision, Name: d.Name}
			if d.SchemaVersion != nil {
				b.SchemaVersion = *d.SchemaVersion
			}
			for _, f := range d.Floors {
				fl := entity.VenueFloor{ID: f.ID, Name: f.Name, Order: f.Order}
				if f.Plan != nil {
					fl.Plan = &entity.VenuePlan{Width: f.Plan.Width, Height: f.Plan.Height, Outline: conv(f.Plan.Outline)}
				}
				for _, r := range f.Rooms {
					fl.Rooms = append(fl.Rooms, entity.VenueRoom{ID: r.ID, Name: r.Name, Polygon: conv(r.Polygon)})
				}
				b.Floors = append(b.Floors, fl)
			}
		}
	case 404:
	default:
		return nil, unavailable(resp.StatusCode)
	}
	v.mu.Lock()
	v.cache[id] = cached{v.Now(), b}
	v.mu.Unlock()
	return b, nil
}
