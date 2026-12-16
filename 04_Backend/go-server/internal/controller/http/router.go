// Package http is the HTTP adapter: routing, middleware and the v1 handlers. The route table
// mirrors the Kotlin Application.module() so clients see the same paths.
package http

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/frtank1/eventmap/backend/internal/controller/http/httpx"
	"github.com/frtank1/eventmap/backend/internal/controller/http/middleware"
	v1 "github.com/frtank1/eventmap/backend/internal/controller/http/v1"
)

type Deps struct {
	Log       *slog.Logger
	CORSHosts []string
	Verifier  middleware.Verifier
	// MapDataHere: the map-data routes run in this process (MAPDATA_URL empty).
	MapDataHere bool
	Ready       func(ctx context.Context) error
	Events      *v1.Events
	MapData     *v1.MapData
	Account     *v1.Account
	Social      *v1.Social
	Business    *v1.Business
	Friends     *v1.Friends
	Game        *v1.Game
	Pulse       *v1.Pulse
	Push        *v1.Push
	Media       *v1.Media
}

func NewRouter(d Deps) http.Handler {
	r := Routes(d)
	return otelhttp.NewHandler(r, "eventmap", otelhttp.WithSpanNameFormatter(func(_ string, req *http.Request) string {
		if rc := chi.RouteContext(req.Context()); rc != nil && rc.RoutePattern() != "" {
			return req.Method + " " + rc.RoutePattern()
		}
		return req.Method
	}))
}

