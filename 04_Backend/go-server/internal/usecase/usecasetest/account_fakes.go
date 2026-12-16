package usecasetest

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// ---------- event lists on the Events fake ----------

var _ usecase.EventLists = (*Events)(nil)

func (f *Events) ByIDs(_ context.Context, ids []string) ([]entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []entity.Event{}
	for _, id := range ids {
		if e, ok := f.rows[id]; ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *Events) ByOrganizers(_ context.Context, organizerIDs []string, limit int) ([]entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := map[string]bool{}
	for _, id := range organizerIDs {
		want[id] = true
	}
	out := []entity.Event{}
	for _, e := range f.all() {
		if e.OrganizerID != nil && want[*e.OrganizerID] && len(out) < limit {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartAt < out[j].StartAt })
	return out, nil
}

func (f *Events) SearchText(_ context.Context, text string, limit int) ([]entity.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []entity.Event{}
	for _, e := range f.all() {
		if strings.Contains(strings.ToLower(e.Title), strings.ToLower(text)) && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *Events) CategoriesLike(_ context.Context, text string, limit int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[string]bool{}
	out := []string{}
	for _, e := range f.all() {
		if strings.Contains(strings.ToLower(e.Category), strings.ToLower(text)) && !seen[e.Category] && len(out) < limit {
			seen[e.Category] = true
			out = append(out, e.Category)
		}
	}
	return out, nil
}

// ---------- accounts ----------

// Accounts is one in-memory store behind every account port; the views mirror the adapter.
type Accounts struct {
	mu          sync.Mutex
	seq         int
	Users       map[string]entity.User
	Tokens      map[string]entity.RefreshToken
	Orgs        map[string]entity.Organizer
	Subs        map[string]map[string]bool // user → organizers
	Requests    map[string]struct{ Target, From, Status string }
	Notes       []entity.Notification
	Ratings     map[string]entity.EventRating // event|user
	Marks       map[string]string             // user|event → type
	BusinessOf  map[string]string
	EventExists func(id string) bool
	Now         func() time.Time
}

func NewAccounts() *Accounts {
	return &Accounts{Users: map[string]entity.User{}, Tokens: map[string]entity.RefreshToken{}, Orgs: map[string]entity.Organizer{},
		Subs: map[string]map[string]bool{}, Requests: map[string]struct{ Target, From, Status string }{},
		Ratings: map[string]entity.EventRating{}, Marks: map[string]string{}, BusinessOf: map[string]string{},
		EventExists: func(string) bool { return true }, Now: time.Now}
}

func (a *Accounts) next() string {
	a.seq++
	return "u" + strconv.Itoa(a.seq)
}

var _ usecase.UserRepo = (*Accounts)(nil)

func (a *Accounts) ByEmail(_ context.Context, email string) (*entity.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range a.Users {
		if u.Email == email {
			return &u, nil
		}
	}
	return nil, nil
}

func (a *Accounts) ByID(_ context.Context, id string) (*entity.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if u, ok := a.Users[id]; ok {
		return &u, nil
	}
	return nil, nil
}

func (a *Accounts) ByIDs(_ context.Context, ids []string) ([]entity.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []entity.User{}
	for _, id := range ids {
		if u, ok := a.Users[id]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

func (a *Accounts) Create(_ context.Context, email, name, hash string) (entity.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	local, _, _ := strings.Cut(email, "@")
	u := entity.User{ID: a.next(), Email: email, Name: name, PasswordHash: hash, Username: local, Interests: []string{}}
	a.Users[u.ID] = u
	return u, nil
}

func (a *Accounts) SearchByName(_ context.Context, q string, limit int) ([]entity.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []entity.User{}
	for _, u := range a.Users {
		if (strings.Contains(strings.ToLower(u.Name), strings.ToLower(q)) || strings.Contains(strings.ToLower(u.Username), strings.ToLower(q))) && len(out) < limit {
			out = append(out, u)
		}
	}
	return out, nil
}

func (a *Accounts) UpdateProfile(_ context.Context, id string, name, bio *string) (*entity.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u, ok := a.Users[id]
	if !ok {
		return nil, nil
	}
	if name != nil {
		u.Name = *name
	}
	if bio != nil {
		u.Bio = *bio
	}
	a.Users[id] = u
	return &u, nil
}

func (a *Accounts) SaveInterests(_ context.Context, id string, interests []string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u, ok := a.Users[id]
	if ok {
		u.Interests = interests
		a.Users[id] = u
	}
	return ok, nil
}

// ---------- port views ----------

type (
	tokensView  struct{ *Accounts }
	orgsView    struct{ *Accounts }
	subsView    struct{ *Accounts }
	notesView   struct{ *Accounts }
	ratingsView struct{ *Accounts }
	marksView   struct{ *Accounts }
	bizView     struct{ *Accounts }
)

func (a *Accounts) RefreshTokens() usecase.RefreshTokenRepo { return tokensView{a} }
func (a *Accounts) Organizers() usecase.OrganizerRepo       { return orgsView{a} }
func (a *Accounts) Subscriptions() usecase.SubscriptionRepo { return subsView{a} }
func (a *Accounts) Notifications() usecase.NotificationRepo { return notesView{a} }
func (a *Accounts) RatingsRepo() usecase.RatingRepo         { return ratingsView{a} }
func (a *Accounts) Attendance() usecase.AttendanceRepo      { return marksView{a} }
func (a *Accounts) Business() usecase.BusinessStatus        { return bizView{a} }

func (v tokensView) Save(_ context.Context, hash, userID string, exp int64) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.Tokens[hash] = entity.RefreshToken{Hash: hash, UserID: userID, ExpiresAtMs: exp}
	return nil
}

func (v tokensView) Find(_ context.Context, hash string) (*entity.RefreshToken, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t, ok := v.Tokens[hash]; ok {
		return &t, nil
	}
	return nil, nil
}

func (v tokensView) Revoke(_ context.Context, hash string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t, ok := v.Tokens[hash]; ok {
		t.Revoked = true
		v.Tokens[hash] = t
	}
	return nil
}

func (v orgsView) ByID(_ context.Context, id string) (*entity.Organizer, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if o, ok := v.Orgs[id]; ok {
		return &o, nil
	}
	return nil, nil
}

func (v orgsView) SearchByName(_ context.Context, q string, limit int) ([]entity.Organizer, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Organizer{}
	for _, o := range v.Orgs {
		if strings.Contains(strings.ToLower(o.Name), strings.ToLower(q)) && len(out) < limit {
			out = append(out, o)
		}
	}
	return out, nil
}

func (v subsView) sync(org string) {
	n := 0
	for _, m := range v.Subs {
		if m[org] {
			n++
		}
	}
	if o, ok := v.Orgs[org]; ok {
		o.Subscribers = n
		v.Orgs[org] = o
	}
}

func (v subsView) Subscribe(_ context.Context, userID, org string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.Subs[userID] == nil {
		v.Subs[userID] = map[string]bool{}
	}
	if v.Subs[userID][org] {
		return false, nil
	}
	v.Subs[userID][org] = true
	v.sync(org)
	return true, nil
}

func (v subsView) Unsubscribe(_ context.Context, userID, org string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.Subs[userID], org)
	v.sync(org)
	return nil
}

func (v subsView) OrganizersOf(_ context.Context, userID string) ([]entity.Organizer, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Organizer{}
	for org := range v.Subs[userID] {
		o := v.Orgs[org]
		o.EventsCount = 0
		out = append(out, o)
	}
	return out, nil
}

func (v subsView) CountFor(_ context.Context, userID string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.Subs[userID]), nil
}

func (v subsView) OrganizerIDsOf(_ context.Context, userID string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []string{}
	for org := range v.Subs[userID] {
		out = append(out, org)
	}
	return out, nil
}

func (v subsView) RequestsFor(_ context.Context, userID string) ([]entity.SubscriptionRequest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.SubscriptionRequest{}
	for id, r := range v.Requests {
		if r.Target == userID && r.Status == "pending" {
			out = append(out, entity.SubscriptionRequest{ID: id, FromUserID: r.From, FromName: v.Users[r.From].Name})
		}
	}
	return out, nil
}

func (v subsView) RespondRequest(_ context.Context, id, target string, approve bool) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	r, ok := v.Requests[id]
	if !ok || r.Target != target || r.Status != "pending" {
		return false, nil
	}
	r.Status = "rejected"
	if approve {
		r.Status = "approved"
	}
	v.Requests[id] = r
	return true, nil
}

