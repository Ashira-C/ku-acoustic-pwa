package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGoogle struct {
	gotState, gotNonce, gotVerifier string
	identity                        GoogleIdentity
	exchangeErr                     error
}

func (f *fakeGoogle) AuthCodeURL(state, nonce, verifier string) string {
	f.gotState, f.gotNonce, f.gotVerifier = state, nonce, verifier
	return "https://accounts.google.com/o/oauth2/auth?state=" + url.QueryEscape(state)
}

func (f *fakeGoogle) Exchange(_ context.Context, _, verifier, nonce string) (GoogleIdentity, error) {
	f.gotVerifier, f.gotNonce = verifier, nonce
	return f.identity, f.exchangeErr
}

type fakeSignIn struct {
	outcome     SignInOutcome
	completeErr error
	linkRes     LoginResult
	linkErr     error
	gotTicket   string
	me          UserSummary
}

func (f *fakeSignIn) Complete(context.Context, GoogleIdentity) (SignInOutcome, error) {
	return f.outcome, f.completeErr
}

func (f *fakeSignIn) Link(_ context.Context, ticket, _ string) (LoginResult, error) {
	f.gotTicket = ticket
	return f.linkRes, f.linkErr
}

func (f *fakeSignIn) Me(context.Context, uuid.UUID) (UserSummary, error) { return f.me, nil }

type fakeSessions struct {
	refreshPair TokenPair
	refreshErr  error
	gotRefresh  string
	loggedOut   []string
	revokedAll  []uuid.UUID
}

func (f *fakeSessions) Refresh(_ context.Context, raw string) (TokenPair, error) {
	f.gotRefresh = raw
	return f.refreshPair, f.refreshErr
}

func (f *fakeSessions) Logout(_ context.Context, raw string) error {
	f.loggedOut = append(f.loggedOut, raw)
	return nil
}

func (f *fakeSessions) RevokeAll(_ context.Context, id uuid.UUID) error {
	f.revokedAll = append(f.revokedAll, id)
	return nil
}

type handlerEnv struct {
	router   *gin.Engine
	google   *fakeGoogle
	signIn   *fakeSignIn
	sessions *fakeSessions
	access   *AccessTokens
}

func newHandlerEnv(t *testing.T) *handlerEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	access, err := NewAccessTokens(testSecret, 15*time.Minute)
	require.NoError(t, err)

	env := &handlerEnv{google: &fakeGoogle{}, signIn: &fakeSignIn{}, sessions: &fakeSessions{}, access: access}
	h := NewHandler(env.google, env.signIn, env.sessions, CookieConfig{Secure: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	env.router = gin.New()
	h.RegisterRoutes(env.router.Group("/api/v1"), RequireAuth(access))
	return env
}

func (e *handlerEnv) do(method, path, body string, cookies []*http.Cookie, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func cookieFrom(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body.Error.Code
}

// startSignIn runs /google/start and returns the oauth cookie and the state sent to Google.
func startSignIn(t *testing.T, env *handlerEnv) (*http.Cookie, string) {
	t.Helper()
	w := env.do(http.MethodGet, "/api/v1/auth/google/start", "", nil, "")
	require.Equal(t, http.StatusFound, w.Code)
	c := cookieFrom(w, oauthCookieName)
	require.NotNil(t, c)
	return c, env.google.gotState
}

func TestGoogleStart(t *testing.T) {
	env := newHandlerEnv(t)
	w := env.do(http.MethodGet, "/api/v1/auth/google/start", "", nil, "")

	assert.Equal(t, http.StatusFound, w.Code)
	assert.True(t, strings.HasPrefix(w.Header().Get("Location"), "https://accounts.google.com/"))

	c := cookieFrom(w, oauthCookieName)
	require.NotNil(t, c)
	assert.True(t, c.HttpOnly)
	assert.True(t, c.Secure)
	assert.Equal(t, http.SameSiteLaxMode, c.SameSite, "must survive the redirect back from Google")
	assert.Equal(t, googleCookiePath, c.Path)
	assert.Equal(t, env.google.gotState+"."+env.google.gotNonce+"."+env.google.gotVerifier, c.Value)

	// Fresh random values every time.
	firstState := env.google.gotState
	env.do(http.MethodGet, "/api/v1/auth/google/start", "", nil, "")
	assert.NotEqual(t, firstState, env.google.gotState)
}

func TestGoogleCallbackSignsInLinkedMember(t *testing.T) {
	env := newHandlerEnv(t)
	oauth, state := startSignIn(t, env)
	wantNonce, wantVerifier := env.google.gotNonce, env.google.gotVerifier
	env.signIn.outcome = SignInOutcome{Result: &LoginResult{
		Tokens: TokenPair{RefreshToken: "ref", RefreshExpiresAt: time.Now().Add(time.Hour)},
	}}

	w := env.do(http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), "", []*http.Cookie{oauth}, "")

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, pageHome, w.Header().Get("Location"))
	assert.Equal(t, wantNonce, env.google.gotNonce, "nonce from the cookie is checked against the ID token")
	assert.Equal(t, wantVerifier, env.google.gotVerifier, "PKCE verifier from the cookie")

	ref := cookieFrom(w, refreshCookieName)
	require.NotNil(t, ref)
	assert.Equal(t, "ref", ref.Value)
	assert.Equal(t, http.SameSiteStrictMode, ref.SameSite)
	assert.NotContains(t, w.Header().Get("Location"), "ref", "no token in the URL")

	used := cookieFrom(w, oauthCookieName)
	require.NotNil(t, used)
	assert.Less(t, used.MaxAge, 0, "oauth cookie is single use")
}

