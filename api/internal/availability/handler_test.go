package availability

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
	gotWeek string
	gotDays []DayInput
	gotSong uuid.UUID
}

func (f *fakeService) MyWeek(_ context.Context, _ auth.Principal, week string) (Week, error) {
	f.called, f.gotWeek = "MyWeek", week
	return Week{Days: []Day{}, Events: []EventWindow{}}, f.err
}

func (f *fakeService) SaveMyWeek(_ context.Context, _ auth.Principal, week string, days []DayInput) (Week, error) {
	f.called, f.gotWeek, f.gotDays = "SaveMyWeek", week, days
	return Week{Days: []Day{}, Events: []EventWindow{}}, f.err
}

func (f *fakeService) SongWeek(_ context.Context, _ auth.Principal, songID uuid.UUID, week string) (SongWeek, error) {
	f.called, f.gotWeek, f.gotSong = "SongWeek", week, songID
	return SongWeek{Players: []PlayerWeek{}}, f.err
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

func newTestServer(t *testing.T, svcErr error) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("availability-handler-test-secret-32b", 15*time.Minute)
	require.NoError(t, err)

	svc := &fakeService{err: svcErr}
	r := gin.New()
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
		RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))
	return &testServer{t: t, access: access, svc: svc, router: r}
}

// do sends a request; role "" means no token. It returns the status and the
// error code from the body (if any).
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

func TestRouteRoles(t *testing.T) {
	song := uuid.New().String()
	tests := []struct {
		method, path, body string
		minRole            auth.Role
		wantCall           string
	}{
		{http.MethodGet, "/api/v1/availability/me?week=2027-01-11", "", auth.RoleMember, "MyWeek"},
		{http.MethodPut, "/api/v1/availability/me?week=2027-01-11", `{"days":[]}`, auth.RoleMember, "SaveMyWeek"},
		{http.MethodGet, "/api/v1/songs/" + song + "/availability?week=2027-01-11", "", auth.RoleManager, "SongWeek"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCall, func(t *testing.T) {
			s := newTestServer(t, nil)

			code, _ := s.do(tt.method, tt.path, "", tt.body)
			assert.Equal(t, http.StatusUnauthorized, code, "no token")

			if tt.minRole == auth.RoleManager {
				code, _ = s.do(tt.method, tt.path, auth.RoleMember, tt.body)
				assert.Equal(t, http.StatusForbidden, code, "member")
			}

			code, _ = s.do(tt.method, tt.path, tt.minRole, tt.body)
			assert.Equal(t, http.StatusOK, code)
			assert.Equal(t, tt.wantCall, s.svc.called)
			assert.Equal(t, "2027-01-11", s.svc.gotWeek)
		})
	}
}

func TestSaveBody(t *testing.T) {
	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodPut, "/api/v1/availability/me?week=2027-01-11", auth.RoleMember,
		`{"days":[{"date":"2027-01-11","ranges":[{"start":"17:30","end":"19:00"}]}]}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []DayInput{{Date: "2027-01-11", Ranges: []RangeInput{{Start: "17:30", End: "19:00"}}}}, s.svc.gotDays)

	s = newTestServer(t, nil)
	code, errCode := s.do(http.MethodPut, "/api/v1/availability/me", auth.RoleMember, `{}`)
	assert.Equal(t, http.StatusBadRequest, code, "a missing list is not \"busy all week\"")
	assert.Equal(t, "invalid_input", errCode)
	assert.Empty(t, s.svc.called)

	code, errCode = s.do(http.MethodPut, "/api/v1/availability/me", auth.RoleMember, `{"days":`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_request", errCode)
}

func TestBadSongID(t *testing.T) {
	s := newTestServer(t, nil)
	code, errCode := s.do(http.MethodGet, "/api/v1/songs/nope/availability", auth.RoleManager, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "song_not_found", errCode)
}

func TestErrorCodes(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "week", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{ErrSongNotFound, http.StatusNotFound, "song_not_found"},
		{ErrWeekLocked, http.StatusConflict, "week_locked"},
		{ErrMemberInactive, http.StatusConflict, "member_inactive"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			code, errCode := s.do(http.MethodPut, "/api/v1/availability/me", auth.RoleMember, `{"days":[]}`)
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCode, errCode)
		})
	}
}

func TestWeekJSON(t *testing.T) {
	at := time.Date(2027, 1, 10, 20, 0, 0, 0, event.Bangkok)
	w := Week{
		WeekStart:   mon11,
		SubmittedAt: &at,
		Days:        []Day{{Date: mon11, Required: true, Ranges: []Range{{Start: 17*60 + 30, End: 19 * 60}}}},
		Events:      []EventWindow{},
	}
	b, err := json.Marshal(w)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"week_start": "2027-01-11",
		"locked": false,
		"submitted_at": "2027-01-10T20:00:00+07:00",
		"days": [{"date": "2027-01-11", "required": true, "ranges": [{"start": "17:30", "end": "19:00"}]}],
		"events": []
	}`, string(b))
}
