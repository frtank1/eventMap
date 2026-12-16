package persistent

import (
	"encoding/json"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

// Stored shapes of events.recurrence and events.area, as the Kotlin repository wrote them
// (kotlinx with encodeDefaults = true). Both servers read and write the same rows.
type recurrenceJSON struct {
	Weekdays []int  `json:"weekdays"`
	Until    string `json:"until"`
}

type entranceJSON struct {
	Lng  float64 `json:"lng"`
	Lat  float64 `json:"lat"`
	Name string  `json:"name"`
}

type areaJSON struct {
	Polygon   [][]float64    `json:"polygon"`
	Entrances []entranceJSON `json:"entrances"`
}

func storedJSON(v any) *string {
	var out any
	switch t := v.(type) {
	case *entity.Recurrence:
		if t == nil {
			return nil
		}
		w := recurrenceJSON{Weekdays: t.Weekdays, Until: t.Until}
		if w.Weekdays == nil {
			w.Weekdays = []int{}
		}
		out = w
	case *entity.Area:
		if t == nil {
			return nil
		}
		w := areaJSON{Polygon: t.Polygon, Entrances: []entranceJSON{}}
		if w.Polygon == nil {
			w.Polygon = [][]float64{}
		}
		for _, e := range t.Entrances {
			w.Entrances = append(w.Entrances, entranceJSON{e.Lng, e.Lat, e.Name})
		}
		out = w
	default:
		return nil
	}
	b, _ := json.Marshal(out)
	s := string(b)
	return &s
}

// A damaged stored value never breaks a listing: the field is simply not shown.
func parseRecurrence(s *string) *entity.Recurrence {
	if s == nil {
		return nil
	}
	var r struct {
		Weekdays *[]int  `json:"weekdays"`
		Until    *string `json:"until"`
	}
	if json.Unmarshal([]byte(*s), &r) != nil || r.Weekdays == nil || r.Until == nil {
		return nil
	}
	return &entity.Recurrence{Weekdays: *r.Weekdays, Until: *r.Until}
}

func parseArea(s *string) *entity.Area {
	if s == nil {
		return nil
	}
	var a struct {
		Polygon   *[][]float64 `json:"polygon"`
		Entrances []struct {
			Lng  *float64 `json:"lng"`
			Lat  *float64 `json:"lat"`
			Name string   `json:"name"`
		} `json:"entrances"`
	}
	if json.Unmarshal([]byte(*s), &a) != nil || a.Polygon == nil {
		return nil
	}
	out := &entity.Area{Polygon: *a.Polygon}
	for _, e := range a.Entrances {
		if e.Lng == nil || e.Lat == nil {
			return nil
		}
		out.Entrances = append(out.Entrances, entity.Entrance{Lng: *e.Lng, Lat: *e.Lat, Name: e.Name})
	}
	return out
}