func TestGoogleCallbackFirstSignInGoesToLinkPage(t *testing.T) {
	env := newHandlerEnv(t)
	oauth, state := startSignIn(t, env)
	env.signIn.outcome = SignInOutcome{LinkTicket: "ticket-xyz"}

	w := env.do(http.MethodGet, "/api/v1/auth/google/callback?code=abc&state="+url.QueryEscape(state), "", []*http.Cookie{oauth}, "")

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, pageLink, w.Header().Get("Location"))
	link := cookieFrom(w, linkCookieName)
	require.NotNil(t, link)
	assert.Equal(t, "ticket-xyz", link.Value)
	assert.True(t, link.HttpOnly)
	assert.Nil(t, cookieFrom(w, refreshCookieName), "not signed in yet")
}

func TestGoogleCallbackFailures(t *testing.T) {
	tests := []struct {
		name      string
		query     func(state string) string
		noCookie  bool
		exchange  error
		complete  error
		wantError string
	}{
		{"user cancelled", func(string) string { return "?error=access_denied" }, false, nil, nil, "google_cancelled"},
		{"state mismatch (login CSRF)", func(string) string { return "?code=abc&state=attacker" }, false, nil, nil, "google_failed"},
		{"no oauth cookie", func(s string) string { return "?code=abc&state=" + url.QueryEscape(s) }, true, nil, nil, "google_failed"},
		{"exchange fails", func(s string) string { return "?code=abc&state=" + url.QueryEscape(s) }, false, errors.New("bad code"), nil, "google_failed"},
		{"not a KU account", func(s string) string { return "?code=abc&state=" + url.QueryEscape(s) }, false, nil, ErrNotKUAccount, "not_ku_account"},
		{"inactive", func(s string) string { return "?code=abc&state=" + url.QueryEscape(s) }, false, nil, ErrAccountInactive, "account_inactive"},
		{"unexpected", func(s string) string { return "?code=abc&state=" + url.QueryEscape(s) }, false, nil, errors.New("db down"), "server_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newHandlerEnv(t)
			oauth, state := startSignIn(t, env)
			env.google.exchangeErr = tt.exchange
			env.signIn.completeErr = tt.complete
			var cookies []*http.Cookie
			if !tt.noCookie {
				cookies = []*http.Cookie{oauth}
			}

			w := env.do(http.MethodGet, "/api/v1/auth/google/callback"+tt.query(state), "", cookies, "")

			assert.Equal(t, http.StatusFound, w.Code)
			assert.Equal(t, pageLogin+"?error="+tt.wantError, w.Header().Get("Location"))
			assert.Nil(t, cookieFrom(w, refreshCookieName))
		})
	}
}

func TestGoogleLink(t *testing.T) {
	ticket := &http.Cookie{Name: linkCookieName, Value: "ticket-xyz"}
	tests := []struct {
		name       string
		cookie     *http.Cookie
		body       string
		linkErr    error
		wantStatus int
		wantCode   string
	}{
		{"success", ticket, `{"student_id":"6610000001"}`, nil, http.StatusOK, ""},
		{"no ticket cookie", nil, `{"student_id":"6610000001"}`, nil, http.StatusBadRequest, "link_expired"},
		{"not json", ticket, `nope`, nil, http.StatusBadRequest, "invalid_request"},
		{"ticket expired", ticket, `{"student_id":"1"}`, ErrLinkTicketInvalid, http.StatusBadRequest, "link_expired"},
		{"not in list", ticket, `{"student_id":"1"}`, ErrStudentNotFound, http.StatusNotFound, "student_not_found"},
		{"already linked", ticket, `{"student_id":"1"}`, ErrStudentAlreadyLinked, http.StatusConflict, "student_already_linked"},
		{"google account taken", ticket, `{"student_id":"1"}`, ErrGoogleAccountTaken, http.StatusConflict, "google_account_taken"},
		{"inactive", ticket, `{"student_id":"1"}`, ErrAccountInactive, http.StatusForbidden, "account_inactive"},
		{"too many attempts", ticket, `{"student_id":"1"}`, &TooManyAttemptsError{RetryAfter: 90 * time.Second}, http.StatusTooManyRequests, "too_many_attempts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newHandlerEnv(t)
			env.signIn.linkErr = tt.linkErr
			env.signIn.linkRes = LoginResult{
				Tokens: TokenPair{AccessToken: "acc", RefreshToken: "ref", RefreshExpiresAt: time.Now().Add(time.Hour)},
				User:   UserSummary{ID: uuid.New(), StudentID: "6610000001", Role: RoleMember},
			}
			var cookies []*http.Cookie
			if tt.cookie != nil {
				cookies = []*http.Cookie{tt.cookie}
			}

			w := env.do(http.MethodPost, "/api/v1/auth/google/link", tt.body, cookies, "")

			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
				assert.Nil(t, cookieFrom(w, refreshCookieName))
				return
			}
			assert.Equal(t, "ticket-xyz", env.signIn.gotTicket)
			assert.Contains(t, w.Body.String(), `"access_token":"acc"`)
			assert.NotContains(t, w.Body.String(), `"ref"`, "refresh token only in the cookie")
			require.NotNil(t, cookieFrom(w, refreshCookieName))
			link := cookieFrom(w, linkCookieName)
			require.NotNil(t, link)
			assert.Less(t, link.MaxAge, 0, "link ticket cleared after use")
		})
	}
}

