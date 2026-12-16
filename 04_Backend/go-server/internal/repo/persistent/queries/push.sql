-- Device tokens for push (FCM, iOS through FCM too).

-- name: RegisterDeviceToken :exec
-- A token belongs to one device: registering it again moves it to the new owner and platform.
INSERT INTO device_tokens (token, user_id, platform, created_at_ms) VALUES ($1, $2, $3, $4)
ON CONFLICT (token) DO UPDATE SET user_id = EXCLUDED.user_id, platform = EXCLUDED.platform;

-- name: DeviceTokensOf :many
SELECT token FROM device_tokens WHERE user_id = $1 ORDER BY created_at_ms, token;

-- name: DeleteDeviceToken :exec
DELETE FROM device_tokens WHERE token = $1;
