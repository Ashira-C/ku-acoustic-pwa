package schedule

import (
	"context"
	"encoding/json"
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

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// fakeService records what the handler passed in and returns err.
type fakeService struct {
	err     error
	called  string
	got     Settings
	gotWeek string
}

func (f *fakeService) GetSettings(context.Context, auth.Principal) (SettingsView, error) {
	f.called = "GetSettings"
	return SettingsView{}, f.err
}

func (f *fakeService) SaveSettings(_ context.Context, _ auth.Principal, in Settings) (SettingsView, error) {
	f.called, f.got = "SaveSettings", in
	return SettingsView{Settings: in}, f.err
}

func (f *fakeService) ResetSettings(context.Context, auth.Principal) (SettingsView, error) {
	f.called = "ResetSettings"
	return SettingsView{}, f.err
}

func (f *fakeService) WeekStatus(_ context.Context, _ auth.Principal, rawWeek string) (WeekStatus, error) {
	f.called, f.gotWeek = "WeekStatus", rawWeek
	return WeekStatus{}, f.err
}

func (f *fakeService) EventWeek(_ context.Context, _ auth.Principal, _ uuid.UUID, rawWeek string) (EventWeek, error) {
	f.called, f.gotWeek = "EventWeek", rawWeek
	return EventWeek{Sessions: []SessionView{}}, f.err
}

func (f *fakeService) GenerateWeek(context.Context) (GenerateResult, error) {
	f.called = "GenerateWeek"
	return GenerateResult{Created: true}, f.err
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

const testJobKey = "test-scheduler-key-at-least-32-bytes!"

func newTestServer(t *testing.T, svcErr error) *testServer {
	return newTestServerWithKey(t, svcErr, testJobKey)
}

func newTestServerWithKey(t *testing.T, svcErr error, jobKey string) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("schedule-handler-test-secret-32-bytes", 15*time.Minute)
	require.NoError(t, err)

	svc := &fakeService{err: svcErr}
	r := gin.New()
	NewHandler(svc, jobKey, slog.New(slog.NewTextHandler(io.Discard, nil))).
		RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))
	return &testServer{t: t, access: access, svc: svc, router: r}
}

func (s *testServer) do(method, path string, role auth.Role, body string) (int, string) {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if role != "" {
		tok, _, err := s.access.Issue(auth.Principal{UserID: uuid.New(), Role: role})
		require.NoError(s.t, err)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)

	var resp struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp.Error.Code
}

const path = "/api/v1/schedule/settings"

const validBody = `{
	"weights": {"availability": 100, "mark": 12.5, "fairness": 0, "practiced": 20},
	"thresholds": {"normal": 0.66, "important": 0.6},
	"limits": {"per_week": 3, "per_day": 2}
}`

func TestRouteRoles(t *testing.T) {
	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodGet, path, "", "")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = s.do(http.MethodGet, path, auth.RoleMember, "")
	assert.Equal(t, http.StatusForbidden, code, "member")
	code, _ = s.do(http.MethodGet, path, auth.RoleManager, "")
	assert.Equal(t, http.StatusOK, code, "the management team may read")

	for _, tt := range []struct{ method, body, call string }{
		{http.MethodPut, validBody, "SaveSettings"},
		{http.MethodDelete, "", "ResetSettings"},
	} {
		t.Run(tt.call, func(t *testing.T) {
			s := newTestServer(t, nil)
			code, _ := s.do(tt.method, path, auth.RoleManager, tt.body)
			assert.Equal(t, http.StatusForbidden, code, "manager")
			assert.Empty(t, s.svc.called)

			code, _ = s.do(tt.method, path, auth.RoleAdmin, tt.body)
			assert.Equal(t, http.StatusOK, code)
			assert.Equal(t, tt.call, s.svc.called)
		})
	}
}

