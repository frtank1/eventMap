package entity

// Media is an uploaded photo or video. Storage media carry their public URL; Mux media carry a
// playback id, and their signed URLs are made only after the access check.
type Media struct {
	ID           string
	OwnerUserID  string
	URL          string
	ContentType  string
	Kind         string // image | video
	EventID      *string
	CreatedAt    int64
	Provider     string // storage | mux
	Status       string // uploading | processing | ready | errored | unavailable
	PlaybackID   *string
	ThumbnailURL *string
}

// Video is a reel in the «Сейчас» feed.
type Video struct {
	ID         string
	EventID    string
	EventTitle string
	AuthorName string
	Caption    string
	MediaURL   string
	Thumb      *string
	Viewers    int
	Likes      int
	Liked      bool
	Category   string
	Status     string
	MediaID    *string
}

// MuxUpload is a direct-upload slot Mux opened for one media id.
type MuxUpload struct{ ID, URL string }

// MuxEvent is a verified Mux webhook delivery, reduced to what the upload state needs.
type MuxEvent struct {
	ID, Type                   string
	MediaID, UploadID, AssetID *string
	PlaybackID                 *string
	Duration                   *float64
}
