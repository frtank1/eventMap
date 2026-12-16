// Package app is the composition root: it reads the config, builds adapters and use cases,
// wires them into the HTTP router (dependency injection by hand, no container) and runs
// the server until SIGINT/SIGTERM, then shuts down gracefully.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/config"
	httpctl "github.com/frtank1/eventmap/backend/internal/controller/http"
	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	v1 "github.com/frtank1/eventmap/backend/internal/controller/http/v1"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/static"
	"github.com/frtank1/eventmap/backend/internal/repo/webapi"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/account"
	"github.com/frtank1/eventmap/backend/internal/usecase/business"
	eventuc "github.com/frtank1/eventmap/backend/internal/usecase/event"
	"github.com/frtank1/eventmap/backend/internal/usecase/friends"
	"github.com/frtank1/eventmap/backend/internal/usecase/game"
	"github.com/frtank1/eventmap/backend/internal/usecase/mapreport"
	"github.com/frtank1/eventmap/backend/internal/usecase/pulse"
	"github.com/frtank1/eventmap/backend/internal/usecase/push"
	"github.com/frtank1/eventmap/backend/internal/usecase/social"
	"github.com/frtank1/eventmap/backend/internal/usecase/venue"
	"github.com/frtank1/eventmap/backend/migrations"
	"github.com/frtank1/eventmap/backend/pkg/httpserver"
	"github.com/frtank1/eventmap/backend/pkg/jwtauth"
	"github.com/frtank1/eventmap/backend/pkg/logger"
	"github.com/frtank1/eventmap/backend/pkg/passwords"
	"github.com/frtank1/eventmap/backend/pkg/postgres"
	"github.com/frtank1/eventmap/backend/pkg/telemetry"
)

// Version is set at build time (-ldflags "-X .../internal/app.Version=...").
var Version = "dev"

// Build assembles the HTTP handler over an open pool. Shared by Run and the integration tests.
func Build(cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) (*httpctl.Deps, error) {
	defaults, err := static.LoadVenues()
	if err != nil {
		return nil, err
	}
	now := time.Now
	venues := venue.New(persistent.NewVenuePlanRepo(pool), defaults)
	var catalog usecase.VenueCatalog = venues
	mapDataHere := cfg.MapDataURL == ""
	if !mapDataHere {
		catalog = webapi.NewVenues(cfg.MapDataURL)
	}
	eventRepo := persistent.NewEventRepo(pool)
	events := eventuc.New(eventRepo, catalog, now)
	jwt := jwtauth.New(cfg.JWTSecret, cfg.JWTIssuer, cfg.JWTAudience)
	acc := persistent.NewAccountRepo(pool)
	fcm, err := webapi.NewFCM(cfg.FCMProjectID, cfg.FCMClientEmail, cfg.FCMPrivateKey, acc.DeviceTokens())
	if err != nil {
		return nil, err
	}
	var pusher usecase.Pusher = fcm // a nil *FCM sends nothing
	log.Info("push", "fcm", fcm != nil)
	accounts := &account.UseCase{Users: acc, Tokens: acc.RefreshTokens(), JWT: jwt, Passwords: passwords.New(),
		Organizers: acc.Organizers(), Subscriptions: acc.Subscriptions(), Notifications: acc.Notifications(),
		Ratings: acc.Ratings(), Attendance: acc.Attendance(), Events: eventRepo, Business: acc.Business(), Now: now}
	return &httpctl.Deps{
		Log:         log,
		CORSHosts:   cfg.CORSHosts,
		Verifier:    jwt,
		MapDataHere: mapDataHere,
		Ready:       pool.Ping,
		Events:      &v1.Events{UC: events, AdminKey: cfg.AdminKey, Suggest: httpx.NewLimiter(5, 300)},
		MapData: &v1.MapData{Venues: venues, Reports: mapreport.New(persistent.NewMapReportRepo(pool)),
			World: static.World(), Admin: static.Admin(), AdminKey: cfg.AdminKey, ReportLimit: httpx.NewLimiter(10, 500)},
		Account: &v1.Account{UC: accounts, Now: now},
		Social: &v1.Social{UC: &social.UseCase{Events: eventRepo, Comments: acc.Comments(), Reminders: acc.Reminders(),
			Attendance: acc.Attendance(), Tickets: acc.Tickets(), Notifications: acc.Notifications()}},
		Business: &v1.Business{AdminKey: cfg.AdminKey, UC: &business.UseCase{Business: acc.BusinessAccounts(), Quests: acc.Quests(),
			XP: acc.XP(), Notifications: acc.Notifications(), Secret: cfg.AdminKey}},
		Friends: &v1.Friends{Now: now, UC: &friends.UseCase{Friends: acc.Friends(), Invitations: acc.Invitations(),
			Events: eventRepo, Users: acc, Attendance: acc.Attendance(), Notifications: acc.Notifications(), Push: pusher}},
		Push:  &v1.Push{UC: &push.UseCase{Tokens: acc.DeviceTokens(), Pusher: pusher}, AdminKey: cfg.AdminKey},
		Pulse: &v1.Pulse{UC: &pulse.UseCase{Repo: eventRepo.Pulse(), Secret: cfg.AdminKey, Now: now}},
		Game:  &v1.Game{UC: &game.UseCase{Game: acc.Game(), Capsules: acc.Capsules(), Friends: acc.Friends(), Users: acc, Now: now}},
	}, nil
}

// OpenDB connects with tracing and prepares the schema.
func OpenDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := postgres.Open(ctx, url, otelpgx.NewTracer())
	if err != nil {
		return nil, err
	}
	if err := postgres.Prepare(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func Run(cfg *config.Config) error {
	log := logger.New(cfg.AppEnv)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTelemetry, err := telemetry.Setup(ctx, Version)
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() { _ = shutdownTelemetry(context.Background()) }()

	pool, err := OpenDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()

	deps, err := Build(cfg, pool, log)
	if err != nil {
		return err
	}
	// The pulse job: glow per live event, crowds without an event, 15-minute TTL of pings.
	go deps.Pulse.UC.Run(ctx, log)
	srv := httpserver.New(cfg.Host, cfg.Port, httpctl.NewRouter(*deps))
	log.Info("listening", "host", cfg.Host, "port", cfg.Port, "env", cfg.AppEnv, "version", Version)
	err = srv.Run(ctx)
	log.Info("stopped")
	return err
}

// AdoptFlyway hands a Flyway-migrated database over to goose (run once after the switch).
func AdoptFlyway(cfg *config.Config) error {
	ctx := context.Background()
	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	return postgres.AdoptFlyway(ctx, pool, migrations.FS)
}