func TestSaveBody(t *testing.T) {
	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodPut, path, auth.RoleAdmin, validBody)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, Settings{
		Weights:    Weights{Availability: 100, Mark: 12.5, Fairness: 0, Practiced: 20},
		Thresholds: Thresholds{Normal: 0.66, Important: 0.6},
		Limits:     Limits{PerWeek: 3, PerDay: 2},
	}, s.svc.got, "0 is kept as 0 (fairness switched off), not treated as missing")

	for _, tt := range []struct{ name, body, want string }{
		{"weights missing", `{"thresholds":{"normal":0.75,"important":0.6},"limits":{"per_week":2,"per_day":2}}`, "invalid_input"},
		{
			"one value missing",
			`{"weights":{"availability":100,"mark":10,"practiced":20},"thresholds":{"normal":0.75,"important":0.6},"limits":{"per_week":2,"per_day":2}}`,
			"invalid_input",
		},
		{
			"limit missing",
			`{"weights":{"availability":100,"mark":10,"fairness":10,"practiced":20},"thresholds":{"normal":0.75,"important":0.6},"limits":{"per_week":2}}`,
			"invalid_input",
		},
		{"not JSON", `{"weights":`, "invalid_request"},
		{
			"limit is not a whole number",
			`{"weights":{"availability":100,"mark":10,"fairness":10,"practiced":20},"thresholds":{"normal":0.75,"important":0.6},"limits":{"per_week":2.5,"per_day":2}}`,
			"invalid_request",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestServer(t, nil)
			code, errCode := s.do(http.MethodPut, path, auth.RoleAdmin, tt.body)
			assert.Equal(t, http.StatusBadRequest, code)
			assert.Equal(t, tt.want, errCode)
			assert.Empty(t, s.svc.called, "the service is not called")
		})
	}
}

func TestErrorCodes(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "limits.per_day", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			code, errCode := s.do(http.MethodPut, path, auth.RoleAdmin, validBody)
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCode, errCode)
		})
	}
}

const jobPath = "/api/v1/jobs/weekly-schedule"

func (s *testServer) job(key string) (int, string) {
	req := httptest.NewRequest(http.MethodPost, jobPath, nil)
	if key != "" {
		req.Header.Set(JobKeyHeader, key)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	var resp struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp.Error.Code
}

func TestWeeklyJobKey(t *testing.T) {
	s := newTestServer(t, nil)

	code, errCode := s.job("")
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.Equal(t, "unauthorized", errCode)
	code, _ = s.job("wrong-key")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = s.job(testJobKey[:len(testJobKey)-1])
	assert.Equal(t, http.StatusUnauthorized, code, "a prefix of the key is not the key")
	assert.Empty(t, s.svc.called)

	code, _ = s.job(testJobKey)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "GenerateWeek", s.svc.called)
}

func TestWeeklyJobNeedsNoAccessToken(t *testing.T) {
	s := newTestServer(t, nil)
	tok, _, err := s.access.Issue(auth.Principal{UserID: uuid.New(), Role: auth.RoleAdmin})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, jobPath, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code, "even the ADMIN's token does not replace the key")
}

func TestWeeklyJobDisabledWithoutKey(t *testing.T) {
	s := newTestServerWithKey(t, nil, "")
	code, _ := s.job("")
	assert.Equal(t, http.StatusNotFound, code, "route not mounted")
	assert.Empty(t, s.svc.called)
}

func TestWeeklyJobNotLocked(t *testing.T) {
	s := newTestServer(t, ErrWeekNotLocked)
	code, errCode := s.job(testJobKey)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "week_not_locked", errCode)
}

func TestWeekStatusRoute(t *testing.T) {
	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodGet, "/api/v1/schedule/weeks/status?week=2027-01-13", auth.RoleMember, "")
	assert.Equal(t, http.StatusForbidden, code, "member")
	assert.Empty(t, s.svc.called)

	code, _ = s.do(http.MethodGet, "/api/v1/schedule/weeks/status?week=2027-01-13", auth.RoleManager, "")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "WeekStatus", s.svc.called)
	assert.Equal(t, "2027-01-13", s.svc.gotWeek)

	s = newTestServer(t, &ValidationError{Field: "week", Reason: "bad"})
	code, errCode := s.do(http.MethodGet, "/api/v1/schedule/weeks/status?week=nope", auth.RoleManager, "")
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_input", errCode)
}

func TestEventWeekRoute(t *testing.T) {
	path := "/api/v1/events/" + uuid.New().String() + "/schedule?week=2027-01-13"
	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodGet, path, "", "")
	assert.Equal(t, http.StatusUnauthorized, code)

	code, _ = s.do(http.MethodGet, path, auth.RoleMember, "")
	assert.Equal(t, http.StatusOK, code, "every member")
	assert.Equal(t, "EventWeek", s.svc.called)
	assert.Equal(t, "2027-01-13", s.svc.gotWeek)

	code, errCode := s.do(http.MethodGet, "/api/v1/events/nope/schedule", auth.RoleMember, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "not_found", errCode)

	s = newTestServer(t, event.ErrNotFound)
	code, errCode = s.do(http.MethodGet, path, auth.RoleMember, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "not_found", errCode)
}
