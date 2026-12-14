package signup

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
	err      error
	called   string
	gotActor auth.Principal
	gotEvent uuid.UUID
	gotUser  uuid.UUID
	gotParts *[]uuid.UUID
}

func (f *fakeService) result(name string, actor auth.Principal, eventID uuid.UUID) (List, error) {
	f.called, f.gotActor, f.gotEvent = name, actor, eventID
	return List{EventID: eventID, Parts: []PartGroup{}, MyPartIDs: []uuid.UUID{}, ProfilePartIDs: []uuid.UUID{}}, f.err
}

func (f *fakeService) List(_ context.Context, a auth.Principal, e uuid.UUID) (List, error) {
	return f.result("List", a, e)
}

func (f *fakeService) SignUp(_ context.Context, a auth.Principal, e uuid.UUID) (List, error) {
	return f.result("SignUp", a, e)
}

func (f *fakeService) Withdraw(_ context.Context, a auth.Principal, e uuid.UUID) (List, error) {
	return f.result("Withdraw", a, e)
}

func (f *fakeService) SetFor(_ context.Context, a auth.Principal, e, u uuid.UUID, p *[]uuid.UUID) (List, error) {
	f.gotUser, f.gotParts = u, p
	return f.result("SetFor", a, e)
}

func (f *fakeService) RemoveFor(_ context.Context, a auth.Principal, e, u uuid.UUID) (List, error) {
	f.gotUser = u
	return f.result("RemoveFor", a, e)
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

func newTestServer(t *testing.T, svcErr error) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("signup-handler-test-secret-32-bytes!", 15*time.Minute)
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
	ev, user, part := uuid.New().String(), uuid.New().String(), uuid.New().String()
	body := `{"part_ids":["` + part + `"]}`
	tests := []struct {
		method, path, body string
		minRole            auth.Role
		wantCall           string
	}{
		{http.MethodGet, "/api/v1/events/" + ev + "/signups", "", auth.RoleMember, "List"},
		{http.MethodPut, "/api/v1/events/" + ev + "/signup", "", auth.RoleMember, "SignUp"},
		{http.MethodDelete, "/api/v1/events/" + ev + "/signup", "", auth.RoleMember, "Withdraw"},
		{http.MethodPut, "/api/v1/events/" + ev + "/signups/" + user, body, auth.RoleManager, "SetFor"},
		{http.MethodDelete, "/api/v1/events/" + ev + "/signups/" + user, "", auth.RoleManager, "RemoveFor"},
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
			assert.Equal(t, ev, s.svc.gotEvent.String())
		})
	}
}

func TestTeamSignupBody(t *testing.T) {
	ev, user, part := uuid.New(), uuid.New(), uuid.New()
	path := "/api/v1/events/" + ev.String() + "/signups/" + user.String()

	t.Run("chosen parts", func(t *testing.T) {
		s := newTestServer(t, nil)
		code, _ := s.do(http.MethodPut, path, auth.RoleManager, `{"part_ids":["`+part.String()+`"]}`)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, user, s.svc.gotUser)
		require.NotNil(t, s.svc.gotParts)
		assert.Equal(t, []uuid.UUID{part}, *s.svc.gotParts)
		assert.Equal(t, auth.RoleManager, s.svc.gotActor.Role)
	})

	for name, body := range map[string]string{"no body": "", "no part_ids": `{}`} {
		t.Run(name+" means profile parts", func(t *testing.T) {
			s := newTestServer(t, nil)
			code, _ := s.do(http.MethodPut, path, auth.RoleManager, body)
			require.Equal(t, http.StatusOK, code)
			assert.Nil(t, s.svc.gotParts)
		})
	}
}

func TestBadPaths(t *testing.T) {
	s := newTestServer(t, nil)

	code, errCode := s.do(http.MethodGet, "/api/v1/events/nope/signups", auth.RoleMember, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "not_found", errCode)

	code, errCode = s.do(http.MethodDelete, "/api/v1/events/"+uuid.New().String()+"/signups/nope", auth.RoleManager, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "member_not_found", errCode)

	code, errCode = s.do(http.MethodPut, "/api/v1/events/"+uuid.New().String()+"/signups/"+uuid.New().String(), auth.RoleManager, `{"part_ids":`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_request", errCode)
}

func TestErrorCodes(t *testing.T) {
	path := "/api/v1/events/" + uuid.New().String() + "/signup"
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "part_ids", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{event.ErrNotFound, http.StatusNotFound, "not_found"},
		{ErrMemberNotFound, http.StatusNotFound, "member_not_found"},
		{event.ErrCancelled, http.StatusConflict, "event_cancelled"},
		{ErrSignupClosed, http.StatusConflict, "signup_closed"},
		{ErrMemberInactive, http.StatusConflict, "member_inactive"},
		{ErrNoParts, http.StatusConflict, "no_parts"},
		{ErrAssignedToSong, http.StatusConflict, "assigned_to_song"},
		{ErrUnknownPart, http.StatusBadRequest, "unknown_part"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			code, errCode := s.do(http.MethodPut, path, auth.RoleMember, "")
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCode, errCode)
		})
	}
}
