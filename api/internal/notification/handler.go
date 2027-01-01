package notification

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

// The only body is one id.
const maxBodyBytes = 1 << 10

type service interface {
	List(ctx context.Context, actor auth.Principal, before *uuid.UUID) (Page, error)
	Unread(ctx context.Context, actor auth.Principal) (Unread, error)
	MarkRead(ctx context.Context, actor auth.Principal, id uuid.UUID) (Unread, error)
	MarkAllRead(ctx context.Context, actor auth.Principal, upTo uuid.UUID) (Unread, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts /notifications/*: always the caller's own inbox, so
// every signed-in member may use all of them. The writes are PUT because
// repeating them changes nothing.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	g := rg.Group("/notifications", requireAuth)
	g.GET("", h.list)
	g.GET("/unread-count", h.unread)
	g.PUT("/read", h.markAllRead)
	g.PUT("/:id/read", h.markRead)
}

func (h *Handler) list(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var before *uuid.UUID
	if v := c.Query("before"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, "invalid_input", "before: must be a notification id")
			return
		}
		before = &id
	}
	p, err := h.svc.List(c.Request.Context(), actor, before)
	h.respond(c, p, err)
}

func (h *Handler) unread(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	u, err := h.svc.Unread(c.Request.Context(), actor)
	h.respond(c, u, err)
}

func (h *Handler) markRead(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil { // a malformed ID cannot exist
		h.respond(c, nil, ErrNotFound)
		return
	}
	u, err := h.svc.MarkRead(c.Request.Context(), actor, id)
	h.respond(c, u, err)
}

type markAllReadRequest struct {
	UpTo string `json:"up_to"`
}

func (h *Handler) markAllRead(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	var req markAllReadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_request", "request body must be valid JSON")
		return
	}
	upTo, err := uuid.Parse(req.UpTo)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_input", "up_to: must be a notification id")
		return
	}
	u, err := h.svc.MarkAllRead(c.Request.Context(), actor, upTo)
	h.respond(c, u, err)
}

func (h *Handler) respond(c *gin.Context, data any, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"data": data})
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "notification_not_found", "notification not found")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

func (h *Handler) actor(c *gin.Context) (auth.Principal, bool) {
	actor, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("notification: route registered without RequireAuth"))
	}
	return actor, ok
}
