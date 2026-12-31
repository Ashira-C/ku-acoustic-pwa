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

// Enough for the longest comment in Thai (3 bytes a letter).
const maxBodyBytes = 8 << 10

type service interface {
	List(ctx context.Context, actor auth.Principal, songID uuid.UUID) (List, error)
	AddLink(ctx context.Context, actor auth.Principal, songID uuid.UUID, in LinkInput) (List, error)
	Delete(ctx context.Context, actor auth.Principal, id uuid.UUID) (List, error)

	ListComments(ctx context.Context, actor auth.Principal, clipID uuid.UUID) (CommentList, error)
	AddComment(ctx context.Context, actor auth.Principal, clipID uuid.UUID, content string) (CommentList, error)
	EditComment(ctx context.Context, actor auth.Principal, id uuid.UUID, content string) (CommentList, error)
	DeleteComment(ctx context.Context, actor auth.Principal, id uuid.UUID) (CommentList, error)
}

type Handler struct {
	svc    service
	logger *slog.Logger
}

func NewHandler(svc service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// RegisterRoutes mounts the clip routes. All of them are open to every member;
// who may change which clip or comment depends on who wrote it, so the service
// decides. Every write answers with the whole updated list (the song's clips,
// or the clip's comments).
//   - /songs/:id/clips     list and add a link
//   - /clips/:id           delete (own clip, or any clip for the management team)
//   - /clips/:id/comments  list and add
//   - /comments/:id        edit (own) and delete (own, or any for the team)
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	s := rg.Group("/songs/:id/clips", requireAuth)
	s.GET("", h.list)
	s.POST("", h.addLink)

	cl := rg.Group("/clips/:id", requireAuth)
	cl.DELETE("", h.delete)
	cl.GET("/comments", h.listComments)
	cl.POST("/comments", h.addComment)

	cm := rg.Group("/comments/:id", requireAuth)
	cm.PATCH("", h.editComment)
	cm.DELETE("", h.deleteComment)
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
	if !bindJSON(c, &req) {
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

func (h *Handler) listComments(c *gin.Context) {
	actor, clipID, ok := h.withID(c, "clip_not_found", "clip not found")
	if !ok {
		return
	}
	l, err := h.svc.ListComments(c.Request.Context(), actor, clipID)
	h.respond(c, http.StatusOK, l, err)
}

type commentRequest struct {
	Content string `json:"content"`
}

func (h *Handler) addComment(c *gin.Context) {
	actor, clipID, ok := h.withID(c, "clip_not_found", "clip not found")
	if !ok {
		return
	}
	var req commentRequest
	if !bindJSON(c, &req) {
		return
	}
	l, err := h.svc.AddComment(c.Request.Context(), actor, clipID, req.Content)
	h.respond(c, http.StatusCreated, l, err)
}

func (h *Handler) editComment(c *gin.Context) {
	actor, id, ok := h.withID(c, "comment_not_found", "comment not found")
	if !ok {
		return
	}
	var req commentRequest
	if !bindJSON(c, &req) {
		return
	}
	l, err := h.svc.EditComment(c.Request.Context(), actor, id, req.Content)
	h.respond(c, http.StatusOK, l, err)
}

func (h *Handler) deleteComment(c *gin.Context) {
	actor, id, ok := h.withID(c, "comment_not_found", "comment not found")
	if !ok {
		return
	}
	l, err := h.svc.DeleteComment(c.Request.Context(), actor, id)
	h.respond(c, http.StatusOK, l, err)
}

// respond writes a List or a CommentList, or the error.
func (h *Handler) respond(c *gin.Context, status int, data any, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(status, gin.H{"data": data})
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
		httpx.Error(c, http.StatusNotFound, "clip_not_found", "clip not found")
	case errors.Is(err, ErrCommentNotFound):
		httpx.Error(c, http.StatusNotFound, "comment_not_found", "comment not found")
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
