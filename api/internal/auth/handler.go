package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

const (
	refreshCookieName = "ku_refresh"
	// The browser sends the refresh cookie only to /api/v1/auth/*, never to the rest of the API.
	refreshCookiePath = "/api/v1/auth"

	// Short-lived cookies used only during Google sign-in.
	oauthCookieName  = "ku_oauth" // state + nonce + PKCE verifier, between /start and /callback
	linkCookieName   = "ku_link"  // link ticket, between /callback and /link
	googleCookiePath = "/api/v1/auth/google"
	oauthCookieTTL   = 10 * time.Minute

	maxBodyBytes = 4 << 10 // 4 KiB is plenty for these small JSON bodies

	// Frontend pages the callback redirects to. Relative paths: the browser
	// resolves them against the frontend origin the callback came through.
	pageHome  = "/"
	pageLink  = "/link"
	pageLogin = "/login"
)

type CookieConfig struct {
	// Secure must be true everywhere except plain-http local development.
	Secure bool
}

type googleAuth interface {
	AuthCodeURL(state, nonce, pkceVerifier string) string
	Exchange(ctx context.Context, code, pkceVerifier, nonce string) (GoogleIdentity, error)
}

type signInFlow interface {
	Complete(ctx context.Context, id GoogleIdentity) (SignInOutcome, error)
	Link(ctx context.Context, ticket, studentID string) (LoginResult, error)
	Me(ctx context.Context, id uuid.UUID) (UserSummary, error)
}

type sessionManager interface {
	Refresh(ctx context.Context, raw string) (TokenPair, error)
	Logout(ctx context.Context, raw string) error
	RevokeAll(ctx context.Context, userID uuid.UUID) error
}

type Handler struct {
	google   googleAuth
	signIn   signInFlow
	sessions sessionManager
	cookie   CookieConfig
	logger   *slog.Logger
}

func NewHandler(g googleAuth, s signInFlow, sessions sessionManager, cookie CookieConfig, logger *slog.Logger) *Handler {
	return &Handler{google: g, signIn: s, sessions: sessions, cookie: cookie, logger: logger}
}

// RegisterRoutes mounts /auth/*. requireAuth is RequireAuth(...), passed in
// so the handler does not build its own token verifier.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, requireAuth gin.HandlerFunc) {
	g := rg.Group("/auth")
	g.GET("/google/start", h.googleStart)
	g.GET("/google/callback", h.googleCallback)
	g.POST("/google/link", h.googleLink)

	g.POST("/refresh", h.refresh)
	g.POST("/logout", h.logout)
	g.POST("/logout-all", requireAuth, h.logoutAll)
	g.GET("/me", requireAuth, h.me)
}

type tokenResponse struct {
	AccessToken     string       `json:"access_token"`
	AccessExpiresAt time.Time    `json:"access_expires_at"`
	User            *UserSummary `json:"user,omitempty"`
}

// googleStart: the "Sign in with Google" button is a plain link to here.
// It remembers state, nonce and the PKCE verifier in a short-lived cookie,
// then redirects the browser to Google.
func (h *Handler) googleStart(c *gin.Context) {
	state, _, err1 := newRefreshToken() // 256 random bits, base64url
	nonce, _, err2 := newRefreshToken()
	if err := errors.Join(err1, err2); err != nil {
		httpx.InternalError(c, h.logger, err)
		return
	}
	verifier := oauth2.GenerateVerifier()

	h.setCookie(c, oauthCookieName, state+"."+nonce+"."+verifier, googleCookiePath, oauthCookieTTL,
		// Lax, not Strict: the callback is a top-level navigation coming from
		// accounts.google.com, and Strict cookies are not sent on that.
		http.SameSiteLaxMode)
	c.Redirect(http.StatusFound, h.google.AuthCodeURL(state, nonce, verifier))
}

