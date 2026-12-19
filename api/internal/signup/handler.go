package signup

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

// The only body (management sign-up) holds at most 7 part IDs.
const maxBodyBytes = 4 << 10

type service interface {
	List(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error)
	SignUp(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error)
	Withdraw(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error)
	SetFor(ctx context.Context, actor auth.Principal, eventID, userID uuid.UUID, partIDs *[]uuid.UUID) (List, error)
	RemoveFor(ctx context.Context, actor auth.Principal, eventID, userID uuid.UUID) (List, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the sign-up routes under /events/:id. Every write
// answers with the whole updated list, so the page refreshes in one step.
//   - /signup              the caller's own sign-up (any member, no body: the
//     parts come from their profile)
//   - /signups/:userId     someone's sign-up, by the management team (body
//     optional: {"part_ids": [...]} for parts other than the profile's)
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	manager := auth.RequireRole(auth.RoleManager)

	g := rg.Group("/events/:id", requireAuth)
	g.GET("/signups", h.list)
	g.PUT("/signup", h.signUp)
	g.DELETE("/signup", h.withdraw)
	g.PUT("/signups/:userId", manager, h.setFor)
	g.DELETE("/signups/:userId", manager, h.removeFor)
}

// partsRequest: a missing body or missing part_ids means "profile parts".
type partsRequest struct {
	PartIDs *[]uuid.UUID `json:"part_ids"`
}

func (h *Handler) list(c *gin.Context) {
	actor, eventID, ok := h.common(c)
	if !ok {
		return
	}
	h.respond(c, func(ctx context.Context) (List, error) {
		return h.svc.List(ctx, actor, eventID)
	})
}

func (h *Handler) signUp(c *gin.Context) {
	actor, eventID, ok := h.common(c)
	if !ok {
		return
	}
	h.respond(c, func(ctx context.Context) (List, error) {
		return h.svc.SignUp(ctx, actor, eventID)
	})
}

func (h *Handler) withdraw(c *gin.Context) {
	actor, eventID, ok := h.common(c)
	if !ok {
		return
	}
	h.respond(c, func(ctx context.Context) (List, error) {
		return h.svc.Withdraw(ctx, actor, eventID)
	})
}

func (h *Handler) setFor(c *gin.Context) {
	actor, eventID, ok := h.common(c)
	if !ok {
		return
	}
	userID, ok := parseID(c, "userId", "member_not_found", "member not found")
	if !ok {
		return
	}
	var req partsRequest
	if c.Request.ContentLength != 0 && !bindJSON(c, &req) {
		return
	}
	h.respond(c, func(ctx context.Context) (List, error) {
		return h.svc.SetFor(ctx, actor, eventID, userID, req.PartIDs)
	})
}

func (h *Handler) removeFor(c *gin.Context) {
	actor, eventID, ok := h.common(c)
	if !ok {
		return
	}
	userID, ok := parseID(c, "userId", "member_not_found", "member not found")
	if !ok {
		return
	}
	h.respond(c, func(ctx context.Context) (List, error) {
		return h.svc.RemoveFor(ctx, actor, eventID, userID)
	})
}

func (h *Handler) respond(c *gin.Context, call func(ctx context.Context) (List, error)) {
	l, err := call(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": l})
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
	case errors.Is(err, ErrMemberNotFound):
		httpx.Error(c, http.StatusNotFound, "member_not_found", "member not found")
	case errors.Is(err, event.ErrCancelled):
		httpx.Error(c, http.StatusConflict, "event_cancelled", "the event is cancelled; restore it first")
	case errors.Is(err, ErrSignupClosed):
		httpx.Error(c, http.StatusConflict, "signup_closed", "sign-up for this event is closed; ask the management team")
	case errors.Is(err, ErrMemberInactive):
		httpx.Error(c, http.StatusConflict, "member_inactive", "the member is not active")
	case errors.Is(err, ErrNoParts):
		httpx.Error(c, http.StatusConflict, "no_parts", "the member has no parts in their profile; the management team adds them first")
	case errors.Is(err, ErrAssignedToSong):
		httpx.Error(c, http.StatusConflict, "assigned_to_song", "the member plays that part in a song of this event; take them off the song first")
	case errors.Is(err, ErrUnknownPart):
		httpx.Error(c, http.StatusBadRequest, "unknown_part", "one of the parts does not exist")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

// common reads the signed-in member and the event ID of every route.
func (h *Handler) common(c *gin.Context) (auth.Principal, uuid.UUID, bool) {
	actor, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("signup: route registered without RequireAuth"))
		return auth.Principal{}, uuid.Nil, false
	}
	eventID, ok := parseID(c, "id", "not_found", "event not found")
	return actor, eventID, ok
}

// parseID parses a path ID; a malformed ID cannot exist, so it is a 404.
func parseID(c *gin.Context, param, code, message string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(param))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, code, message)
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
