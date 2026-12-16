package entity

type BusinessDocument struct{ ID, Kind, FileURL string }

type Business struct {
	ID, UserID, BIN, LegalName, BrandName, Category string
	Phone, Social                                   *string
	Status                                          string // pending | approved | rejected
	RejectReason, LogoURL                           *string
	PinColor                                        string
	AnimationID                                     *string
	Documents                                       []BusinessDocument
}

// NewBusiness: the Kotlin defaults of a fresh application.
func NewBusiness() Business { return Business{Status: "pending", PinColor: "#FF5C8A"} }

type PinAnimation struct{ ID, Category, Name, LottieKey string }

type QuestPoint struct {
	ID          string
	Ord         int
	Lat, Lng    float64
	PlaceName   *string
	Condition   string // geo | photo | purchase
	CheckedByMe bool
}

type QuestRun struct {
	ID, QuestID, UserID string
	Finished            bool
	PrizeQR             *string
	Checked             map[string]bool
}

type Quest struct {
	ID, BusinessID, BusinessBrand, Title string
	Emoji                                *string
	OrderedChain                         bool
	StartsAt, EndsAt                     *string
	PrizeTitle                           string
	PrizeCount, ParticipantLimit         *int
	Status                               string // moderation | active | ended | rejected
	Points                               []QuestPoint
	FinishersCount                       int64
	MyRun                                *QuestRun
}

// Bbox: south-west and north-east corners.
type Bbox struct{ SwLat, SwLng, NeLat, NeLng float64 }
