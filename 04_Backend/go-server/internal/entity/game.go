package entity

type Badge struct {
	Code, Title string
	Emoji       *string
}

type GameProfile struct {
	XP                               int64
	Level                            int
	LevelTitle                       string
	NextLevelXP                      int64
	Badges                           []Badge
	DistrictsVisited, DistrictsTotal int
}

type Mission struct {
	ID, Kind                   string
	Progress, Target, RewardXP int
	Multiplier                 float32
}

type DistrictScore struct {
	DistrictID, Name string
	Visits           int64
}

type UserScore struct {
	UserID, Name string
	XP           int64
	Level        int
	IsMe         bool
}

type TimeCapsule struct {
	ID, OwnerID        string
	Lat, Lng           float64
	MediaURL, BodyText *string
	RecipientType      string // user | self_1y | public
	RecipientID        *string
	OpensAtMs          *int64
	Opened             bool
}

var levels = []struct {
	From  int64
	Title string
}{
	{0, "Новичок"}, {100, "Прохожий"}, {300, "Завсегдатай"}, {700, "Городской исследователь"},
	{1500, "Знаток района"}, {3000, "Легенда движа"}, {6000, "Хозяин города"},
}

// LevelFor: the level (from 1), its title and the XP of the next level (the last level's own
// threshold at the top).
func LevelFor(xp int64) (int, string, int64) {
	idx := 0
	for i, l := range levels {
		if xp >= l.From {
			idx = i
		}
	}
	next := levels[len(levels)-1].From
	if idx+1 < len(levels) {
		next = levels[idx+1].From
	}
	return idx + 1, levels[idx].Title, next
}

// PulseEntry is the live glow of one event on the map (an aggregate, never a person).
type PulseEntry struct {
	EventID  string
	Glow     float32
	Crowd10m int
	Viewers  int
}

// Anomaly is a crowd with no event behind it, published only above k-anonymity.
type Anomaly struct {
	ID          string
	Lat, Lng    float64
	UserCount   int
	StartedAtMs int64
}

// Ping is one opt-in location sample under a daily-rotating hash.
type Ping struct {
	UserHash string
	Lat, Lng float64
}

// PulseEvent is a live or upcoming event as the aggregation sees it.
type PulseEvent struct {
	ID          string
	Lat, Lng    float64
	Going       int
	LiveViewers int
}

// Contains reports whether the point is inside the box, edges included.
func (b Bbox) Contains(lat, lng float64) bool {
	return lat >= b.SwLat && lat <= b.NeLat && lng >= b.SwLng && lng <= b.NeLng
}
