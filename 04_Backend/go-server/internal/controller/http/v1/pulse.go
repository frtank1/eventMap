package v1

import (
	"net/http"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/usecase/pulse"
)

// Pulse: the public live map aggregates and the opt-in ping.
type Pulse struct{ UC *pulse.UseCase }

type PulseEventDto struct {
	EventID  string  `json:"eventId"`
	Glow     float32 `json:"glow"`
	Crowd10m int     `json:"crowd10m"`
	Viewers  int     `json:"viewers"`
}

type AnomalyDto struct {
	ID          string  `json:"id"`
	Lat         float64 `json:"lat"`
	Lng         float64 `json:"lng"`
	UserCount   int     `json:"userCount"`
	StartedAtMs int64   `json:"startedAtMs"`
}

type PulseResponse struct {
	Events    []PulseEventDto `json:"events"`
	Anomalies []AnomalyDto    `json:"anomalies"`
}

func (h *Pulse) Get(w http.ResponseWriter, r *http.Request) {
	entries, anomalies, err := h.UC.Pulse(r.Context(), lenientBbox(r.URL.Query().Get("bbox")))
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	out := PulseResponse{Events: make([]PulseEventDto, len(entries)), Anomalies: make([]AnomalyDto, len(anomalies))}
	for i, e := range entries {
		out.Events[i] = PulseEventDto(e)
	}
	for i, a := range anomalies {
		out.Anomalies[i] = AnomalyDto(a)
	}
	httpx.JSON(w, 200, out)
}

// Ping: the client sends it only while the analytics toggle is on.
func (h *Pulse) Ping(w http.ResponseWriter, r *http.Request) {
	uid, good := userOf(w, r)
	if !good {
		return
	}
	var body struct{ Lat, Lng *float64 }
	if httpx.Decode(r, jsonBodyLimit, &body) != nil || body.Lat == nil || body.Lng == nil {
		badRequest(w)
		return
	}
	if err := h.UC.RecordPing(r.Context(), uid, *body.Lat, *body.Lng); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