// Routes is the route table without tracing; tests walk it to keep api/openapi.yaml complete.
func Routes(d Deps) chi.Router {
	r := chi.NewRouter()
	r.Use(chimw.RequestID, middleware.Logger(d.Log), httpx.Recover)
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusMethodNotAllowed) })

	// The public content channel has its own CORS policy (any origin). Do not widen API origins.
	if d.MapDataHere {
		r.Get("/world/manifest.json", d.MapData.WorldManifest)
		r.Get("/world/places-manifest.json", d.MapData.PlacesManifest)
		r.Get("/world/assets/{file}", d.MapData.WorldAsset)
	}

	r.Group(func(r chi.Router) {
		r.Use(httpx.CORS(d.CORSHosts))
		// Health check for Render: 200 without database or auth.
		r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
			_, _ = w.Write([]byte("OK"))
		})
		// Readiness: the database answers. New in the Go server.
		r.Get("/ready", func(w http.ResponseWriter, req *http.Request) {
			if err := d.Ready(req.Context()); err != nil {
				d.Log.Warn("not ready", "err", err)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("NOT READY"))
				return
			}
			_, _ = w.Write([]byte("READY"))
		})

		auth := middleware.Auth(d.Verifier)
		e := d.Events
		r.Get("/events", e.List)
		r.With(auth).Get("/events/my", e.Mine)
		r.Get("/events/{id}", e.Get)
		r.With(auth).Post("/events", e.Create)
		r.With(auth).Post("/events/{id}/signals/{type}", e.Signal)
		r.With(auth).Post("/events/{id}/join", e.Join)
		r.With(auth).Post("/events/{id}/join/review", e.JoinReview)
		r.With(auth).Patch("/events/{id}", e.Update)
		r.With(auth).Delete("/events/{id}", e.Delete)
		// «Предложить событие» without an account → moderation queue.
		r.Post("/events/suggestions", e.SuggestHandler)

		a := d.Account
		r.Get("/events/{id}/participants", a.Participants)
		r.Get("/events/{id}/ratings", a.Ratings)
		r.With(auth).Post("/events/{id}/rating", a.Rate)

		so := d.Social
		r.With(middleware.OptionalAuth(d.Verifier)).Get("/events/{id}/comments", so.Comments)
		r.With(auth).Post("/events/{id}/comments", so.AddComment)
		r.With(auth).Post("/comments/{id}/like", so.Like)
		r.With(auth).Post("/events/{id}/remind", so.Remind)
		r.With(auth).Post("/events/{id}/attend", so.Attend)
		r.With(auth).Get("/events/{id}/ticket", so.TicketStatus)
		r.With(auth).Post("/events/{id}/purchase", so.QuickPurchase)
		r.With(auth).Post("/events/{id}/tickets/purchase", so.Purchase)
		r.With(auth).Get("/tickets/my", so.MyTickets)
		r.With(auth).Get("/tickets/{id}/qr", so.QR)
		r.With(auth).Post("/tickets/{id}/checkin", so.Checkin)

		b := d.Business
		r.With(auth).Post("/business/apply", b.Apply)
		r.With(auth).Get("/business/me", b.Me)
		r.With(auth).Get("/business/animations", b.Animations)
		r.With(auth).Patch("/business/pin", b.UpdatePin)
		r.Get("/admin/api/business", b.AdminBusinesses)
		r.Get("/admin/api/quests", b.AdminQuests)
		r.Post("/admin/business/{id}/review", b.Review)
		r.Post("/admin/animation-sets", b.AddAnimation)
		r.With(middleware.OptionalAuth(d.Verifier)).Get("/quests/nearby", b.Nearby)
		r.With(middleware.OptionalAuth(d.Verifier)).Get("/quests/{id}", b.Quest)
		r.With(auth).Post("/quests", b.CreateQuest)
		r.With(auth).Post("/quests/{id}/points/{pid}/checkin", b.QuestCheckin)
		r.With(auth).Get("/quests/{id}/points/{pid}/receipt-code", b.ReceiptCode)
		r.Post("/admin/quests/{id}/review", b.ReviewQuest)

		f := d.Friends
		r.With(auth).Get("/friends", f.List)
		r.With(auth).Post("/friends/location", f.Share)
		r.With(auth).Delete("/friends/location", f.Stop)
		r.With(auth).Get("/friends/locations", f.Locations)
		r.With(auth).Post("/friends/{id}/wave", f.Wave)
		r.With(auth).Post("/friends/request", f.Request)
		r.With(auth).Post("/friends/respond", f.Respond)
		r.With(auth).Get("/events/{id}/friends-going", f.FriendsGoing)
		r.With(auth).Post("/invitations", f.CreateInvitation)
		r.With(auth).Get("/invitations/{id}", f.Invitation)
		r.With(auth).Post("/invitations/{id}/rsvp", f.RSVP)
		r.With(auth).Get("/events/{id}/rsvp", f.Dashboard)
		r.Get("/i/{token}", f.ByToken)
		r.Post("/i/{token}/rsvp", f.RSVPByLink)

		g := d.Game
		r.Get("/districts/leaderboard", g.Districts)
		r.With(auth).Get("/game/profile", g.Profile)
		r.With(auth).Get("/game/missions", g.Missions)
		r.With(auth).Get("/map/fog", g.Fog)
		r.With(auth).Get("/game/leaderboard/users", g.Users)
		r.With(auth).Post("/capsules", g.CreateCapsule)
		r.With(auth).Get("/capsules/nearby", g.NearbyCapsules)
		r.With(auth).Post("/capsules/{id}/open", g.OpenCapsule)

		r.Get("/map/pulse", d.Pulse.Get)
		r.With(auth).Post("/map/ping", d.Pulse.Ping)

		r.With(auth).Post("/push/register", d.Push.Register)

		md, opt := d.Media, middleware.OptionalAuth(d.Verifier)
		r.With(opt).Get("/events/{id}/media", md.EventMedia)
		r.With(opt).Get("/media/{id}", md.Get)
		r.With(auth).Post("/media/presign", md.Presign)
		r.With(auth).Post("/media/confirm", md.Confirm)
		r.Put("/media/upload/*", md.Upload)
		r.Get("/media/files/*", md.File)
		r.With(opt).Get("/videos/now", md.Feed)
		r.With(auth).Post("/videos/{id}/react", md.React)
		r.With(auth).Post("/videos", md.CreateVideo)
		r.Post("/webhooks/mux", md.MuxWebhook)
		r.Post("/admin/push/test", d.Push.Test)

		r.Post("/auth/register", a.Register)
		r.Post("/auth/login", a.Login)
		r.Post("/auth/refresh", a.Refresh)
		r.Post("/auth/logout", a.Logout)
		r.Post("/auth/password/forgot", a.PasswordStub)
		r.Post("/auth/password/reset", a.PasswordStub)
		r.With(auth).Post("/auth/interests", a.Interests)

		r.Get("/organizers/{id}", a.Organizer)
		r.Get("/organizers/{id}/events", a.OrganizerEvents)
		r.With(auth).Post("/organizers/{id}/subscribe", a.Subscribe())
		r.With(auth).Delete("/organizers/{id}/subscribe", a.Unsubscribe())

		r.With(auth).Get("/users/me", a.Me)
		r.With(auth).Patch("/users/me", a.UpdateMe)
		r.With(auth).Get("/users/{id}/history", a.History)

		r.With(auth).Get("/feed", a.Feed)
		r.With(auth).Get("/notifications", a.Notifications)
		r.With(auth).Post("/notifications/read-all", a.ReadAll)
		r.With(auth).Get("/subscriptions", a.Subscriptions)
		r.With(auth).Get("/subscription-requests", a.SubscriptionRequests)
		r.With(auth).Post("/subscription-requests/{id}/approve", a.ApproveRequest())
		r.With(auth).Post("/subscription-requests/{id}/reject", a.RejectRequest())
		r.Get("/search", a.Search)

		d.MapData.MountConsole(r)
		r.Post("/admin/api/events/import", e.AdminImport)
		r.Get("/admin/api/events", e.AdminList)
		r.Post("/admin/events/{id}/review", e.AdminReview)

		if d.MapDataHere {
			m := d.MapData
			r.Get("/venues/{buildingId}", m.Venue)
			r.Post("/map/reports", m.SubmitReport)
			m.MountPlanEditor(r)
			r.Get("/admin/api/map-reports", m.AdminReports)
			r.Post("/admin/map-reports/{id}/resolve", m.ResolveReport)
		}
	})
	return r
}
