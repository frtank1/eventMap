package entity

import "math"

type Comment struct {
	ID, EventID, AuthorID, AuthorName string
	ParentID                          *string
	Body                              string
	LikeCount                         int
	LikedByMe                         bool
	CreatedAtMs                       int64
}

type Ticket struct {
	ID, OrderID, EventID, EventTitle string
	OwnerUserID                      *string
	QRSecret, Status                 string
}

type TicketOrder struct {
	ID, EventID, BuyerID      string
	Qty, Amount               int
	Currency, Provider, State string
	Tickets                   []Ticket
}

// HaversineMeters is the great-circle distance the Kotlin «Я тоже здесь» check uses.
func HaversineMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const r = 6_371_000.0
	rad := math.Pi / 180
	dLat, dLng := (lat2-lat1)*rad, (lng2-lng1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * r * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
