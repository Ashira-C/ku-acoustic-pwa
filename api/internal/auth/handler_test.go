package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAuth struct {
	result LoginResult
	err    error
}

func (f *fakeAuth) Login(context.Context, string, string) (LoginResult, error) {
	return f.result, f.err
}
func (f *fakeAuth) Me(context.Context, uuid.UUID) (UserSummary, error) { return f.result.User, nil }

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
	router     *gin.Engine
	auth       *fakeAuth
	sessions   *fakeSessions
	activation *fakeActivation
	access     *AccessTokens
}

func newHandlerEnv(t *testing.T) *handlerEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	access, err := NewAccessTokens(testSecret, 15*time.Minute)
	require.NoError(t, err)

	env := &handlerEnv{auth: &fakeAuth{}, sessions: &fakeSessions{}, activation: &fakeActivation{}, access: access}
	h := NewHandler(env.auth, env.sessions, env.activation, CookieConfig{Secure: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	env.router = gin.New()
	h.RegisterRoutes(env.router.Group("/api/v1"), RequireAuth(access))
	return env
}

func (e *handlerEnv) do(method, path, body string, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func refreshCookieFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == refreshCookieName {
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

func TestLoginEndpointSetsSecureCookie(t *testing.T) {
	env := newHandlerEnv(t)
	exp := time.Now().Add(14 * 24 * time.Hour)
	env.auth.result = LoginResult{
		Tokens: TokenPair{AccessToken: "acc", AccessExpiresAt: time.Now().Add(15 * time.Minute), RefreshToken: "ref", RefreshExpiresAt: exp},
		User:   UserSummary{ID: uuid.New(), StudentID: "6610000001", Role: RoleMember},
	}

	w := env.do(http.MethodPost, "/api/v1/auth/login", `{"student_id":"6610000001","password":"pw"}`, nil, "")
	require.Equal(t, http.StatusOK, w.Code)

	c := refreshCookieFrom(t, w)
	require.NotNil(t, c)
	assert.Equal(t, "ref", c.Value)
	assert.Equal(t, refreshCookiePath, c.Path)
	assert.True(t, c.HttpOnly)
	assert.True(t, c.Secure)
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
	assert.Greater(t, c.MaxAge, 0)

	// The refresh token must never appear in the JSON body, only in the cookie.
	assert.NotContains(t, w.Body.String(), `"ref"`)
	assert.Contains(t, w.Body.String(), `"access_token":"acc"`)
}

func TestLoginEndpointErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		authErr    error
		wantStatus int
		wantCode   string
	}{
		{"not json", `student_id=1`, nil, http.StatusBadRequest, "invalid_request"},
		{"bad credentials", `{"student_id":"1","password":"x"}`, ErrInvalidCredentials, http.StatusUnauthorized, "invalid_credentials"},
		{"inactive", `{"student_id":"1","password":"x"}`, ErrAccountInactive, http.StatusForbidden, "account_inactive"},
		{"busy", `{"student_id":"1","password":"x"}`, ErrBusy, http.StatusServiceUnavailable, "server_busy"},
		{"unexpected", `{"student_id":"1","password":"x"}`, errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newHandlerEnv(t)
			env.auth.err = tt.authErr
			w := env.do(http.MethodPost, "/api/v1/auth/login", tt.body, nil, "")
			assert.Equal(t, tt.wantStatus, w.Code)
			assert.Equal(t, tt.wantCode, errorCode(t, w))
			assert.Nil(t, refreshCookieFrom(t, w), "no cookie on failure")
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

			w := env.do(http.MethodPost, "/api/v1/auth/refresh", "", tt.cookie, "")
			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
			}

			c := refreshCookieFrom(t, w)
			switch tt.wantCookie {
			case "set":
				require.NotNil(t, c)
				assert.Equal(t, "new-token", c.Value)
				assert.Equal(t, "old-token", env.sessions.gotRefresh)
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

	w := env.do(http.MethodPost, "/api/v1/auth/logout", "", &http.Cookie{Name: refreshCookieName, Value: "tok"}, "")
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, []string{"tok"}, env.sessions.loggedOut)
	c := refreshCookieFrom(t, w)
	require.NotNil(t, c)
	assert.Less(t, c.MaxAge, 0)

	// Without a cookie it still succeeds: the user is logged out either way.
	w = env.do(http.MethodPost, "/api/v1/auth/logout", "", nil, "")
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestProtectedAuthEndpoints(t *testing.T) {
	env := newHandlerEnv(t)
	user := UserSummary{ID: uuid.New(), StudentID: "6610000001", Role: RoleAdmin}
	env.auth.result.User = user
	token, _, err := env.access.Issue(Principal{UserID: user.ID, Role: user.Role})
	require.NoError(t, err)

	// Without an access token both are rejected.
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, "/api/v1/auth/me", "", nil, "").Code)
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodPost, "/api/v1/auth/logout-all", "", nil, "").Code)

	w := env.do(http.MethodGet, "/api/v1/auth/me", "", nil, token)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"student_id":"6610000001"`)

	w = env.do(http.MethodPost, "/api/v1/auth/logout-all", "", nil, token)
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, []uuid.UUID{user.ID}, env.sessions.revokedAll)
}

type fakeActivation struct {
	requestErr  error
	verifyErr   error
	completeRes LoginResult
	completeErr error
}

func (f *fakeActivation) Request(context.Context, string, string) error { return f.requestErr }
func (f *fakeActivation) Verify(context.Context, string, string) (string, error) {
	return "ticket-123", f.verifyErr
}
func (f *fakeActivation) Complete(context.Context, string, string) (LoginResult, error) {
	return f.completeRes, f.completeErr
}

func TestActivationEndpoints(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		body       string
		setup      func(*fakeActivation)
		wantStatus int
		wantCode   string
	}{
		{"request accepted", "/api/v1/auth/activation/request", `{"student_id":"1","email":"a@ku.th"}`, nil, http.StatusAccepted, ""},
		{"request bad email", "/api/v1/auth/activation/request", `{"student_id":"1","email":"a@gmail.com"}`,
			func(f *fakeActivation) { f.requestErr = ErrInvalidEmail }, http.StatusBadRequest, "invalid_email"},
		{"request not json", "/api/v1/auth/activation/request", `nope`, nil, http.StatusBadRequest, "invalid_request"},
		{"verify ok", "/api/v1/auth/activation/verify", `{"student_id":"1","code":"123456"}`, nil, http.StatusOK, ""},
		{"verify wrong code", "/api/v1/auth/activation/verify", `{"student_id":"1","code":"000000"}`,
			func(f *fakeActivation) { f.verifyErr = ErrOTPInvalid }, http.StatusBadRequest, "invalid_code"},
		{"complete weak password", "/api/v1/auth/activation/complete", `{"activation_token":"t","password":"x"}`,
			func(f *fakeActivation) { f.completeErr = &WeakPasswordError{Reason: "too short"} }, http.StatusBadRequest, "weak_password"},
		{"complete expired", "/api/v1/auth/activation/complete", `{"activation_token":"t","password":"x"}`,
			func(f *fakeActivation) { f.completeErr = ErrTicketInvalid }, http.StatusBadRequest, "activation_expired"},
		{"complete already activated", "/api/v1/auth/activation/complete", `{"activation_token":"t","password":"x"}`,
			func(f *fakeActivation) { f.completeErr = ErrAlreadyActivated }, http.StatusConflict, "already_activated"},
		{"complete email taken", "/api/v1/auth/activation/complete", `{"activation_token":"t","password":"x"}`,
			func(f *fakeActivation) { f.completeErr = ErrEmailTaken }, http.StatusConflict, "email_taken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newHandlerEnv(t)
			if tt.setup != nil {
				tt.setup(env.activation)
			}
			w := env.do(http.MethodPost, tt.path, tt.body, nil, "")
			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
			}
		})
	}
}

func TestActivationCompleteSignsIn(t *testing.T) {
	env := newHandlerEnv(t)
	env.activation.completeRes = LoginResult{
		Tokens: TokenPair{AccessToken: "acc", RefreshToken: "ref", RefreshExpiresAt: time.Now().Add(time.Hour)},
		User:   UserSummary{ID: uuid.New(), StudentID: "6610000010", Role: RoleMember},
	}

	w := env.do(http.MethodPost, "/api/v1/auth/activation/complete", `{"activation_token":"t","password":"a good long password"}`, nil, "")
	require.Equal(t, http.StatusOK, w.Code)
	c := refreshCookieFrom(t, w)
	require.NotNil(t, c, "activation ends signed in, same as login")
	assert.Equal(t, "ref", c.Value)
	assert.Contains(t, w.Body.String(), `"access_token":"acc"`)
}
