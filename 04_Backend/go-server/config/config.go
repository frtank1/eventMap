// Package config reads the same environment variables as the Kotlin AppConfig, with the same
// defaults and the same production guards, so one Render environment serves either server.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	devSecret   = "dev-secret-change-me"
	devAdminKey = "dev-admin-change-me"
)

type Config struct {
	AppEnv          string // dev | prod
	DatabaseURL     string // postgres:// URL for pgx
	JWTSecret       string
	JWTIssuer       string
	JWTAudience     string
	Port            int
	Host            string
	DemoSeedEnabled bool
	AdminKey        string
	CORSHosts       []string
	MapDataURL      string
	PublicBaseURL   string

	S3Endpoint, S3Region, S3Bucket, S3AccessKey, S3SecretKey, S3PublicBase string

	VideoProvider                                string
	MuxTokenID, MuxTokenSecret, MuxWebhookSecret string
	MuxSigningKeyID, MuxSigningPrivateKey        string
	MuxMaxUploadsPerDay, MuxMaxDurationSeconds   int
	FCMProjectID, FCMClientEmail, FCMPrivateKey  string
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

// Load reads the environment. An error names the variable, never its value.
func Load() (*Config, error) {
	c := &Config{
		AppEnv:               env("APP_ENV", "dev"),
		JWTSecret:            env("JWT_SECRET", devSecret),
		JWTIssuer:            env("JWT_ISSUER", "eventmap"),
		JWTAudience:          env("JWT_AUDIENCE", "eventmap-app"),
		Host:                 env("HOST", "0.0.0.0"),
		AdminKey:             env("ADMIN_KEY", devAdminKey),
		MapDataURL:           strings.TrimRight(env("MAPDATA_URL", ""), "/"),
		PublicBaseURL:        env("PUBLIC_BASE_URL", env("RENDER_EXTERNAL_URL", "http://localhost:8080")),
		S3Endpoint:           env("S3_ENDPOINT", ""),
		S3Region:             env("S3_REGION", "auto"),
		S3Bucket:             env("S3_BUCKET", ""),
		S3AccessKey:          env("S3_ACCESS_KEY", ""),
		S3SecretKey:          env("S3_SECRET_KEY", ""),
		S3PublicBase:         env("S3_PUBLIC_BASE", ""),
		VideoProvider:        env("VIDEO_PROVIDER", "storage"),
		MuxTokenID:           env("MUX_TOKEN_ID", ""),
		MuxTokenSecret:       env("MUX_TOKEN_SECRET", ""),
		MuxWebhookSecret:     env("MUX_WEBHOOK_SECRET", ""),
		MuxSigningKeyID:      env("MUX_SIGNING_KEY_ID", ""),
		MuxSigningPrivateKey: env("MUX_SIGNING_PRIVATE_KEY", ""),
		FCMProjectID:         env("FCM_PROJECT_ID", ""),
		FCMClientEmail:       env("FCM_CLIENT_EMAIL", ""),
		FCMPrivateKey:        env("FCM_PRIVATE_KEY", ""),
	}
	var err error
	if c.Port, err = strconv.Atoi(env("PORT", "8080")); err != nil {
		return nil, errors.New("PORT: ожидается число")
	}
	switch env("SEED_DEMO_DATA", "false") {
	case "true":
		c.DemoSeedEnabled = true
	case "false":
	default:
		return nil, errors.New("SEED_DEMO_DATA: true | false")
	}
	if c.MuxMaxUploadsPerDay, err = strconv.Atoi(env("MUX_MAX_UPLOADS_PER_DAY", "20")); err != nil {
		return nil, errors.New("MUX_MAX_UPLOADS_PER_DAY: ожидается число")
	}
	if c.MuxMaxDurationSeconds, err = strconv.Atoi(env("MUX_MAX_DURATION_SECONDS", "120")); err != nil {
		return nil, errors.New("MUX_MAX_DURATION_SECONDS: ожидается число")
	}
	for _, h := range strings.Split(env("CORS_HOSTS", ""), ",") {
		if h = strings.TrimSpace(h); h != "" {
			c.CORSHosts = append(c.CORSHosts, h)
		}
	}
	if c.DatabaseURL, err = databaseURL(); err != nil {
		return nil, err
	}
	return c, c.check()
}

func (c *Config) check() error {
	switch {
	case c.DemoSeedEnabled && c.AppEnv != "dev":
		return errors.New("SEED_DEMO_DATA разрешён только при APP_ENV=dev")
	case c.VideoProvider != "storage" && c.VideoProvider != "mux":
		return errors.New("VIDEO_PROVIDER: storage | mux")
	case c.MuxMaxUploadsPerDay < 1 || c.MuxMaxUploadsPerDay > 1000 || c.MuxMaxDurationSeconds < 1 || c.MuxMaxDurationSeconds > 600:
		return errors.New("MUX_MAX_UPLOADS_PER_DAY 1..1000, MUX_MAX_DURATION_SECONDS 1..600")
	case c.AppEnv == "prod" && c.JWTSecret == devSecret:
		return errors.New("JWT_SECRET обязателен в prod — dev-дефолт запрещён")
	case c.AppEnv == "prod" && len(c.CORSHosts) == 0:
		return errors.New("CORS_HOSTS обязателен в prod — anyHost запрещён")
	case c.AppEnv == "prod" && c.AdminKey == devAdminKey:
		return errors.New("ADMIN_KEY обязателен в prod — dev-дефолт запрещён")
	case c.AppEnv == "prod" && c.S3Endpoint == "" && strings.HasPrefix(c.PublicBaseURL, "http://localhost"):
		return errors.New("PUBLIC_BASE_URL (или S3_*) обязателен в prod — иначе ссылки на медиа будут битыми")
	}
	return nil
}

// databaseURL: explicit DB_URL/DB_USER/DB_PASSWORD (JDBC form) > DATABASE_URL > local default.
func databaseURL() (string, error) {
	user, pass := os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD")
	parse := func(raw, name string) (string, error) {
		u, err := url.Parse(strings.TrimPrefix(raw, "jdbc:"))
		if err != nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") {
			return "", fmt.Errorf("%s: ожидается postgres://host:port/db", name)
		}
		if user != "" { // DB_USER/DB_PASSWORD win, as in Kotlin
			u.User = url.UserPassword(user, pass)
		}
		return u.String(), nil
	}
	if raw := os.Getenv("DB_URL"); raw != "" {
		return parse(raw, "DB_URL")
	}
	if raw := os.Getenv("DATABASE_URL"); raw != "" {
		return parse(raw, "DATABASE_URL")
	}
	if user == "" {
		user, pass = "eventmap", "eventmap"
	}
	return (&url.URL{Scheme: "postgres", User: url.UserPassword(user, pass), Host: "localhost:5432", Path: "/eventmap"}).String(), nil
}
