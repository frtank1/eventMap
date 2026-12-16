package usecase

import (
	"context"
	"errors"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

type (
	// Storage hands out upload links: S3/R2 presigned PUTs, or the database fallback.
	Storage interface {
		PresignPut(key, contentType string) string
		PublicURL(key string) string
	}

	MediaRepo interface {
		Create(ctx context.Context, m entity.Media) (entity.Media, error) // ErrConflict on a repeated id
		ByID(ctx context.Context, id string) (*entity.Media, error)
		// ByEvent: attached media newest first, with the event cover in front when the organizer uploaded it.
		ByEvent(ctx context.Context, eventID string) ([]entity.Media, error)
	}

	BlobRepo interface {
		Save(ctx context.Context, key, contentType string, data []byte) error
		Get(ctx context.Context, key string) (contentType string, data []byte, found bool, err error)
	}

	VideoRepo interface {
		FeedNow(ctx context.Context, viewerID string) ([]entity.Video, error)
		Create(ctx context.Context, id, authorID string, eventID *string, mediaURL string, thumb *string, caption, category string) error
		// ToggleReaction returns the new like count, nil when the video does not exist.
		ToggleReaction(ctx context.Context, videoID, userID string) (*int, error)
	}

	// MediaAccess: who may see an event's media (public events, organizer, approved, invited).
	MediaAccess interface {
		CanView(ctx context.Context, eventID, userID string) (bool, error)
	}

	MuxGateway interface {
		Configured() bool
		CreateUpload(ctx context.Context, mediaID string) (entity.MuxUpload, error)
		Playback(m entity.Media) entity.Media
		VerifyWebhook(body []byte, signature string) (entity.MuxEvent, error)
	}

	MuxUploadRepo interface {
		// Reserve checks the per-owner daily quota and creates the upload, atomically.
		Reserve(ctx context.Context, id, owner, eventID, contentType string, dailyLimit int, nowMs int64) error
		AttachUpload(ctx context.Context, id, uploadID string) error
		Confirm(ctx context.Context, id, owner, eventID, contentType string) (entity.Media, error)
		Publish(ctx context.Context, id, owner, eventID, caption string, nowMs int64) (entity.Video, error)
		// Apply de-duplicates the delivery and moves the upload state, in one transaction.
		Apply(ctx context.Context, e entity.MuxEvent, next func(current string) (status string, errorCode *string), nowMs int64) error
	}
)

// ErrConflict: a row with this id already exists.
var ErrConflict = errors.New("conflict")

// MediaFailure is an answer with its own status and code (Kotlin MediaFailure); adapters may return it.
type MediaFailure struct {
	Status        int
	Code, Message string
}

func (f *MediaFailure) Error() string { return f.Code + ": " + f.Message }

func Fail(status int, code, message string) error { return &MediaFailure{status, code, message} }
