package clip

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
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
)

const maxBodyBytes = 4 << 10

type service interface {
	List(ctx context.Context, actor auth.Principal, songID uuid.UUID) (List, error)
	AddLink(ctx context.Context, actor auth.Principal, songID uuid.UUID, in LinkInput) (List, error)
	Delete(ctx context.Context, actor auth.Principal, id uuid.UUID) (List, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the clip routes. All of them are open to every member;
// who may delete which clip depends on the clip, so the service decides. Every
// write answers with the song's whole updated clip list.
//   - /songs/:id/clips  list and add a link
//   - /clips/:id        delete (own clip, or any clip for the management team)
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	s := rg.Group("/songs/:id/clips", requireAuth)
	s.GET("", h.list)
	s.POST("", h.addLink)

	rg.DELETE("/clips/:id", requireAuth, h.delete)
}

func (h *Handler) list(c *gin.Context) {
	actor, songID, ok := h.withID(c, "song_not_found", "song not found")
	if !ok {
		return
	}
	l, err := h.svc.List(c.Request.Context(), actor, songID)
	h.respond(c, http.StatusOK, l, err)
}

type addLinkRequest struct {
	URL        string `json:"url"`
	Note       string `json:"note"`
	RecordedOn string `json:"recorded_on"`
}

func (h *Handler) addLink(c *gin.Context) {
	actor, songID, ok := h.withID(c, "song_not_found", "song not found")
	if !ok {
		return
	}
	var req addLinkRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_request", "request body must be valid JSON")
		return
	}
	l, err := h.svc.AddLink(c.Request.Context(), actor, songID, LinkInput(req))
	h.respond(c, http.StatusCreated, l, err)
}

func (h *Handler) delete(c *gin.Context) {
	actor, id, ok := h.withID(c, "clip_not_found", "clip not found")
	if !ok {
		return
	}
	l, err := h.svc.Delete(c.Request.Context(), actor, id)
	h.respond(c, http.StatusOK, l, err)
}

func (h *Handler) respond(c *gin.Context, status int, l List, err error) {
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
		httpx.Error(c, http.StatusForbidden, "forbidden", "only the member who added the clip or the management team can delete it")
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "clip_not_found", "clip not found")
	case errors.Is(err, song.ErrNotFound), errors.Is(err, event.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "song_not_found", "song not found")
	case errors.Is(err, event.ErrCancelled):
		httpx.Error(c, http.StatusConflict, "event_cancelled", "the event is cancelled; restore it first")
	default:
		httpx.InternalError(c, h.logger, err)
	}
}

// withID reads the caller and :id; a malformed ID cannot exist, so it is a 404.
func (h *Handler) withID(c *gin.Context, code, message string) (auth.Principal, uuid.UUID, bool) {
	actor, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("clip: route registered without RequireAuth"))
		return auth.Principal{}, uuid.Nil, false
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusNotFound, code, message)
		return auth.Principal{}, uuid.Nil, false
	}
	return actor, id, true
}
