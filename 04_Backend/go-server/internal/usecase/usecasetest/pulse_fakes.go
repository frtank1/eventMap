package usecasetest

import (
	"context"
	"sync"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// Pulse keeps pings, aggregates and anomalies in memory; Events feeds the aggregation.
type Pulse struct {
	mu    sync.Mutex
	Pings []struct {
		entity.Ping
		AtMs int64
	}
	Entries   map[string]entity.PulseEntry
	Anomalies map[string]*struct {
		entity.Anomaly
		EndedAtMs *int64
	}
	Events []entity.PulseEvent
}

func NewPulse() *Pulse {
	return &Pulse{Entries: map[string]entity.PulseEntry{}, Anomalies: map[string]*struct {
		entity.Anomaly
		EndedAtMs *int64
	}{}}
}

func (p *Pulse) AddPing(_ context.Context, hash string, lat, lng float64, at int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Pings = append(p.Pings, struct {
		entity.Ping
		AtMs int64
	}{entity.Ping{UserHash: hash, Lat: lat, Lng: lng}, at})
	return nil
}

func (p *Pulse) Aggregates(context.Context) ([]entity.PulseEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []entity.PulseEntry{}
	for _, e := range p.Entries {
		out = append(out, e)
	}
	return out, nil
}

func (p *Pulse) open() []entity.Anomaly {
	out := []entity.Anomaly{}
	for _, a := range p.Anomalies {
		if a.EndedAtMs == nil {
			out = append(out, a.Anomaly)
		}
	}
	return out
}

func (p *Pulse) OpenAnomalies(context.Context) ([]entity.Anomaly, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open(), nil
}

func (p *Pulse) Aggregate(_ context.Context, dropBefore, since int64, plan func(usecase.PulseSnapshot) usecase.PulsePlan, at int64) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := p.Pings[:0]
	var s usecase.PulseSnapshot
	for _, x := range p.Pings {
		if x.AtMs >= dropBefore {
			kept = append(kept, x)
		}
		if x.AtMs >= since {
			s.Pings = append(s.Pings, x.Ping)
		}
	}
	p.Pings = kept
	s.Events, s.Anomalies = p.Events, p.open()
	out := plan(s)
	for _, e := range out.Aggregates {
		p.Entries[e.EventID] = e
	}
	for _, a := range out.Open {
		p.Anomalies[a.ID] = &struct {
			entity.Anomaly
			EndedAtMs *int64
		}{a, nil}
	}
	for _, id := range out.Close {
		ended := at
		p.Anomalies[id].EndedAtMs = &ended
	}
	return true, nil
}
