package event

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

// The largest field is the description (2,000 characters, up to 3 bytes each in Thai).
const maxBodyBytes = 16 << 10

type service interface {
	List(ctx context.Context, actor auth.Principal, status *Status) ([]Event, error)
	Get(ctx context.Context, actor auth.Principal, id uuid.UUID) (Event, error)
	Create(ctx context.Context, actor auth.Principal, in Input) (Event, error)
	Update(ctx context.Context, actor auth.Principal, id uuid.UUID, ch Change) (Event, error)
	ChangeStatus(ctx context.Context, actor auth.Principal, id uuid.UUID, status Status) (Event, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts /events/*. Every route needs a signed-in member;
// writes need MANAGER or above.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	manager := auth.RequireRole(auth.RoleManager)

	g := rg.Group("/events", requireAuth)
	g.GET("", h.list)
	g.GET("/:id", h.get)
	g.POST("", manager, h.create)
	g.PATCH("/:id", manager, h.update)
	g.PUT("/:id/status", manager, h.changeStatus)
}

func (h *Handler) list(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var status *Status
	if v := c.Query("status"); v != "" {
		s := Status(v)
		status = &s
	}
	events, err := h.svc.List(c.Request.Context(), actor, status)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": events})
}

func (h *Handler) get(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	e, err := h.svc.Get(c.Request.Context(), actor, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": e})
}

// createRequest: location and dress_rehearsal_date may be missing or "".
type createRequest struct {
	Title              string `json:"title"`
	Description        string `json:"description"`
	Location           string `json:"location"`
	RehearsalStartDate string `json:"rehearsal_start_date"`
	DressRehearsalDate string `json:"dress_rehearsal_date"`
	PerformanceDate    string `json:"performance_date"`
	SignupDeadline     string `json:"signup_deadline"`
	WeekendRehearsals  bool   `json:"weekend_rehearsals"`
}

func (h *Handler) create(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var req createRequest
	if !bindJSON(c, &req) {
		return
	}
	e, err := h.svc.Create(c.Request.Context(), actor, Input(req))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": e})
}

// updateRequest: a missing (or null) field is left unchanged; "" clears
// location or dress_rehearsal_date.
type updateRequest struct {
	Title              *string `json:"title"`
	Description        *string `json:"description"`
	Location           *string `json:"location"`
	RehearsalStartDate *string `json:"rehearsal_start_date"`
	DressRehearsalDate *string `json:"dress_rehearsal_date"`
	PerformanceDate    *string `json:"performance_date"`
	SignupDeadline     *string `json:"signup_deadline"`
	WeekendRehearsals  *bool   `json:"weekend_rehearsals"`
}

func (h *Handler) update(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req updateRequest
	if !bindJSON(c, &req) {
		return
	}
	e, err := h.svc.Update(c.Request.Context(), actor, id, Change(req))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": e})
}

func (h *Handler) changeStatus(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Status Status `json:"status"`
	}
	if !bindJSON(c, &req) {
		return
	}
	e, err := h.svc.ChangeStatus(c.Request.Context(), actor, id, req.Status)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": e})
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
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "not_found", "event not found")
	case errors.Is(err, ErrCancelled):
		httpx.Error(c, http.StatusConflict, "event_cancelled", "the event is cancelled; restore it before editing")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

func (h *Handler) actor(c *gin.Context) (auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("event: route registered without RequireAuth"))
	}
	return p, ok
}

// pathID parses :id; a malformed ID cannot exist, so it is a 404.
func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "not_found", "event not found")
		return uuid.Nil, false
	}
	return id, true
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
