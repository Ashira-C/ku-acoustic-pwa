package room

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
)

// fakeService records what the handler passed in and returns err.
type fakeService struct {
	err         error
	called      string
	gotInactive bool
	gotName     string
	gotChange   Change
}

func (f *fakeService) List(_ context.Context, _ auth.Principal, includeInactive bool) ([]Room, error) {
	f.called, f.gotInactive = "List", includeInactive
	return []Room{}, f.err
}

func (f *fakeService) Create(_ context.Context, _ auth.Principal, name string) (Room, error) {
	f.called, f.gotName = "Create", name
	return Room{}, f.err
}

func (f *fakeService) Update(_ context.Context, _ auth.Principal, _ uuid.UUID, ch Change) (Room, error) {
	f.called, f.gotChange = "Update", ch
	return Room{}, f.err
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

func newTestServer(t *testing.T, svcErr error) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("room-handler-test-secret-32-bytes!!!", 15*time.Minute)
	require.NoError(t, err)

	svc := &fakeService{err: svcErr}
	r := gin.New()
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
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

func TestRouteRoles(t *testing.T) {
	id := uuid.New().String()

	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodGet, "/api/v1/rooms", "", "")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = s.do(http.MethodGet, "/api/v1/rooms?include_inactive=true", auth.RoleMember, "")
	assert.Equal(t, http.StatusOK, code, "the service decides who sees inactive rooms")
	assert.True(t, s.svc.gotInactive)

	for _, tt := range []struct{ method, path, body, call string }{
		{http.MethodPost, "/api/v1/rooms", `{"name":"A"}`, "Create"},
		{http.MethodPatch, "/api/v1/rooms/" + id, `{"active":false}`, "Update"},
	} {
		t.Run(tt.call, func(t *testing.T) {
			s := newTestServer(t, nil)
			code, _ := s.do(tt.method, tt.path, auth.RoleManager, tt.body)
			assert.Equal(t, http.StatusForbidden, code, "manager")
			assert.Empty(t, s.svc.called)

			code, _ = s.do(tt.method, tt.path, auth.RoleAdmin, tt.body)
			assert.Less(t, code, 300)
			assert.Equal(t, tt.call, s.svc.called)
		})
	}
}

func TestBodies(t *testing.T) {
	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodPost, "/api/v1/rooms", auth.RoleAdmin, `{"name":"Room A"}`)
	assert.Equal(t, http.StatusCreated, code)
	assert.Equal(t, "Room A", s.svc.gotName)

	code, _ = s.do(http.MethodPatch, "/api/v1/rooms/"+uuid.New().String(), auth.RoleAdmin, `{"active":false}`)
	require.Equal(t, http.StatusOK, code)
	assert.Nil(t, s.svc.gotChange.Name, "missing field is left as it is")
	require.NotNil(t, s.svc.gotChange.Active)
	assert.False(t, *s.svc.gotChange.Active)

	code, errCode := s.do(http.MethodPatch, "/api/v1/rooms/nope", auth.RoleAdmin, `{"active":false}`)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "not_found", errCode)

	code, errCode = s.do(http.MethodPost, "/api/v1/rooms", auth.RoleAdmin, `{"name":`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_request", errCode)
}

func TestErrorCodes(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "name", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{ErrNotFound, http.StatusNotFound, "not_found"},
		{ErrNameTaken, http.StatusConflict, "room_name_taken"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			code, errCode := s.do(http.MethodPost, "/api/v1/rooms", auth.RoleAdmin, `{"name":"A"}`)
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCode, errCode)
		})
	}
}
