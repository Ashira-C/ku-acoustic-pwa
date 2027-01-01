package notification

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

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

// fakeService records what the handler passed in and returns err.
type fakeService struct {
	err       error
	called    string
	gotUser   uuid.UUID
	gotID     uuid.UUID
	gotBefore *uuid.UUID
}

func (f *fakeService) List(_ context.Context, a auth.Principal, before *uuid.UUID) (Page, error) {
	f.called, f.gotUser, f.gotBefore = "List", a.UserID, before
	return Page{Notifications: []Notification{}}, f.err
}

func (f *fakeService) result(name string, a auth.Principal, id uuid.UUID) (Unread, error) {
	f.called, f.gotUser, f.gotID = name, a.UserID, id
	return Unread{}, f.err
}

func (f *fakeService) Unread(_ context.Context, a auth.Principal) (Unread, error) {
	return f.result("Unread", a, uuid.Nil)
}

func (f *fakeService) MarkRead(_ context.Context, a auth.Principal, id uuid.UUID) (Unread, error) {
	return f.result("MarkRead", a, id)
}

func (f *fakeService) MarkAllRead(_ context.Context, a auth.Principal, upTo uuid.UUID) (Unread, error) {
	return f.result("MarkAllRead", a, upTo)
}

var me = uuid.New()

// do sends one request to a fresh router; signedIn = with a member's token.
// It returns the status and the error code from the body (if any).
func do(t *testing.T, svc *fakeService, method, path, body string, signedIn bool) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("notification-handler-test-secret!!", 15*time.Minute)
	require.NoError(t, err)
	r := gin.New()
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
		RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))

	req := httptest.NewRequest(method, "/api/v1/notifications"+path, strings.NewReader(body))
	if signedIn {
		tok, _, err := access.Issue(auth.Principal{UserID: me, Role: auth.RoleMember})
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var resp struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp.Error.Code
}

func TestRoutes(t *testing.T) {
	id := uuid.New()
	tests := []struct {
		method, path, body, call string
		id                       uuid.UUID
	}{
		{http.MethodGet, "", "", "List", uuid.Nil},
		{http.MethodGet, "/unread-count", "", "Unread", uuid.Nil},
		{http.MethodPut, "/" + id.String() + "/read", "", "MarkRead", id},
		{http.MethodPut, "/read", `{"up_to":"` + id.String() + `"}`, "MarkAllRead", id},
	}
	for _, tt := range tests {
		t.Run(tt.call, func(t *testing.T) {
			svc := &fakeService{}
			code, _ := do(t, svc, tt.method, tt.path, tt.body, false)
			assert.Equal(t, http.StatusUnauthorized, code)
			assert.Empty(t, svc.called)

			code, _ = do(t, svc, tt.method, tt.path, tt.body, true)
			assert.Equal(t, http.StatusOK, code)
			assert.Equal(t, tt.call, svc.called)
			assert.Equal(t, me, svc.gotUser, "the inbox of the token's owner")
			assert.Equal(t, tt.id, svc.gotID)
		})
	}
}

func TestListBefore(t *testing.T) {
	id := uuid.New()
	svc := &fakeService{}
	code, _ := do(t, svc, http.MethodGet, "?before="+id.String(), "", true)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, &id, svc.gotBefore)

	svc = &fakeService{}
	code, errCode := do(t, svc, http.MethodGet, "?before=yesterday", "", true)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_input", errCode)
	assert.Empty(t, svc.called)
}

func TestMarkAllReadBody(t *testing.T) {
	for name, tt := range map[string]struct{ body, code string }{
		"no body":   {"", "invalid_request"},
		"not JSON":  {`{"up_to`, "invalid_request"},
		"too large": {`{"up_to":"` + strings.Repeat("a", maxBodyBytes) + `"}`, "invalid_request"},
		"no up_to":  {`{}`, "invalid_input"},
		"not an id": {`{"up_to":"all"}`, "invalid_input"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &fakeService{}
			code, errCode := do(t, svc, http.MethodPut, "/read", tt.body, true)
			assert.Equal(t, http.StatusBadRequest, code)
			assert.Equal(t, tt.code, errCode)
			assert.Empty(t, svc.called, "nothing is marked by mistake")
		})
	}
}

func TestErrors(t *testing.T) {
	path := "/" + uuid.New().String() + "/read"
	code, errCode := do(t, &fakeService{err: ErrNotFound}, http.MethodPut, path, "", true)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "notification_not_found", errCode)

	code, errCode = do(t, &fakeService{}, http.MethodPut, "/not-an-id/read", "", true)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "notification_not_found", errCode)

	code, errCode = do(t, &fakeService{err: errors.New("db down")}, http.MethodPut, path, "", true)
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.Equal(t, "internal_error", errCode)
}
