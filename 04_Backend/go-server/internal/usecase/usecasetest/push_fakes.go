package usecasetest

import (
	"context"
	"sync"
)

// Devices is an in-memory device-token store.
type Devices struct {
	mu    sync.Mutex
	Owner map[string]string // token → user
	Kind  map[string]string // token → platform
	order []string
}

func NewDevices() *Devices { return &Devices{Owner: map[string]string{}, Kind: map[string]string{}} }

func (d *Devices) Register(_ context.Context, userID, token, platform string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.Owner[token]; !ok {
		d.order = append(d.order, token)
	}
	d.Owner[token], d.Kind[token] = userID, platform
	return nil
}

func (d *Devices) TokensFor(_ context.Context, userID string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, t := range d.order {
		if d.Owner[t] == userID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (d *Devices) Delete(_ context.Context, token string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.Owner, token)
	delete(d.Kind, token)
	return nil
}

// Sent is one push a Pushes fake recorded.
type Sent struct{ User, Title, Body string }

// Pushes records pushes instead of sending them; Fail makes every send fail.
type Pushes struct {
	mu   sync.Mutex
	Log  []Sent
	Fail error
}

func (p *Pushes) SendToUser(_ context.Context, userID, title, body string, _ map[string]string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Fail != nil {
		return 0, p.Fail
	}
	p.Log = append(p.Log, Sent{userID, title, body})
	return 1, nil
}