func (v notesView) Add(_ context.Context, userID, typ, text string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.Notes = append(v.Notes, entity.Notification{ID: v.next(), UserID: userID, Type: typ, Text: text, CreatedAtMs: v.Now().UnixMilli()})
	return nil
}

func (v notesView) ListFor(_ context.Context, userID string, limit int) ([]entity.Notification, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Notification{}
	for i := len(v.Notes) - 1; i >= 0 && len(out) < limit; i-- {
		if v.Notes[i].UserID == userID {
			out = append(out, v.Notes[i])
		}
	}
	return out, nil
}

func (v notesView) MarkAllRead(_ context.Context, userID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i := range v.Notes {
		if v.Notes[i].UserID == userID {
			v.Notes[i].Read = true
		}
	}
	return nil
}

func (v ratingsView) Rate(_ context.Context, eventID, userID string, value int, review string, tags []string) (*entity.EventRating, error) {
	if !v.EventExists(eventID) {
		return nil, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	key := eventID + "|" + userID
	r, ok := v.Ratings[key]
	if !ok {
		r.ID = v.next()
	}
	clean := []string{}
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" && len(clean) < 10 {
			clean = append(clean, t)
		}
	}
	r = entity.EventRating{ID: r.ID, EventID: eventID, UserID: userID, AuthorName: v.Users[userID].Name, Value: value,
		Review: review, Tags: clean, CreatedAtMs: v.Now().UnixMilli()}
	v.Ratings[key] = r
	return &r, nil
}

