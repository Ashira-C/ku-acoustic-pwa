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

// Request bodies are tiny (a few fields, at most 7 part IDs).
const maxBodyBytes = 8 << 10

type service interface {
	List(ctx context.Context, status *Status) ([]Member, error)
	Get(ctx context.Context, id uuid.UUID) (Member, error)
	Create(ctx context.Context, actor auth.Principal, in NewMember) (Member, error)
	UpdateProfile(ctx context.Context, actor auth.Principal, id uuid.UUID, ch ProfileChange) (Member, error)
	ChangeRole(ctx context.Context, actor auth.Principal, id uuid.UUID, role auth.Role) (Member, error)
	ChangeStatus(ctx context.Context, actor auth.Principal, id uuid.UUID, status Status) (Member, error)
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
	manager := auth.RequireRole(auth.RoleManager)
	admin := auth.RequireRole(auth.RoleAdmin)

	g := rg.Group("/users", requireAuth)
	g.GET("", manager, h.list)
	g.POST("", manager, h.create)
	g.GET("/:id", manager, h.get)
	g.PATCH("/:id", manager, h.updateProfile)
	g.PUT("/:id/role", manager, h.changeRole)
	g.PUT("/:id/status", manager, h.changeStatus)
	g.DELETE("/:id/google-link", admin, h.unlinkGoogle)
}

func (h *Handler) list(c *gin.Context) {
	var status *Status
	if v := c.Query("status"); v != "" {
		s := Status(v)
		status = &s
	}
	members, err := h.svc.List(c.Request.Context(), status)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": members})
}

func (h *Handler) get(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	m, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": m})
}

type createRequest struct {
	StudentID string      `json:"student_id"`
	Name      string      `json:"name"`
	Nickname  string      `json:"nickname"`
	PartIDs   []uuid.UUID `json:"part_ids"`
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
	m, err := h.svc.Create(c.Request.Context(), actor, NewMember{
		StudentID: req.StudentID,
		Name:      req.Name,
		Nickname:  req.Nickname,
		PartIDs:   req.PartIDs,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": m})
}

// updateRequest: a missing (or null) field is left unchanged.
type updateRequest struct {
	StudentID *string      `json:"student_id"`
	Name      *string      `json:"name"`
	Nickname  *string      `json:"nickname"`
	PartIDs   *[]uuid.UUID `json:"part_ids"`
}

func (h *Handler) updateProfile(c *gin.Context) {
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
	m, err := h.svc.UpdateProfile(c.Request.Context(), actor, id, ProfileChange(req))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": m})
}

func (h *Handler) changeRole(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Role auth.Role `json:"role"`
	}
	if !bindJSON(c, &req) {
		return
	}
	m, err := h.svc.ChangeRole(c.Request.Context(), actor, id, req.Role)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": m})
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
	m, err := h.svc.ChangeStatus(c.Request.Context(), actor, id, req.Status)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": m})
}

func (h *Handler) unlinkGoogle(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.svc.UnlinkGoogle(c.Request.Context(), actor, id); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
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
		httpx.Error(c, http.StatusNotFound, "not_found", "user not found")
	case errors.Is(err, ErrUnknownPart):
		httpx.Error(c, http.StatusBadRequest, "unknown_part", "one of the parts does not exist")
	case errors.Is(err, ErrStudentIDTaken):
		httpx.Error(c, http.StatusConflict, "student_id_taken", "this student ID already belongs to another member")
	case errors.Is(err, ErrStudentIDLocked):
		httpx.Error(c, http.StatusConflict, "student_id_locked", "the student ID cannot change after the member has linked their Google account")
	case errors.Is(err, ErrLastAdmin):
		httpx.Error(c, http.StatusConflict, "last_admin", "the club must keep at least one active admin")
	case errors.Is(err, ErrCannotChangeOwnStatus):
		httpx.Error(c, http.StatusConflict, "cannot_change_own_status", "you cannot change your own status")
	case errors.Is(err, ErrCannotUnlinkSelf):
		httpx.Error(c, http.StatusConflict, "cannot_unlink_self", "you cannot unlink your own Google account")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

func (h *Handler) actor(c *gin.Context) (auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("user: route registered without RequireAuth"))
	}
	return p, ok
}

// pathID parses :id; a malformed ID cannot exist, so it is a 404.
func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "not_found", "user not found")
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
