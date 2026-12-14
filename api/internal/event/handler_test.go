package event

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
	err       error
	gotActor  auth.Principal
	gotID     uuid.UUID
	gotStatus *Status
	gotInput  Input
	gotChange Change
	gotNewSt  Status
}

func (f *fakeService) event() (Event, error) {
	return Event{ID: f.gotID, RehearsalStartDate: NewDate(2027, 1, 11), PerformanceDate: NewDate(2027, 2, 1)}, f.err
}

func (f *fakeService) List(_ context.Context, actor auth.Principal, status *Status) ([]Event, error) {
	f.gotActor, f.gotStatus = actor, status
	return []Event{}, f.err
}

func (f *fakeService) Get(_ context.Context, actor auth.Principal, id uuid.UUID) (Event, error) {
	f.gotActor, f.gotID = actor, id
	return f.event()
}

func (f *fakeService) Create(_ context.Context, actor auth.Principal, in Input) (Event, error) {
	f.gotActor, f.gotInput = actor, in
	return f.event()
}

func (f *fakeService) Update(_ context.Context, actor auth.Principal, id uuid.UUID, ch Change) (Event, error) {
	f.gotActor, f.gotID, f.gotChange = actor, id, ch
	return f.event()
}

func (f *fakeService) ChangeStatus(_ context.Context, actor auth.Principal, id uuid.UUID, status Status) (Event, error) {
	f.gotActor, f.gotID, f.gotNewSt = actor, id, status
	return f.event()
}

type testServer struct {
	t      *testing.T
	access *auth.AccessTokens
	svc    *fakeService
	router *gin.Engine
}

func newTestServer(t *testing.T, svcErr error) *testServer {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("event-handler-test-secret-32-bytes!", 15*time.Minute)
	require.NoError(t, err)

	svc := &fakeService{err: svcErr}
	r := gin.New()
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
		RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))
	return &testServer{t: t, access: access, svc: svc, router: r}
}

// do sends a request; role "" means no token. It returns the recorder and
// the error code from the body (if any).
func (s *testServer) do(method, path string, role auth.Role, body string) (*httptest.ResponseRecorder, string) {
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
	return w, resp.Error.Code
}

func TestRouteRoles(t *testing.T) {
	id := uuid.New().String()
	tests := []struct {
		method, path, body string
		minRole            auth.Role
		okStatus           int
	}{
		{http.MethodGet, "/api/v1/events", "", auth.RoleMember, http.StatusOK},
		{http.MethodGet, "/api/v1/events/" + id, "", auth.RoleMember, http.StatusOK},
		{http.MethodPost, "/api/v1/events", `{"title":"X"}`, auth.RoleManager, http.StatusCreated},
		{http.MethodPatch, "/api/v1/events/" + id, `{"title":"X"}`, auth.RoleManager, http.StatusOK},
		{http.MethodPut, "/api/v1/events/" + id + "/status", `{"status":"CANCELLED"}`, auth.RoleManager, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			s := newTestServer(t, nil)

			w, _ := s.do(tt.method, tt.path, "", tt.body)
			assert.Equal(t, http.StatusUnauthorized, w.Code, "no token")

			if tt.minRole == auth.RoleManager {
				w, _ = s.do(tt.method, tt.path, auth.RoleMember, tt.body)
				assert.Equal(t, http.StatusForbidden, w.Code, "member")
			}

			w, _ = s.do(tt.method, tt.path, tt.minRole, tt.body)
			assert.Equal(t, tt.okStatus, w.Code)
		})
	}
}

func TestErrorCodes(t *testing.T) {
	path := "/api/v1/events/" + uuid.New().String()
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&ValidationError{Field: "title", Reason: "bad"}, http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{ErrNotFound, http.StatusNotFound, "not_found"},
		{ErrCancelled, http.StatusConflict, "event_cancelled"},
		{assert.AnError, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			s := newTestServer(t, tt.err)
			w, code := s.do(http.MethodPatch, path, auth.RoleManager, `{"title":"X"}`)
			assert.Equal(t, tt.wantStatus, w.Code)
			assert.Equal(t, tt.wantCode, code)
		})
	}
}

