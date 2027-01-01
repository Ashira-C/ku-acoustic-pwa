package server

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/availability"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/clip"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/health"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/notification"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/part"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/room"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/schedule"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/signup"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/user"
)

type Deps struct {
	Logger  *slog.Logger
	Health  *health.Handler
	Parts   *part.Handler
	Auth    *auth.Handler
	Users   *user.Handler
	Events  *event.Handler
	Signups *signup.Handler
	Songs   *song.Handler
	Clips   *clip.Handler
	// Availability is members' free time for rehearsals.
	Availability *availability.Handler
	Rooms        *room.Handler
	// Schedule is the weekly rehearsal scheduler (settings for now).
	Schedule *schedule.Handler
	// Notifications is each member's own mailbox.
	Notifications *notification.Handler

	// RequireAuth rejects requests without a valid access token.
	RequireAuth gin.HandlerFunc
}

func NewRouter(d Deps) *gin.Engine {
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.AccessLog(d.Logger), gin.Recovery())

	r.NoRoute(func(c *gin.Context) {
		httpx.Error(c, http.StatusNotFound, "not_found", "route not found")
	})

	r.GET("/health", d.Health.Live)
	r.GET("/ready", d.Health.Ready)

	v1 := r.Group("/api/v1", httpx.NoStore())
	d.Parts.RegisterRoutes(v1)
	d.Auth.RegisterRoutes(v1, d.RequireAuth)
	d.Users.RegisterRoutes(v1, d.RequireAuth)
	d.Events.RegisterRoutes(v1, d.RequireAuth)
	d.Signups.RegisterRoutes(v1, d.RequireAuth)
	d.Songs.RegisterRoutes(v1, d.RequireAuth)
	d.Clips.RegisterRoutes(v1, d.RequireAuth)
	d.Availability.RegisterRoutes(v1, d.RequireAuth)
	d.Rooms.RegisterRoutes(v1, d.RequireAuth)
	d.Schedule.RegisterRoutes(v1, d.RequireAuth)
	d.Notifications.RegisterRoutes(v1, d.RequireAuth)

	return r
}
