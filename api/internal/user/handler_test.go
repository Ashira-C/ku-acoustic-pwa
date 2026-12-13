package user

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
	err             error
	gotActor        auth.Principal
	gotTarget       uuid.UUID
	gotStatus       *Status
	gotNew          NewMember
	gotChange       ProfileChange
	gotRole         auth.Role
	gotStatusChange Status
}

func (f *fakeService) member() (Member, error) {
	return Member{ID: f.gotTarget, Parts: []PartRef{}}, f.err
}

func (f *fakeService) List(_ context.Context, status *Status) ([]Member, error) {
	f.gotStatus = status
	return []Member{}, f.err
}

func (f *fakeService) Get(_ context.Context, id uuid.UUID) (Member, error) {
	f.gotTarget = id
	return f.member()
}

func (f *fakeService) Create(_ context.Context, actor auth.Principal, in NewMember) (Member, error) {
	f.gotActor, f.gotNew = actor, in
	return f.member()
}

func (f *fakeService) UpdateProfile(_ context.Context, actor auth.Principal, id uuid.UUID, ch ProfileChange) (Member, error) {
	f.gotActor, f.gotTarget, f.gotChange = actor, id, ch
	return f.member()
}

func (f *fakeService) ChangeRole(_ context.Context, actor auth.Principal, id uuid.UUID, role auth.Role) (Member, error) {
	f.gotActor, f.gotTarget, f.gotRole = actor, id, role
	return f.member()
}

func (f *fakeService) ChangeStatus(_ context.Context, actor auth.Principal, id uuid.UUID, status Status) (Member, error) {
	f.gotActor, f.gotTarget, f.gotStatusChange = actor, id, status
	return f.member()
}

func (f *fakeService) UnlinkGoogle(_ context.Context, actor auth.Principal, target uuid.UUID) error {
	f.gotActor, f.gotTarget = actor, target
	return f.err
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

func newTestServer(t *testing.T, svcErr error) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("user-handler-test-secret-32-bytes!!", 15*time.Minute)
	require.NoError(t, err)

	svc := &fakeService{err: svcErr}
	r := gin.New()
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
		RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))
	return &testServer{t: t, access: access, svc: svc, router: r}
}

func (s *testServer) token(role auth.Role) string {
	tok, _, err := s.access.Issue(auth.Principal{UserID: uuid.New(), Role: role})
	require.NoError(s.t, err)
	return tok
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
		req.Header.Set("Authorization", "Bearer "+s.token(role))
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
	tests := []struct {
		method, path, body string
		minRole            auth.Role
		okStatus           int
	}{
		{http.MethodGet, "/api/v1/users", "", auth.RoleManager, http.StatusOK},
		{http.MethodGet, "/api/v1/users/" + id, "", auth.RoleManager, http.StatusOK},
		{http.MethodPost, "/api/v1/users", `{"student_id":"6710000009"}`, auth.RoleManager, http.StatusCreated},
		{http.MethodPatch, "/api/v1/users/" + id, `{"name":"X"}`, auth.RoleManager, http.StatusOK},
		{http.MethodPut, "/api/v1/users/" + id + "/role", `{"role":"MANAGER"}`, auth.RoleManager, http.StatusOK},
		{http.MethodPut, "/api/v1/users/" + id + "/status", `{"status":"ALUMNI"}`, auth.RoleManager, http.StatusOK},
		{http.MethodDelete, "/api/v1/users/" + id + "/google-link", "", auth.RoleAdmin, http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			s := newTestServer(t, nil)

			code, _ := s.do(tt.method, tt.path, "", tt.body)
			assert.Equal(t, http.StatusUnauthorized, code, "no token")

			code, _ = s.do(tt.method, tt.path, auth.RoleMember, tt.body)
			assert.Equal(t, http.StatusForbidden, code, "member")

			if tt.minRole == auth.RoleAdmin {
				code, _ = s.do(tt.method, tt.path, auth.RoleManager, tt.body)
				assert.Equal(t, http.StatusForbidden, code, "manager")
			}

			code, _ = s.do(tt.method, tt.path, tt.minRole, tt.body)
			assert.Equal(t, tt.okStatus, code)
		})
	}
}

