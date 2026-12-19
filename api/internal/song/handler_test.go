package song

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
	err          error
	called       string
	gotID        uuid.UUID
	gotInput     Input
	gotChange    Change
	gotPlayers   []Assignment
	gotPublished bool
}

func (f *fakeService) result(name string, id uuid.UUID) (List, error) {
	f.called, f.gotID = name, id
	return List{EventID: id, Songs: []Song{}}, f.err
}

func (f *fakeService) List(_ context.Context, _ auth.Principal, id uuid.UUID) (List, error) {
	return f.result("List", id)
}

func (f *fakeService) Get(_ context.Context, _ auth.Principal, id uuid.UUID) (Song, error) {
	f.called, f.gotID = "Get", id
	return Song{ID: id, Parts: []PartGroup{}}, f.err
}

func (f *fakeService) Create(_ context.Context, _ auth.Principal, id uuid.UUID, in Input) (List, error) {
	f.gotInput = in
	return f.result("Create", id)
}

func (f *fakeService) Update(_ context.Context, _ auth.Principal, id uuid.UUID, ch Change) (List, error) {
	f.gotChange = ch
	return f.result("Update", id)
}

func (f *fakeService) Delete(_ context.Context, _ auth.Principal, id uuid.UUID) (List, error) {
	return f.result("Delete", id)
}

func (f *fakeService) SetPlayers(_ context.Context, _ auth.Principal, id uuid.UUID, p []Assignment) (List, error) {
	f.gotPlayers = p
	return f.result("SetPlayers", id)
}

func (f *fakeService) Publish(_ context.Context, _ auth.Principal, id uuid.UUID, published bool) (List, error) {
	f.gotPublished = published
	return f.result("Publish", id)
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

func newTestServer(t *testing.T, svcErr error) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("song-handler-test-secret-32-bytes!!", 15*time.Minute)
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
	ev, song := uuid.New().String(), uuid.New().String()
	tests := []struct {
		method, path, body string
		minRole            auth.Role
		wantStatus         int
		wantCall           string
	}{
		{http.MethodGet, "/api/v1/events/" + ev + "/songs", "", auth.RoleMember, http.StatusOK, "List"},
		{http.MethodPost, "/api/v1/events/" + ev + "/songs", `{"title":"A"}`, auth.RoleManager, http.StatusCreated, "Create"},
		{http.MethodPut, "/api/v1/events/" + ev + "/songs/publication", `{"published":true}`, auth.RoleManager, http.StatusOK, "Publish"},
		{http.MethodGet, "/api/v1/songs/" + song, "", auth.RoleMember, http.StatusOK, "Get"},
		{http.MethodPatch, "/api/v1/songs/" + song, `{"title":"B"}`, auth.RoleManager, http.StatusOK, "Update"},
		{http.MethodDelete, "/api/v1/songs/" + song, "", auth.RoleManager, http.StatusOK, "Delete"},
		{http.MethodPut, "/api/v1/songs/" + song + "/players", `{"players":[]}`, auth.RoleManager, http.StatusOK, "SetPlayers"},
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
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCall, s.svc.called)
		})
	}
}

func TestBodies(t *testing.T) {
	ev, song, user, part := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	s := newTestServer(t, nil)
	code, _ := s.do(http.MethodPost, "/api/v1/events/"+ev.String()+"/songs", auth.RoleManager,
		`{"title":"A","artist":"B","important":true}`)
	require.Equal(t, http.StatusCreated, code)
	assert.Equal(t, Input{Title: "A", Artist: "B", Important: true}, s.svc.gotInput)
	assert.Equal(t, ev, s.svc.gotID)

	code, _ = s.do(http.MethodPatch, "/api/v1/songs/"+song.String(), auth.RoleManager, `{"artist":""}`)
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, s.svc.gotChange.Artist)
	assert.Nil(t, s.svc.gotChange.Title, "missing field is left as it is")

	code, _ = s.do(http.MethodPut, "/api/v1/songs/"+song.String()+"/players", auth.RoleManager,
		`{"players":[{"user_id":"`+user.String()+`","part_id":"`+part.String()+`"}]}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []Assignment{{user, part}}, s.svc.gotPlayers)

	code, _ = s.do(http.MethodPut, "/api/v1/events/"+ev.String()+"/songs/publication", auth.RoleManager, `{"published":false}`)
	require.Equal(t, http.StatusOK, code)
	assert.False(t, s.svc.gotPublished)
}

func TestRequiredFields(t *testing.T) {
	s := newTestServer(t, nil)

	code, errCode := s.do(http.MethodPut, "/api/v1/events/"+uuid.New().String()+"/songs/publication", auth.RoleManager, `{}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_input", errCode)

	code, errCode = s.do(http.MethodPut, "/api/v1/songs/"+uuid.New().String()+"/players", auth.RoleManager, `{}`)
	assert.Equal(t, http.StatusBadRequest, code, "a missing list is not \"take everyone off\"")
	assert.Equal(t, "invalid_input", errCode)
	assert.Empty(t, s.svc.called)
}

func TestBadPaths(t *testing.T) {
	s := newTestServer(t, nil)

	code, errCode := s.do(http.MethodGet, "/api/v1/events/nope/songs", auth.RoleMember, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "not_found", errCode)

	code, errCode = s.do(http.MethodGet, "/api/v1/songs/nope", auth.RoleMember, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "song_not_found", errCode)

	code, errCode = s.do(http.MethodPatch, "/api/v1/songs/"+uuid.New().String(), auth.RoleManager, `{"title":`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_request", errCode)
}

func TestErrorCodes(t *testing.T) {
	path := "/api/v1/songs/" + uuid.New().String()
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "title", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{event.ErrNotFound, http.StatusNotFound, "not_found"},
		{ErrNotFound, http.StatusNotFound, "song_not_found"},
		{event.ErrCancelled, http.StatusConflict, "event_cancelled"},
		{ErrNotSignedUp, http.StatusConflict, "not_signed_up"},
		{ErrMemberInactive, http.StatusConflict, "member_inactive"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			code, errCode := s.do(http.MethodGet, path, auth.RoleMember, "")
			assert.Equal(t, tt.wantStatus, code)
			assert.Equal(t, tt.wantCode, errCode)
		})
	}
}