// googleCallback: Google sends the browser back here with ?code&state.
// Every outcome ends in a redirect to a frontend page; nothing sensitive goes in the URL.
func (h *Handler) googleCallback(c *gin.Context) {
	stored, _ := c.Cookie(oauthCookieName)
	h.clearCookie(c, oauthCookieName, googleCookiePath, http.SameSiteLaxMode) // one use only

	if c.Query("error") != "" { // e.g. the user pressed Cancel at Google
		h.redirectLoginError(c, "google_cancelled")
		return
	}

	state, nonce, verifier, ok := splitOAuthCookie(stored)
	// state must match what we stored: proves this callback belongs to a
	// sign-in started in this browser (blocks login CSRF).
	if !ok || subtle.ConstantTimeCompare([]byte(state), []byte(c.Query("state"))) != 1 {
		h.logger.WarnContext(c.Request.Context(), "google callback: state missing or mismatched",
			slog.String("request_id", httpx.RequestIDFrom(c)))
		h.redirectLoginError(c, "google_failed")
		return
	}

	id, err := h.google.Exchange(c.Request.Context(), c.Query("code"), verifier, nonce)
	if err != nil {
		h.logger.WarnContext(c.Request.Context(), "google callback: exchange failed",
			slog.String("request_id", httpx.RequestIDFrom(c)), slog.String("err", err.Error()))
		h.redirectLoginError(c, "google_failed")
		return
	}

	out, err := h.signIn.Complete(c.Request.Context(), id)
	switch {
	case errors.Is(err, ErrNotKUAccount):
		h.redirectLoginError(c, "not_ku_account")
		return
	case errors.Is(err, ErrAccountInactive):
		h.redirectLoginError(c, "account_inactive")
		return
	case err != nil:
		h.logger.ErrorContext(c.Request.Context(), "google callback: sign-in failed",
			slog.String("request_id", httpx.RequestIDFrom(c)), slog.String("err", err.Error()))
		h.redirectLoginError(c, "server_error")
		return
	}

	if out.LinkTicket != "" {
		h.setCookie(c, linkCookieName, out.LinkTicket, googleCookiePath, linkTicketTTL, http.SameSiteStrictMode)
		c.Redirect(http.StatusFound, pageLink)
		return
	}
	// Signed in: the frontend gets its access token by calling /auth/refresh on load.
	h.setRefreshCookie(c, out.Result.Tokens.RefreshToken, out.Result.Tokens.RefreshExpiresAt)
	c.Redirect(http.StatusFound, pageHome)
}

type linkRequest struct {
	StudentID string `json:"student_id"`
}

// googleLink: first sign-in only. The /link page posts the student ID here.
func (h *Handler) googleLink(c *gin.Context) {
	ticket, err := c.Cookie(linkCookieName)
	if err != nil || ticket == "" {
		httpx.Error(c, http.StatusBadRequest, "link_expired", "sign in with Google again")
		return
	}
	var req linkRequest
	if !bindSmallJSON(c, &req) {
		return
	}

	res, err := h.signIn.Link(c.Request.Context(), ticket, req.StudentID)
	var tooMany *TooManyAttemptsError
	switch {
	case errors.As(err, &tooMany):
		c.Header("Retry-After", strconv.Itoa(int((tooMany.RetryAfter+time.Second-1)/time.Second)))
		httpx.Error(c, http.StatusTooManyRequests, "too_many_attempts", "too many tries; please wait and try again later, or contact a club manager")
		return
	case errors.Is(err, ErrLinkTicketInvalid):
		h.clearCookie(c, linkCookieName, googleCookiePath, http.SameSiteStrictMode)
		httpx.Error(c, http.StatusBadRequest, "link_expired", "this step has expired; sign in with Google again")
		return
	case errors.Is(err, ErrStudentNotFound):
		httpx.Error(c, http.StatusNotFound, "student_not_found", "this student ID is not in the club member list; contact a club manager")
		return
	case errors.Is(err, ErrStudentAlreadyLinked):
		httpx.Error(c, http.StatusConflict, "student_already_linked", "this student ID is already linked to another Google account; contact the admin if it is yours")
		return
	case errors.Is(err, ErrGoogleAccountTaken):
		httpx.Error(c, http.StatusConflict, "google_account_taken", "this Google account is already linked to another member")
		return
	case errors.Is(err, ErrAccountInactive):
		httpx.Error(c, http.StatusForbidden, "account_inactive", "this account is no longer active; contact a club manager")
		return
	case err != nil:
		httpx.InternalError(c, h.logger, err)
		return
	}

	h.clearCookie(c, linkCookieName, googleCookiePath, http.SameSiteStrictMode)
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
	u, err := h.signIn.Me(c.Request.Context(), p.UserID)
	if err != nil {
		httpx.InternalError(c, h.logger, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": u})
}

func (h *Handler) redirectLoginError(c *gin.Context, code string) {
	c.Redirect(http.StatusFound, pageLogin+"?error="+url.QueryEscape(code))
}

func splitOAuthCookie(v string) (state, nonce, verifier string, ok bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// bindSmallJSON limits the body and decodes it; on failure it has already
// written a 400 and returns false.
func bindSmallJSON(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	if err := c.ShouldBindJSON(dst); err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid_request", "request body must be valid JSON")
		return false
	}
	return true
}

func (h *Handler) setRefreshCookie(c *gin.Context, value string, expires time.Time) {
	h.setCookie(c, refreshCookieName, value, refreshCookiePath, time.Until(expires),
		http.SameSiteStrictMode) // never sent on requests started by other sites (CSRF)
}

func (h *Handler) clearRefreshCookie(c *gin.Context) {
	h.clearCookie(c, refreshCookieName, refreshCookiePath, http.SameSiteStrictMode)
}

// setCookie: every auth cookie is HttpOnly, so JavaScript (and XSS) can never read it.
func (h *Handler) setCookie(c *gin.Context, name, value, path string, ttl time.Duration, sameSite http.SameSite) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   h.cookie.Secure,
		SameSite: sameSite,
	})
}

func (h *Handler) clearCookie(c *gin.Context, name, path string, sameSite http.SameSite) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1, // delete now
		HttpOnly: true,
		Secure:   h.cookie.Secure,
		SameSite: sameSite,
	})
}
