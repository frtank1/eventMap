package v1

import (
	"strconv"
	"strings"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// Shapes of the Kotlin Dto.kt / ProfileFeedDto.kt; kdef = the Kotlin default, omitted when equal.

type UserDto struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatarUrl" kdef:"null"`
}

type AuthResponse struct {
	AccessToken  string  `json:"accessToken"`
	RefreshToken string  `json:"refreshToken"`
	ExpiresIn    int64   `json:"expiresIn"`
	User         UserDto `json:"user"`
}

type RefreshResponse struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int64  `json:"expiresIn"`
}

type ProfileDto struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Username      string  `json:"username"`
	Bio           string  `json:"bio" kdef:""`
	AvatarURL     *string `json:"avatarUrl" kdef:"null"`
	Subscriptions int     `json:"subscriptions" kdef:"0"`
	Subscribers   int     `json:"subscribers" kdef:"0"`
	EventsCount   int     `json:"eventsCount" kdef:"0"`
	IsOrganizer   bool    `json:"isOrganizer" kdef:"false"`
	IsVerified    bool    `json:"isVerified" kdef:"false"`
}

type HistoryItemDto struct {
	EventID   string `json:"eventId"`
	Title     string `json:"title"`
	DateLabel string `json:"dateLabel" kdef:""`
	Category  string `json:"category" kdef:""`
}

type FeedItemDto struct {
	ID            string `json:"id"`
	EventID       string `json:"eventId"`
	Title         string `json:"title"`
	OrganizerName string `json:"organizerName" kdef:""`
	TimeLabel     string `json:"timeLabel" kdef:""`
	Category      string `json:"category" kdef:""`
}

type NotificationDto struct {
	ID        string `json:"id"`
	Type      string `json:"type" kdef:"info"`
	Text      string `json:"text"`
	TimeLabel string `json:"timeLabel" kdef:""`
	Read      bool   `json:"read" kdef:"false"`
}

type SubscriptionItemDto struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type" kdef:"organizers"`
	Subtitle string `json:"subtitle" kdef:""`
	Emoji    string `json:"emoji" kdef:""`
}

type SubscriptionRequestDto struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Subtitle string `json:"subtitle" kdef:""`
}

type SearchHitDto struct {
	ID       string  `json:"id"`
	Type     string  `json:"type" kdef:"events"`
	Title    string  `json:"title"`
	Subtitle string  `json:"subtitle" kdef:""`
	EventID  *string `json:"eventId" kdef:"null"`
	Emoji    string  `json:"emoji" kdef:""`
}

type EventTicketDto struct {
	Status     string  `json:"status" kdef:"none"`
	PaymentURL *string `json:"paymentUrl" kdef:"null"`
}

type EventRatingDto struct {
	Value      int      `json:"value"`
	Review     string   `json:"review" kdef:""`
	AuthorName string   `json:"authorName" kdef:""`
	DateLabel  string   `json:"dateLabel" kdef:""`
	Tags       []string `json:"tags" kdef:"[]"`
}

type ParticipantDto struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatarUrl" kdef:"null"`
	Type      string  `json:"type" kdef:"going"`
}

type OrganizerDto struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Bio          string  `json:"bio"`
	AvatarURL    *string `json:"avatarUrl" kdef:"null"`
	IsVerified   bool    `json:"isVerified"`
	EventsCount  int     `json:"eventsCount"`
	Subscribers  int     `json:"subscribers"`
	IsSubscribed bool    `json:"isSubscribed" kdef:"false"`
}

func toProfileDto(p *entity.UserProfile) ProfileDto {
	return ProfileDto{ID: p.User.ID, Name: p.User.Name, Username: p.User.Username, Bio: p.User.Bio, AvatarURL: p.User.AvatarURL,
		Subscriptions: p.SubscriptionsCount, Subscribers: p.SubscribersCount, EventsCount: p.Events,
		IsOrganizer: p.IsOrganizer, IsVerified: p.IsVerified}
}

func toOrganizerDto(o *entity.Organizer) OrganizerDto {
	return OrganizerDto{ID: o.ID, Name: o.Name, Bio: o.Bio, AvatarURL: o.AvatarURL, IsVerified: o.IsVerified,
		EventsCount: o.EventsCount, Subscribers: o.Subscribers}
}

var months = []string{"янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}

// dateLabelOf: «2026-07-01T20:00» → «1 июл · 20:00», as the Kotlin helper (UTF-16 indices).
func dateLabelOf(iso string) string {
	n := textx.Len16(iso)
	if n < 10 {
		return iso
	}
	day := strings.TrimLeft(textx.Sub16(iso, 8, 10), "0")
	m, err := strconv.Atoi(textx.Sub16(iso, 5, 7))
	if err != nil || m < 1 || m > 12 {
		return iso
	}
	t := ""
	if n >= 16 {
		t = " · " + textx.Sub16(iso, 11, 16)
	}
	return day + " " + months[m-1] + t
}

// relativeLabelOf: «5 мин назад», «1 ч назад», «вчера», «2 дн назад»; "" for no time.
func relativeLabelOf(atMs int64, now time.Time) string {
	if atMs <= 0 {
		return ""
	}
	diff := (now.UnixMilli() - atMs) / 60_000
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < 1:
		return "только что"
	case diff < 60:
		return strconv.FormatInt(diff, 10) + " мин назад"
	case diff < 60*24:
		return strconv.FormatInt(diff/60, 10) + " ч назад"
	case diff < 60*48:
		return "вчера"
	}
	return strconv.FormatInt(diff/(60*24), 10) + " дн назад"
}

// emojiOf: category emoji for search and feed.
func emojiOf(category string) string {
	switch strings.ToLower(category) {
	case "музыка", "music", "концерты":
		return "🎵"
	case "еда", "food":
		return "🍔"
	case "спорт", "sport", "забеги":
		return "🏃"
	case "детям", "kids":
		return "🧒"
	case "шоу", "show", "стендап":
		return "🎭"
	case "скидки", "sale":
		return "🛍"
	case "лекции", "education":
		return "📚"
	case "выставки", "art":
		return "🎨"
	case "ночная жизнь", "night":
		return "🌃"
	}
	return ""
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func itoa(n int) string { return strconv.Itoa(n) }

func join(parts []string, sep string) string { return strings.Join(parts, sep) }

func isBlank(s string) bool { return textx.IsBlank(s) }
