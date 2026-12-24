package schedule

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

const maxBodyBytes = 2 << 10

type service interface {
	GetSettings(ctx context.Context, actor auth.Principal) (SettingsView, error)
	SaveSettings(ctx context.Context, actor auth.Principal, in Settings) (SettingsView, error)
	ResetSettings(ctx context.Context, actor auth.Principal) (SettingsView, error)
	GenerateWeek(ctx context.Context) (GenerateResult, error)
	WeekStatus(ctx context.Context, actor auth.Principal, rawWeek string) (WeekStatus, error)
	EventWeek(ctx context.Context, actor auth.Principal, eventID uuid.UUID, rawWeek string) (EventWeek, error)
}

// JobKeyHeader carries the shared secret of the scheduled job.
const JobKeyHeader = "X-Scheduler-Key"

type Handler struct {
	svc    service
	jobKey string
	logger *slog.Logger
}

// NewHandler: jobKey is the secret the scheduled job (GitHub Actions) sends
// in X-Scheduler-Key. When it is empty the job route is not mounted at all.
func NewHandler(svc service, jobKey string, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, jobKey: jobKey, logger: logger}
}

// RegisterRoutes mounts /schedule, /events/:id/schedule and /jobs. An
// event's schedule is for every signed-in member; the settings and a week's
// status need the management team; changing or resetting the settings
// needs the ADMIN. The weekly
// job has no member behind it, so it proves itself with the shared key
// instead of an access token.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	manager := auth.RequireRole(auth.RoleManager)
	admin := auth.RequireRole(auth.RoleAdmin)

	g := rg.Group("/schedule", requireAuth)
	g.GET("/settings", manager, h.getSettings)
	g.PUT("/settings", admin, h.saveSettings)
	g.DELETE("/settings", admin, h.resetSettings)
	g.GET("/weeks/status", manager, h.weekStatus)

	rg.GET("/events/:id/schedule", requireAuth, h.eventWeek)

	if h.jobKey != "" {
		rg.POST("/jobs/weekly-schedule", h.requireJobKey, h.generateWeek)
	}
}

func (h *Handler) weekStatus(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	st, err := h.svc.WeekStatus(c.Request.Context(), actor, c.Query("week"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": st})
}

func (h *Handler) eventWeek(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "not_found", "event not found")
		return
	}
	w, err := h.svc.EventWeek(c.Request.Context(), actor, id, c.Query("week"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": w})
}

// requireJobKey compares in constant time, so the key cannot be guessed
// from how long a wrong one takes to be refused.
func (h *Handler) requireJobKey(c *gin.Context) {
	got := c.GetHeader(JobKeyHeader)
	if subtle.ConstantTimeCompare([]byte(got), []byte(h.jobKey)) != 1 {
		httpx.Error(c, http.StatusUnauthorized, "unauthorized", "missing or invalid scheduler key")
		return
	}
	c.Next()
}

func (h *Handler) generateWeek(c *gin.Context) {
	res, err := h.svc.GenerateWeek(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res})
}

func (h *Handler) getSettings(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	v, err := h.svc.GetSettings(c.Request.Context(), actor)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": v})
}

// settingsRequest has a pointer for every value so a missing one is an
// error instead of silently becoming 0 (which would, for example, switch
// the fairness bonus off).
type settingsRequest struct {
	Weights *struct {
		Availability *float64 `json:"availability"`
		Mark         *float64 `json:"mark"`
		Fairness     *float64 `json:"fairness"`
		Practiced    *float64 `json:"practiced"`
	} `json:"weights"`
	Thresholds *struct {
		Normal    *float64 `json:"normal"`
		Important *float64 `json:"important"`
	} `json:"thresholds"`
	Limits *struct {
		PerWeek *int `json:"per_week"`
		PerDay  *int `json:"per_day"`
	} `json:"limits"`
}

func (r settingsRequest) settings() (Settings, error) {
	if r.Weights == nil {
		return Settings{}, invalid("weights", "is required")
	}
	if r.Thresholds == nil {
		return Settings{}, invalid("thresholds", "is required")
	}
	if r.Limits == nil {
		return Settings{}, invalid("limits", "is required")
	}
	var s Settings
	for _, f := range []struct {
		field string
		src   *float64
		dst   *float64
	}{
		{"weights.availability", r.Weights.Availability, &s.Weights.Availability},
		{"weights.mark", r.Weights.Mark, &s.Weights.Mark},
		{"weights.fairness", r.Weights.Fairness, &s.Weights.Fairness},
		{"weights.practiced", r.Weights.Practiced, &s.Weights.Practiced},
		{"thresholds.normal", r.Thresholds.Normal, &s.Thresholds.Normal},
		{"thresholds.important", r.Thresholds.Important, &s.Thresholds.Important},
	} {
		if f.src == nil {
			return Settings{}, invalid(f.field, "is required")
		}
		*f.dst = *f.src
	}
	if r.Limits.PerWeek == nil {
		return Settings{}, invalid("limits.per_week", "is required")
	}
	if r.Limits.PerDay == nil {
		return Settings{}, invalid("limits.per_day", "is required")
	}
	s.Limits = Limits{PerWeek: *r.Limits.PerWeek, PerDay: *r.Limits.PerDay}
	return s, nil
}

func (h *Handler) saveSettings(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var req settingsRequest
	if !bindJSON(c, &req) {
		return
	}
	in, err := req.settings()
	if err != nil {
		h.fail(c, err)
		return
	}
	v, err := h.svc.SaveSettings(c.Request.Context(), actor, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": v})
}

func (h *Handler) resetSettings(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	v, err := h.svc.ResetSettings(c.Request.Context(), actor)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": v})
}

// fail turns a service error into the HTTP response. The codes are stable so
// the frontend can show its own message for each one.
func (h *Handler) fail(c *gin.Context, err error) {
	var verr *ValidationError
	switch {
	case errors.As(err, &verr):
		httpx.Error(c, http.StatusBadRequest, "invalid_input", verr.Error())
	case errors.Is(err, auth.ErrForbidden):
		httpx.Error(c, http.StatusForbidden, "forbidden", "you do not have permission to do this")
	case errors.Is(err, event.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "not_found", "event not found")
	case errors.Is(err, ErrWeekNotLocked):
		httpx.Error(c, http.StatusConflict, "week_not_locked", "this week's free time is not locked yet (Monday 06:00 Bangkok)")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

func (h *Handler) actor(c *gin.Context) (auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("schedule: route registered without RequireAuth"))
	}
	return p, ok
}

// bindJSON limits the body and decodes it; on failure it has already
// written a 400 and returns false.
func bindJSON(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	if err := c.ShouldBindJSON(dst); err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_request", "request body must be valid JSON")
		return false
	}
	return true
}
