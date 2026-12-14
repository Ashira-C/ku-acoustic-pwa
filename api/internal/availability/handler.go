package availability

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

// The largest body is a full week: 7 days × 12 ranges.
const maxBodyBytes = 16 << 10

type service interface {
	MyWeek(ctx context.Context, actor auth.Principal, week string) (Week, error)
	SaveMyWeek(ctx context.Context, actor auth.Principal, week string, days []DayInput) (Week, error)
	SongWeek(ctx context.Context, actor auth.Principal, songID uuid.UUID, week string) (SongWeek, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the availability routes. ?week= is any date in the
// week (Monday to Sunday); without it, the current week (Bangkok time).
//   - /availability/me         the caller's own free time (any member)
//   - /songs/:id/availability  when each player of a song is free (management team)
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	manager := auth.RequireRole(auth.RoleManager)

	g := rg.Group("", requireAuth)
	g.GET("/availability/me", h.getMine)
	g.PUT("/availability/me", h.saveMine)
	g.GET("/songs/:id/availability", manager, h.song)
}

func (h *Handler) getMine(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	w, err := h.svc.MyWeek(c.Request.Context(), actor, c.Query("week"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": w})
}

func (h *Handler) saveMine(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var req struct {
		Days *[]DayInput `json:"days"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_request", "request body must be valid JSON")
		return
	}
	if req.Days == nil {
		// A missing list is not "busy all week": that is "days": [].
		httpx.Error(c, http.StatusBadRequest, "invalid_input", "days: required ([] means not free any day)")
		return
	}
	w, err := h.svc.SaveMyWeek(c.Request.Context(), actor, c.Query("week"), *req.Days)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": w})
}

func (h *Handler) song(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	songID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "song_not_found", "song not found")
		return
	}
	w, err := h.svc.SongWeek(c.Request.Context(), actor, songID, c.Query("week"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": w})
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
	case errors.Is(err, ErrSongNotFound):
		httpx.Error(c, http.StatusNotFound, "song_not_found", "song not found")
	case errors.Is(err, ErrWeekLocked):
		httpx.Error(c, http.StatusConflict, "week_locked", "this week's schedule is already made; free time can no longer change")
	case errors.Is(err, ErrMemberInactive):
		httpx.Error(c, http.StatusConflict, "member_inactive", "the member is not active")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

func (h *Handler) actor(c *gin.Context) (auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("availability: route registered without RequireAuth"))
	}
	return p, ok
}
