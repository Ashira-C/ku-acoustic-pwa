package song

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

// The largest body is the players list: 40 pairs of UUIDs.
const maxBodyBytes = 8 << 10

type service interface {
	List(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error)
	Get(ctx context.Context, actor auth.Principal, songID uuid.UUID) (Song, error)
	Create(ctx context.Context, actor auth.Principal, eventID uuid.UUID, in Input) (List, error)
	Update(ctx context.Context, actor auth.Principal, songID uuid.UUID, ch Change) (List, error)
	Delete(ctx context.Context, actor auth.Principal, songID uuid.UUID) (List, error)
	SetPlayers(ctx context.Context, actor auth.Principal, songID uuid.UUID, players []Assignment) (List, error)
	Publish(ctx context.Context, actor auth.Principal, eventID uuid.UUID, published bool) (List, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the song routes. Every write answers with the event's
// whole updated song list, so the Event page refreshes in one step.
//   - /events/:id/songs              list (any member) and add (management team)
//   - /events/:id/songs/publication  announce or hide the list (management team)
//   - /songs/:id                     one song (any member), edit and delete
//   - /songs/:id/players             who plays which part (management team)
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	manager := auth.RequireRole(auth.RoleManager)

	ev := rg.Group("/events/:id", requireAuth)
	ev.GET("/songs", h.list)
	ev.POST("/songs", manager, h.create)
	ev.PUT("/songs/publication", manager, h.publish)

	s := rg.Group("/songs/:id", requireAuth)
	s.GET("", h.get)
	s.PATCH("", manager, h.update)
	s.DELETE("", manager, h.delete)
	s.PUT("/players", manager, h.setPlayers)
}

func (h *Handler) list(c *gin.Context) {
	actor, eventID, ok := h.withEvent(c)
	if !ok {
		return
	}
	h.respond(c, http.StatusOK, func(ctx context.Context) (List, error) {
		return h.svc.List(ctx, actor, eventID)
	})
}

type createRequest struct {
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Important bool   `json:"important"`
}

func (h *Handler) create(c *gin.Context) {
	actor, eventID, ok := h.withEvent(c)
	if !ok {
		return
	}
	var req createRequest
	if !bindJSON(c, &req) {
		return
	}
	h.respond(c, http.StatusCreated, func(ctx context.Context) (List, error) {
		return h.svc.Create(ctx, actor, eventID, Input(req))
	})
}

func (h *Handler) publish(c *gin.Context) {
	actor, eventID, ok := h.withEvent(c)
	if !ok {
		return
	}
	var req struct {
		Published *bool `json:"published"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.Published == nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_input", "published: must be true or false")
		return
	}
	h.respond(c, http.StatusOK, func(ctx context.Context) (List, error) {
		return h.svc.Publish(ctx, actor, eventID, *req.Published)
	})
}

func (h *Handler) get(c *gin.Context) {
	actor, songID, ok := h.withSong(c)
	if !ok {
		return
	}
	s, err := h.svc.Get(c.Request.Context(), actor, songID)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": s})
}

// updateRequest: a missing (or null) field is left unchanged; "" clears artist.
type updateRequest struct {
	Title     *string `json:"title"`
	Artist    *string `json:"artist"`
	Important *bool   `json:"important"`
}

func (h *Handler) update(c *gin.Context) {
	actor, songID, ok := h.withSong(c)
	if !ok {
		return
	}
	var req updateRequest
	if !bindJSON(c, &req) {
		return
	}
	h.respond(c, http.StatusOK, func(ctx context.Context) (List, error) {
		return h.svc.Update(ctx, actor, songID, Change(req))
	})
}

func (h *Handler) delete(c *gin.Context) {
	actor, songID, ok := h.withSong(c)
	if !ok {
		return
	}
	h.respond(c, http.StatusOK, func(ctx context.Context) (List, error) {
		return h.svc.Delete(ctx, actor, songID)
	})
}

func (h *Handler) setPlayers(c *gin.Context) {
	actor, songID, ok := h.withSong(c)
	if !ok {
		return
	}
	var req struct {
		Players *[]Assignment `json:"players"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.Players == nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_input", "players: required ([] takes everyone off the song)")
		return
	}
	h.respond(c, http.StatusOK, func(ctx context.Context) (List, error) {
		return h.svc.SetPlayers(ctx, actor, songID, *req.Players)
	})
}

func (h *Handler) respond(c *gin.Context, status int, call func(ctx context.Context) (List, error)) {
	l, err := call(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(status, gin.H{"data": l})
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
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "song_not_found", "song not found")
	case errors.Is(err, event.ErrCancelled):
		httpx.Error(c, http.StatusConflict, "event_cancelled", "the event is cancelled; restore it first")
	case errors.Is(err, ErrNotSignedUp):
		httpx.Error(c, http.StatusConflict, "not_signed_up", "every player must have signed up for the event in that part")
	case errors.Is(err, ErrMemberInactive):
		httpx.Error(c, http.StatusConflict, "member_inactive", "the member is not active")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

func (h *Handler) actor(c *gin.Context) (auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("song: route registered without RequireAuth"))
	}
	return p, ok
}

func (h *Handler) withEvent(c *gin.Context) (auth.Principal, uuid.UUID, bool) {
	actor, ok := h.actor(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, false
	}
	id, ok := parseID(c, "not_found", "event not found")
	return actor, id, ok
}

func (h *Handler) withSong(c *gin.Context) (auth.Principal, uuid.UUID, bool) {
	actor, ok := h.actor(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, false
	}
	id, ok := parseID(c, "song_not_found", "song not found")
	return actor, id, ok
}

// parseID parses :id; a malformed ID cannot exist, so it is a 404.
func parseID(c *gin.Context, code, message string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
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
