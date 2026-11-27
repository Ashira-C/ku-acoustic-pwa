package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

const (
	refreshCookieName = "ku_refresh"
	// The browser sends the cookie only to these endpoints, never to the rest of the API.
	refreshCookiePath = "/api/v1/auth"
	maxLoginBodyBytes = 4 << 10 // 4 KiB is plenty for a student ID and a password
)

type CookieConfig struct {
	// Secure must be true everywhere except plain-http local development.
	Secure bool
}

type authenticator interface {
	Login(ctx context.Context, studentID, password string) (LoginResult, error)
	Me(ctx context.Context, id uuid.UUID) (UserSummary, error)
}

type sessionManager interface {
	Refresh(ctx context.Context, raw string) (TokenPair, error)
	Logout(ctx context.Context, raw string) error
	RevokeAll(ctx context.Context, userID uuid.UUID) error
}

type Handler struct {
	auth     authenticator
	sessions sessionManager
	cookie   CookieConfig
	logger   *slog.Logger
}

func NewHandler(a authenticator, s sessionManager, cookie CookieConfig, logger *slog.Logger) *Handler {
	return &Handler{auth: a, sessions: s, cookie: cookie, logger: logger}
}

// RegisterRoutes mounts /auth/*. requireAuth is RequireAuth(...), passed in
// so the handler does not build its own token verifier.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	g := rg.Group("/auth")
	g.POST("/login", h.login)
	g.POST("/refresh", h.refresh)
	g.POST("/logout", h.logout)
	g.POST("/logout-all", requireAuth, h.logoutAll)
	g.GET("/me", requireAuth, h.me)
}

type loginRequest struct {
	StudentID string `json:"student_id"`
	Password  string `json:"password"`
}

type tokenResponse struct {
	AccessToken     string       `json:"access_token"`
	AccessExpiresAt time.Time    `json:"access_expires_at"`
	User            *UserSummary `json:"user,omitempty"`
}

func (h *Handler) login(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBodyBytes)
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_request", "request body must be JSON with student_id and password")
		return
	}

	res, err := h.auth.Login(c.Request.Context(), req.StudentID, req.Password)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		httpx.Error(c, http.StatusUnauthorized, "invalid_credentials",
			"student ID or password is incorrect; if you have never signed in, activate your account first")
		return
	case errors.Is(err, ErrAccountInactive):
		httpx.Error(c, http.StatusForbidden, "account_inactive", "this account is no longer active; contact a club manager")
		return
	case errors.Is(err, ErrBusy):
		// Every hashing slot stayed busy: a login burst or an attack. Ask the client to retry.
		c.Header("Retry-After", "5")
		httpx.Error(c, http.StatusServiceUnavailable, "server_busy", "too many sign-ins right now, please try again")
		return
	case err != nil:
		httpx.InternalError(c, h.logger, err)
		return
	}

	h.setRefreshCookie(c, res.Tokens.RefreshToken, res.Tokens.RefreshExpiresAt)
	c.JSON(http.StatusOK, gin.H{"data": tokenResponse{
		AccessToken:     res.Tokens.AccessToken,
		AccessExpiresAt: res.Tokens.AccessExpiresAt,
		User:            &res.User,
	}})
}

func (h *Handler) refresh(c *gin.Context) {
	raw, err := c.Cookie(refreshCookieName)
	if err != nil || raw == "" {
		httpx.Error(c, http.StatusUnauthorized, "invalid_refresh_token", "not signed in")
		return
	}

	pair, err := h.sessions.Refresh(c.Request.Context(), raw)
	switch {
	case errors.Is(err, ErrRefreshTokenRotated):
		// Another tab refreshed a moment ago; the browser already has the new cookie.
		// Keep the cookie. The frontend retries once; if that also says "rotated",
		// it calls /logout and sends the user to the login page.
		httpx.Error(c, http.StatusUnauthorized, "refresh_token_rotated", "session was just refreshed, retry once")
		return
	case errors.Is(err, ErrRefreshTokenReused):
		h.logger.WarnContext(c.Request.Context(), "security: refresh token reuse detected, session family revoked",
			slog.String("request_id", httpx.RequestIDFrom(c)))
		h.clearRefreshCookie(c)
		httpx.Error(c, http.StatusUnauthorized, "invalid_refresh_token", "session expired, please sign in again")
		return
	case errors.Is(err, ErrInvalidRefreshToken):
		h.clearRefreshCookie(c)
		httpx.Error(c, http.StatusUnauthorized, "invalid_refresh_token", "session expired, please sign in again")
		return
	case err != nil:
		httpx.InternalError(c, h.logger, err)
		return
	}

	h.setRefreshCookie(c, pair.RefreshToken, pair.RefreshExpiresAt)
	c.JSON(http.StatusOK, gin.H{"data": tokenResponse{
		AccessToken:     pair.AccessToken,
		AccessExpiresAt: pair.AccessExpiresAt,
	}})
}

// logout works without an access token: it may have expired already,
// and the refresh cookie alone identifies the session to end.
func (h *Handler) logout(c *gin.Context) {
	if raw, err := c.Cookie(refreshCookieName); err == nil && raw != "" {
		if err := h.sessions.Logout(c.Request.Context(), raw); err != nil {
			httpx.InternalError(c, h.logger, err)
			return
		}
	}
	h.clearRefreshCookie(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) logoutAll(c *gin.Context) {
	p, ok := PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("logout-all: route registered without RequireAuth"))
		return
	}
	if err := h.sessions.RevokeAll(c.Request.Context(), p.UserID); err != nil {
		httpx.InternalError(c, h.logger, err)
		return
	}
	h.clearRefreshCookie(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) me(c *gin.Context) {
	p, ok := PrincipalFrom(c)
	if !ok {
		httpx.InternalError(c, h.logger, errors.New("me: route registered without RequireAuth"))
		return
	}
	u, err := h.auth.Me(c.Request.Context(), p.UserID)
	if err != nil {
		httpx.InternalError(c, h.logger, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": u})
}

func (h *Handler) setRefreshCookie(c *gin.Context, value string, expires time.Time) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     refreshCookieName,
		Value:    value,
		Path:     refreshCookiePath,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true, // JavaScript can never read it, so XSS cannot steal it
		Secure:   h.cookie.Secure,
		SameSite: http.SameSiteStrictMode, // never sent on requests started by other sites (CSRF)
	})
}

func (h *Handler) clearRefreshCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     refreshCookiePath,
		MaxAge:   -1, // delete now
		HttpOnly: true,
		Secure:   h.cookie.Secure,
		SameSite: http.SameSiteStrictMode,
	})
}
