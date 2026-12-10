package user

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

type service interface {
	UnlinkGoogle(ctx context.Context, actor auth.Principal, targetID uuid.UUID) error
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts /users/*. Every route needs a signed-in user;
// each route then states the minimum role it needs.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	g := rg.Group("/users", requireAuth)
	g.DELETE("/:id/google-link", auth.RequireRole(auth.RoleAdmin), h.unlinkGoogle)
}

func (h *Handler) unlinkGoogle(c *gin.Context) {
	actor, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("unlink: route registered without RequireAuth"))
		return
	}
	targetID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "not_found", "user not found")
		return
	}

	err = h.svc.UnlinkGoogle(c.Request.Context(), actor, targetID)
	switch {
	case errors.Is(err, ErrCannotUnlinkSelf):
		httpx.Error(c, http.StatusConflict, "cannot_unlink_self", "you cannot unlink your own Google account")
		return
	case errors.Is(err, auth.ErrForbidden):
		httpx.Error(c, http.StatusForbidden, "forbidden", "you do not have permission to do this")
		return
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "not_found", "user not found")
		return
	case err != nil:
		httpx.InternalError(c, h.logger, err)
		return
	}
	c.Status(http.StatusNoContent)
}
