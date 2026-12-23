package schedule

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

const maxBodyBytes = 2 << 10

type service interface {
	GetSettings(ctx context.Context, actor auth.Principal) (SettingsView, error)
	SaveSettings(ctx context.Context, actor auth.Principal, in Settings) (SettingsView, error)
	ResetSettings(ctx context.Context, actor auth.Principal) (SettingsView, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts /schedule. Reading the settings needs the
// management team; changing or resetting them needs the ADMIN.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	manager := auth.RequireRole(auth.RoleManager)
	admin := auth.RequireRole(auth.RoleAdmin)

	g := rg.Group("/schedule", requireAuth)
	g.GET("/settings", manager, h.getSettings)
	g.PUT("/settings", admin, h.saveSettings)
	g.DELETE("/settings", admin, h.resetSettings)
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