func TestBadRequests(t *testing.T) {
	s := newTestServer(t, nil)

	w, code := s.do(http.MethodPost, "/api/v1/events", auth.RoleManager, `{"title":`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "invalid_request", code)

	w, code = s.do(http.MethodGet, "/api/v1/events/not-a-uuid", auth.RoleMember, "")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "not_found", code)
}

func TestRequestsReachService(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		s := newTestServer(t, nil)
		body := `{"title":"Acoustic Night","location":"ห้อง 1","rehearsal_start_date":"2027-01-11",` +
			`"performance_date":"2027-02-01","signup_deadline":"2027-01-10T23:59:00+07:00"}`
		w, _ := s.do(http.MethodPost, "/api/v1/events", auth.RoleManager, body)
		require.Equal(t, http.StatusCreated, w.Code)
		assert.Equal(t, Input{
			Title: "Acoustic Night", Location: "ห้อง 1", RehearsalStartDate: "2027-01-11",
			PerformanceDate: "2027-02-01", SignupDeadline: "2027-01-10T23:59:00+07:00",
		}, s.svc.gotInput)
		assert.Equal(t, auth.RoleManager, s.svc.gotActor.Role)
	})

	t.Run("patch keeps missing fields nil and passes empty strings", func(t *testing.T) {
		s := newTestServer(t, nil)
		id := uuid.New()
		w, _ := s.do(http.MethodPatch, "/api/v1/events/"+id.String(), auth.RoleManager,
			`{"location":"","title":null}`)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, id, s.svc.gotID)
		require.NotNil(t, s.svc.gotChange.Location)
		assert.Equal(t, "", *s.svc.gotChange.Location)
		assert.Nil(t, s.svc.gotChange.Title, "null means unchanged")
		assert.Nil(t, s.svc.gotChange.PerformanceDate)
	})

	t.Run("list status filter", func(t *testing.T) {
		s := newTestServer(t, nil)
		s.do(http.MethodGet, "/api/v1/events", auth.RoleMember, "")
		assert.Nil(t, s.svc.gotStatus)
		assert.Equal(t, auth.RoleMember, s.svc.gotActor.Role, "the service decides who sees cancelled events")

		s.do(http.MethodGet, "/api/v1/events?status=CANCELLED", auth.RoleManager, "")
		require.NotNil(t, s.svc.gotStatus)
		assert.Equal(t, StatusCancelled, *s.svc.gotStatus)
	})

	t.Run("status change", func(t *testing.T) {
		s := newTestServer(t, nil)
		s.do(http.MethodPut, "/api/v1/events/"+uuid.New().String()+"/status", auth.RoleManager, `{"status":"CANCELLED"}`)
		assert.Equal(t, StatusCancelled, s.svc.gotNewSt)
	})
}

func TestEventJSON(t *testing.T) {
	loc := "ห้อง 1"
	e := Event{
		ID:                 uuid.MustParse("01940000-0000-7000-8000-000000000001"),
		Title:              "Acoustic Night",
		Location:           &loc,
		RehearsalStartDate: NewDate(2027, 1, 11),
		PerformanceDate:    NewDate(2027, 2, 1),
		SignupDeadline:     time.Date(2027, 1, 10, 23, 59, 0, 0, Bangkok),
		Status:             StatusActive,
		SignupOpen:         true,
	}
	b, err := json.Marshal(e)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"id": "01940000-0000-7000-8000-000000000001",
		"title": "Acoustic Night",
		"description": "",
		"location": "ห้อง 1",
		"rehearsal_start_date": "2027-01-11",
		"dress_rehearsal_date": null,
		"performance_date": "2027-02-01",
		"signup_deadline": "2027-01-10T23:59:00+07:00",
		"status": "ACTIVE",
		"weekend_rehearsals": false,
		"songs_published_at": null,
		"signup_open": true
	}`, string(b))
}