func TestErrorCodes(t *testing.T) {
	path := "/api/v1/users/" + uuid.New().String() + "/status"
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "status", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{ErrNotFound, http.StatusNotFound, "not_found"},
		{ErrUnknownPart, http.StatusBadRequest, "unknown_part"},
		{ErrStudentIDTaken, http.StatusConflict, "student_id_taken"},
		{ErrStudentIDLocked, http.StatusConflict, "student_id_locked"},
		{ErrLastAdmin, http.StatusConflict, "last_admin"},
		{ErrCannotChangeOwnStatus, http.StatusConflict, "cannot_change_own_status"},
		{ErrCannotUnlinkSelf, http.StatusConflict, "cannot_unlink_self"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			code, errCode := s.do(http.MethodPut, path, auth.RoleManager, `{"status":"ALUMNI"}`)
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCode, errCode)
		})
	}
}

func TestRequestsReachService(t *testing.T) {
	partID := uuid.New()
	target := uuid.New()

	t.Run("create", func(t *testing.T) {
		s := newTestServer(t, nil)
		body := `{"student_id":"6710000009","name":"A B","nickname":"A","part_ids":["` + partID.String() + `"]}`
		code, _ := s.do(http.MethodPost, "/api/v1/users", auth.RoleManager, body)
		require.Equal(t, http.StatusCreated, code)
		assert.Equal(t, NewMember{StudentID: "6710000009", Name: "A B", Nickname: "A", PartIDs: []uuid.UUID{partID}}, s.svc.gotNew)
		assert.Equal(t, auth.RoleManager, s.svc.gotActor.Role)
	})

	t.Run("patch keeps missing fields nil", func(t *testing.T) {
		s := newTestServer(t, nil)
		code, _ := s.do(http.MethodPatch, "/api/v1/users/"+target.String(), auth.RoleManager, `{"nickname":"B"}`)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, target, s.svc.gotTarget)
		require.NotNil(t, s.svc.gotChange.Nickname)
		assert.Equal(t, "B", *s.svc.gotChange.Nickname)
		assert.Nil(t, s.svc.gotChange.Name)
		assert.Nil(t, s.svc.gotChange.StudentID)
		assert.Nil(t, s.svc.gotChange.PartIDs)
	})

	t.Run("list status filter", func(t *testing.T) {
		s := newTestServer(t, nil)
		code, _ := s.do(http.MethodGet, "/api/v1/users?status=ALUMNI", auth.RoleManager, "")
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, s.svc.gotStatus)
		assert.Equal(t, StatusAlumni, *s.svc.gotStatus)
	})

	t.Run("role and status", func(t *testing.T) {
		s := newTestServer(t, nil)
		code, _ := s.do(http.MethodPut, "/api/v1/users/"+target.String()+"/role", auth.RoleManager, `{"role":"MANAGER"}`)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, auth.RoleManager, s.svc.gotRole)

		code, _ = s.do(http.MethodPut, "/api/v1/users/"+target.String()+"/status", auth.RoleManager, `{"status":"INACTIVE"}`)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, StatusInactive, s.svc.gotStatusChange)
	})
}

func TestBadRequests(t *testing.T) {
	s := newTestServer(t, nil)

	code, errCode := s.do(http.MethodPatch, "/api/v1/users/not-a-uuid", auth.RoleManager, `{"name":"X"}`)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "not_found", errCode)

	code, errCode = s.do(http.MethodPost, "/api/v1/users", auth.RoleManager, `{"part_ids":["nope"]}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_request", errCode)

	code, errCode = s.do(http.MethodPost, "/api/v1/users", auth.RoleManager, `{`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_request", errCode)
}
