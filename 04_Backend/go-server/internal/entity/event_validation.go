package entity

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// One vocabulary for every channel: the app, the web form, editorial import and the admin queue.
var (
	Kinds        = set("planned", "gathering", "live_signal", "private")
	Visibilities = set("public", "unlisted", "invite")
	JoinPolicies = set("open", "approval", "invite")
	Audiences    = set("everyone", "family", "adults")
	// editorial = curated pick with a source link; guest = suggestion without an account.
	SourceTypes    = set("organizer", "business", "government", "initiator", "witness", "editorial", "guest")
	Moderation     = set("pending", "published", "rejected", "expired")
	Presentations  = set("S", "M", "L")
	SceneTemplates = set("concert", "fair", "run", "mall_sale")
	// Categories of the public map (web shell and curated file).
	SuggestionCategories = set("sport", "music", "market", "discovery", "route", "quest", "community",
		"newyear", "kids", "art", "theatre", "education")
)

const (
	sceneParamsLimit = 8 * 1024
	maxAreaPoints    = 200
	maxEntrances     = 20
)

// Astana is UTC+5 all year; recurrence dates are Astana calendar dates.
var astana = time.FixedZone("Asia/Almaty+5", 5*3600)

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func inRange(lng, lat float64) bool {
	return finite(lng) && finite(lat) && lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180
}

var externalIDRe = textx.MustFull(`[A-Za-z0-9][A-Za-z0-9._:-]{0,99}`)

// ValidationError is shared by create, update, suggestion and import, so no channel can bypass
// publication constraints. Empty = valid.
func (e *Event) ValidationError(now time.Time) string {
	switch {
	case !Kinds[e.Kind]:
		return "Неизвестный тип события"
	case !Visibilities[e.Visibility]:
		return "Неизвестный режим видимости"
	case !JoinPolicies[e.JoinPolicy]:
		return "Неизвестный режим вступления"
	case !Audiences[e.Audience]:
		return "Неизвестная аудитория"
	case !SourceTypes[e.SourceType]:
		return "Неизвестный источник события"
	case !Moderation[e.ModerationStatus]:
		return "Неизвестный статус модерации"
	case textx.IsBlank(e.Title) || textx.Len16(e.Title) > 200:
		return "Название: от 1 до 200 символов"
	case textx.Len16(e.Description) > 10_000:
		return "Описание: не больше 10 000 символов"
	case textx.IsBlank(e.Category):
		return "Категория обязательна"
	}
	l := e.Location
	if !finite(l.Lat) || !finite(l.Lng) || l.Lat < -90 || l.Lat > 90 || l.Lng < -180 || l.Lng > 180 || textx.IsBlank(l.Name) {
		return "Укажите корректную локацию"
	}
	start, ok := textx.ParseInstant(e.StartAt)
	if !ok {
		return "Укажите время начала с часовым поясом"
	}
	if e.EndAt != "" && !textx.IsBlank(e.EndAt) {
		end, ok := textx.ParseInstant(e.EndAt)
		if !ok {
			return "Укажите корректное время окончания"
		}
		if !end.After(start) {
			return "Окончание должно быть позже начала"
		}
	}
	p := e.Price
	// "unknown": an editorial pick whose price is only at its source; never sold here.
	if p.Type == "unknown" {
		if e.SourceType != "editorial" || p.Amount != 0 {
			return "Некорректная цена"
		}
	} else if (p.Type != "free" && p.Type != "paid") || p.Amount < 0 ||
		(p.Type == "paid" && p.Amount == 0) || (p.Type == "free" && p.Amount != 0) {
		return "Некорректная цена"
	}
	if e.Capacity != nil && (*e.Capacity < 2 || *e.Capacity > 100_000) {
		return "Некорректный лимит участников"
	}
	if e.Kind == "gathering" && e.Capacity == nil {
		return "Для набора людей укажите лимит участников"
	}
	if e.MinAge != nil && (*e.MinAge < 0 || *e.MinAge > 120) {
		return "Некорректный возраст"
	}
	if e.Audience == "adults" && textx.Deref(e.MinAge, 0) < 18 {
		return "Для взрослой аудитории возраст должен быть не менее 18 лет"
	}
	nowMs := now.UnixMilli()
	if e.Kind == "live_signal" && (e.ExpiresAtMs == nil || *e.ExpiresAtMs <= nowMs || *e.ExpiresAtMs > nowMs+86_400_000) {
		return "Срок живого сигнала должен быть в пределах следующих 24 часов"
	}
	if e.Recurrence != nil {
		if msg := e.recurrenceError(e.Recurrence, start); msg != "" {
			return msg
		}
	}
	if e.Area != nil {
		if msg := e.areaError(e.Area); msg != "" {
			return msg
		}
	}
	if msg := e.presentationError(); msg != "" {
		return msg
	}
	if msg := e.sourceError(); msg != "" {
		return msg
	}
	if c := e.Contact; c != nil && (textx.IsBlank(*c) || textx.Len16(*c) > 200 || textx.HasControl(*c)) {
		return "Контакт: до 200 символов"
	}
	if e.ExternalID != nil && !textx.Full(externalIDRe, *e.ExternalID) {
		return "Некорректный внешний идентификатор"
	}
	return ""
}