func (v ratingsView) ByEvent(_ context.Context, eventID string, limit int) ([]entity.EventRating, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.EventRating{}
	for _, r := range v.Ratings {
		if r.EventID == eventID && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (v marksView) Set(_ context.Context, userID, eventID, typ string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.Marks[userID+"|"+eventID] = typ
	return nil
}

func (v marksView) Remove(_ context.Context, userID, eventID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.Marks, userID+"|"+eventID)
	return nil
}

func (v marksView) Get(_ context.Context, userID, eventID string) (*entity.Attendance, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t, ok := v.Marks[userID+"|"+eventID]; ok {
		return &entity.Attendance{UserID: userID, EventID: eventID, Type: t}, nil
	}
	return nil, nil
}

func (v marksView) CountGoing(_ context.Context, eventID string) (int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var n int64
	for k, t := range v.Marks {
		if strings.HasSuffix(k, "|"+eventID) && t == "going" {
			n++
		}
	}
	return n, nil
}

func (v marksView) EventIDsOf(_ context.Context, userID, typ string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []string{}
	for k, t := range v.Marks {
		if u, e, _ := strings.Cut(k, "|"); u == userID && t == typ {
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (v marksView) UserIDsOf(_ context.Context, eventID, typ string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []string{}
	for k, t := range v.Marks {
		if u, e, _ := strings.Cut(k, "|"); e == eventID && t == typ {
			out = append(out, u)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (v bizView) StatusOf(_ context.Context, userID string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.BusinessOf[userID], nil
}

// PlainPasswords: "hash:" + password, so tests run without bcrypt's cost.
type PlainPasswords struct{}

func (PlainPasswords) Hash(p string) (string, error) { return "hash:" + p, nil }
func (PlainPasswords) Matches(h, p string) bool      { return h == "hash:"+p }
