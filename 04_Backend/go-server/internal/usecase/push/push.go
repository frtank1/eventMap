// Package push registers device tokens and sends the admin test push.
package push

import (
	"context"

	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

type UseCase struct {
	Tokens usecase.DeviceTokenRepo
	Pusher usecase.Pusher
}

// Register: a blank platform is android, as in Kotlin.
func (u *UseCase) Register(ctx context.Context, userID, token, platform string) error {
	if textx.IsBlank(platform) {
		platform = "android"
	}
	return u.Tokens.Register(ctx, userID, token, platform)
}

// Test sends one push to all devices of a user: the number delivered (0 when push is off).
func (u *UseCase) Test(ctx context.Context, userID, title, body string) (int, error) {
	return u.Pusher.SendToUser(ctx, userID, title, body, nil)
}