func (e *Event) recurrenceError(rule *Recurrence, start time.Time) string {
	if e.Kind != "planned" {
		return "Повтор доступен только для событий по расписанию"
	}
	seen := map[int]bool{}
	bad := len(rule.Weekdays) == 0
	for _, d := range rule.Weekdays {
		if d < 1 || d > 7 || seen[d] {
			bad = true
		}
		seen[d] = true
	}
	if bad {
		return "Повтор: дни недели от 1 (пн) до 7 (вс) без повторов"
	}
	until, ok := textx.ParseDate(rule.Until)
	if !ok {
		return "Повтор: дата окончания в формате ГГГГ-ММ-ДД"
	}
	s := start.In(astana)
	first := time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, time.UTC)
	if until.Before(first) || until.After(first.AddDate(0, 0, 366)) {
		return "Повтор: дата окончания — в течение года после начала"
	}
	return ""
}

func (e *Event) areaError(a *Area) string {
	pts := a.Polygon
	if len(pts) < 3 || len(pts) > maxAreaPoints {
		return fmt.Sprintf("Территория: от 3 до %d точек", maxAreaPoints)
	}
	for _, p := range pts {
		if len(p) != 2 || !inRange(p[0], p[1]) {
			return "Территория: точки в формате [долгота, широта]"
		}
	}
	minLng, maxLng, minLat, maxLat := pts[0][0], pts[0][0], pts[0][1], pts[0][1]
	for _, p := range pts {
		minLng, maxLng = math.Min(minLng, p[0]), math.Max(maxLng, p[0])
		minLat, maxLat = math.Min(minLat, p[1]), math.Max(maxLat, p[1])
	}
	// A territory is a park, a square or a stadium, not a district: about 5 km at most.
	if maxLat-minLat > 0.05 || maxLng-minLng > 0.08 {
		return "Территория слишком большая"
	}
	if maxLat-minLat < 0.00005 && maxLng-minLng < 0.00005 {
		return "Территория слишком маленькая"
	}
	const pad = 0.005
	near := func(lng, lat float64) bool {
		return lng >= minLng-pad && lng <= maxLng+pad && lat >= minLat-pad && lat <= maxLat+pad
	}
	if !near(e.Location.Lng, e.Location.Lat) {
		return "Точка события должна быть на территории или рядом"
	}
	if len(a.Entrances) > maxEntrances {
		return fmt.Sprintf("Не больше %d входов", maxEntrances)
	}
	for _, en := range a.Entrances {
		if !inRange(en.Lng, en.Lat) || !near(en.Lng, en.Lat) {
			return "Вход должен быть у территории"
		}
		if textx.Len16(en.Name) > 60 || textx.HasControl(en.Name) {
			return "Название входа: до 60 символов"
		}
	}
	return ""
}

func (e *Event) presentationError() string {
	if !Presentations[e.Presentation] {
		return "Вид на карте: S, M или L"
	}
	if e.Presentation == "M" && e.Area == nil {
		return "Для вида M нужна территория"
	}
	if e.Presentation == "L" && e.SceneTemplate == nil {
		return "Для вида L нужен шаблон сцены"
	}
	if e.SceneTemplate != nil {
		if e.Presentation != "L" {
			return "Шаблон сцены используется только для вида L"
		}
		if !SceneTemplates[*e.SceneTemplate] {
			return "Неизвестный шаблон сцены"
		}
	}
	if e.SceneParams != nil {
		if e.SceneTemplate == nil {
			return "Параметры сцены без шаблона"
		}
		if textx.Len16(*e.SceneParams) > sceneParamsLimit {
			return "Параметры сцены слишком большие"
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(*e.SceneParams), &obj) != nil || obj == nil {
			return "Параметры сцены: JSON-объект"
		}
	}
	return ""
}

func (e *Event) sourceError() string {
	if e.SourceURL != nil && !ValidPublicURL(*e.SourceURL) {
		return "Ссылка на источник: адрес http(s) до 500 символов"
	}
	if n := e.SourceName; n != nil && (textx.IsBlank(*n) || textx.Len16(*n) > 120 || textx.HasControl(*n)) {
		return "Название источника: до 120 символов"
	}
	if e.SourceType == "editorial" && e.SourceURL == nil {
		return "Для подборки нужна ссылка на источник"
	}
	return ""
}

var hostRe = textx.MustFull(`[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?|[0-9A-Fa-f.]*:[0-9A-Fa-f:.]*`)

// ValidPublicURL: http(s), a host, no user info, no whitespace or control characters. Characters
// java.net.URI refuses are refused here too.
func ValidPublicURL(v string) bool {
	if textx.Len16(v) > 500 || textx.HasControl(v) || strings.ContainsAny(v, " \t\n\r\f\v<>\"{}|\\^`") {
		return false
	}
	for _, r := range v {
		if r == 0x85 || r == 0xA0 || r == 0x1680 || (r >= 0x2000 && r <= 0x200A) || r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000 {
			return false
		}
	}
	u, err := url.Parse(v)
	if err != nil || u.Opaque != "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.User == nil && textx.Full(hostRe, u.Hostname()) && u.Hostname() != ""
}

// AccountPolicyError: a level-L scene occupies a whole territory, so it is connected on request.
func (e *Event) AccountPolicyError() string {
	if e.Presentation == "L" {
		return "3D-сцена мероприятия подключается по заявке"
	}
	return ""
}

// PilotCity: a suggestion or report outside it is almost always a mistake or spam.
func InPilotCity(lat, lng float64) bool {
	return lat >= 50.9 && lat <= 51.4 && lng >= 71.1 && lng <= 71.9
}