func TestRefreshEndpoint(t *testing.T) {
	cookie := &http.Cookie{Name: refreshCookieName, Value: "old-token"}

	tests := []struct {
		name       string
		cookie     *http.Cookie
		err        error
		wantStatus int
		wantCode   string
		wantCookie string // "set", "cleared", or "untouched"
	}{
		{"success", cookie, nil, http.StatusOK, "", "set"},
		{"no cookie", nil, nil, http.StatusUnauthorized, "invalid_refresh_token", "untouched"},
		{"invalid", cookie, ErrInvalidRefreshToken, http.StatusUnauthorized, "invalid_refresh_token", "cleared"},
		{"reused", cookie, ErrRefreshTokenReused, http.StatusUnauthorized, "invalid_refresh_token", "cleared"},
		{"rotated by another tab", cookie, ErrRefreshTokenRotated, http.StatusUnauthorized, "refresh_token_rotated", "untouched"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newHandlerEnv(t)
			env.sessions.refreshErr = tt.err
			env.sessions.refreshPair = TokenPair{AccessToken: "acc2", RefreshToken: "new-token", RefreshExpiresAt: time.Now().Add(time.Hour)}
			var cookies []*http.Cookie
			if tt.cookie != nil {
				cookies = []*http.Cookie{tt.cookie}
			}

			w := env.do(http.MethodPost, "/api/v1/auth/refresh", "", cookies, "")
			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
			}

			c := cookieFrom(w, refreshCookieName)
			switch tt.wantCookie {
			case "set":
				require.NotNil(t, c)
				assert.Equal(t, "new-token", c.Value)
				assert.Equal(t, "old-token", env.sessions.gotRefresh)
				assert.True(t, c.HttpOnly)
				assert.Equal(t, refreshCookiePath, c.Path)
			case "cleared":
				require.NotNil(t, c)
				assert.Equal(t, "", c.Value)
				assert.Less(t, c.MaxAge, 0)
			case "untouched":
				assert.Nil(t, c)
			}
		})
	}
}

func TestLogoutEndpoint(t *testing.T) {
	env := newHandlerEnv(t)

	w := env.do(http.MethodPost, "/api/v1/auth/logout", "", []*http.Cookie{{Name: refreshCookieName, Value: "tok"}}, "")
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, []string{"tok"}, env.sessions.loggedOut)
	c := cookieFrom(w, refreshCookieName)
	require.NotNil(t, c)
	assert.Less(t, c.MaxAge, 0)

	// Without a cookie it still succeeds: the user is logged out either way.
	w = env.do(http.MethodPost, "/api/v1/auth/logout", "", nil, "")
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestProtectedAuthEndpoints(t *testing.T) {
	env := newHandlerEnv(t)
	user := UserSummary{ID: uuid.New(), StudentID: "6610000001", Role: RoleAdmin}
	env.signIn.me = user
	token, _, err := env.access.Issue(Principal{UserID: user.ID, Role: user.Role})
	require.NoError(t, err)

	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, "/api/v1/auth/me", "", nil, "").Code)
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodPost, "/api/v1/auth/logout-all", "", nil, "").Code)

	w := env.do(http.MethodGet, "/api/v1/auth/me", "", nil, token)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"student_id":"6610000001"`)

	w = env.do(http.MethodPost, "/api/v1/auth/logout-all", "", nil, token)
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, []uuid.UUID{user.ID}, env.sessions.revokedAll)
}

func TestGoogleLinkTooManyAttemptsSetsRetryAfter(t *testing.T) {
	env := newHandlerEnv(t)
	env.signIn.linkErr = &TooManyAttemptsError{RetryAfter: 1500 * time.Millisecond}

	w := env.do(http.MethodPost, "/api/v1/auth/google/link", `{"student_id":"1"}`,
		[]*http.Cookie{{Name: linkCookieName, Value: "t"}}, "")

	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Equal(t, "2", w.Header().Get("Retry-After"), "rounded up to whole seconds")
}
