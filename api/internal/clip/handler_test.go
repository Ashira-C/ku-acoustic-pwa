package clip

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
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
)

// fakeService records what the handler passed in and returns err.
type fakeService struct {
	err      error
	called   string
	gotID    uuid.UUID
	gotInput LinkInput
	gotText  string
}

func (f *fakeService) result(name string, id uuid.UUID) (List, error) {
	f.called, f.gotID = name, id
	return List{Clips: []Clip{}}, f.err
}

func (f *fakeService) List(_ context.Context, _ auth.Principal, id uuid.UUID) (List, error) {
	return f.result("List", id)
}

func (f *fakeService) AddLink(_ context.Context, _ auth.Principal, id uuid.UUID, in LinkInput) (List, error) {
	f.gotInput = in
	return f.result("AddLink", id)
}

func (f *fakeService) Delete(_ context.Context, _ auth.Principal, id uuid.UUID) (List, error) {
	return f.result("Delete", id)
}

func (f *fakeService) commentResult(name string, id uuid.UUID, text string) (CommentList, error) {
	f.called, f.gotID, f.gotText = name, id, text
	return CommentList{Comments: []Comment{}}, f.err
}

func (f *fakeService) ListComments(_ context.Context, _ auth.Principal, id uuid.UUID) (CommentList, error) {
	return f.commentResult("ListComments", id, "")
}

func (f *fakeService) AddComment(_ context.Context, _ auth.Principal, id uuid.UUID, text string) (CommentList, error) {
	return f.commentResult("AddComment", id, text)
}

func (f *fakeService) EditComment(_ context.Context, _ auth.Principal, id uuid.UUID, text string) (CommentList, error) {
	return f.commentResult("EditComment", id, text)
}

func (f *fakeService) DeleteComment(_ context.Context, _ auth.Principal, id uuid.UUID) (CommentList, error) {
	return f.commentResult("DeleteComment", id, "")
}

// do sends one request to a fresh router; signedIn = with a member's token.
// It returns the status and the error code from the body (if any).
func do(t *testing.T, svc *fakeService, method, path, body string, signedIn bool) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("clip-handler-test-secret-32-bytes!!", 15*time.Minute)
	require.NoError(t, err)
	r := gin.New()
	NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
		RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if signedIn {
		tok, _, err := access.Issue(auth.Principal{UserID: uuid.New(), Role: auth.RoleMember})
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
		method, path, body string
		status             int
		call               string
	}{
		{http.MethodGet, "/api/v1/songs/" + id.String() + "/clips", "", http.StatusOK, "List"},
		{http.MethodPost, "/api/v1/songs/" + id.String() + "/clips", `{"url":"u"}`, http.StatusCreated, "AddLink"},
		{http.MethodDelete, "/api/v1/clips/" + id.String(), "", http.StatusOK, "Delete"},
		{http.MethodGet, "/api/v1/clips/" + id.String() + "/comments", "", http.StatusOK, "ListComments"},
		{http.MethodPost, "/api/v1/clips/" + id.String() + "/comments", `{"content":"c"}`, http.StatusCreated, "AddComment"},
		{http.MethodPatch, "/api/v1/comments/" + id.String(), `{"content":"c"}`, http.StatusOK, "EditComment"},
		{http.MethodDelete, "/api/v1/comments/" + id.String(), "", http.StatusOK, "DeleteComment"},
	}
	for _, tt := range tests {
		t.Run(tt.call, func(t *testing.T) {
			svc := &fakeService{}
			code, _ := do(t, svc, tt.method, tt.path, tt.body, false)
			assert.Equal(t, http.StatusUnauthorized, code)
			assert.Empty(t, svc.called)

			code, _ = do(t, svc, tt.method, tt.path, tt.body, true)
			assert.Equal(t, tt.status, code)
			assert.Equal(t, tt.call, svc.called)
			assert.Equal(t, id, svc.gotID)
		})
	}
}

func TestAddLinkBody(t *testing.T) {
	path := "/api/v1/songs/" + uuid.New().String() + "/clips"

	svc := &fakeService{}
	code, _ := do(t, svc, http.MethodPost, path, `{"url":"https://a.b/c","note":"n","recorded_on":"2027-01-09"}`, true)
	require.Equal(t, http.StatusCreated, code)
	assert.Equal(t, LinkInput{URL: "https://a.b/c", Note: "n", RecordedOn: "2027-01-09"}, svc.gotInput)

	for name, body := range map[string]string{
		"not JSON":  `{"url`,
		"too large": `{"url":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
	} {
		svc = &fakeService{}
		code, errCode := do(t, svc, http.MethodPost, path, body, true)
		assert.Equal(t, http.StatusBadRequest, code, name)
		assert.Equal(t, "invalid_request", errCode, name)
		assert.Empty(t, svc.called, name)
	}
}

func TestLongestThaiCommentFits(t *testing.T) {
	text := strings.Repeat("ก", maxCommentRunes)
	svc := &fakeService{}
	code, _ := do(t, svc, http.MethodPost, "/api/v1/clips/"+uuid.New().String()+"/comments", `{"content":"`+text+`"}`, true)
	assert.Equal(t, http.StatusCreated, code)
	assert.Equal(t, text, svc.gotText)
}

func TestMalformedID(t *testing.T) {
	_, code := do(t, &fakeService{}, http.MethodGet, "/api/v1/songs/nope/clips", "", true)
	assert.Equal(t, "song_not_found", code)
	_, code = do(t, &fakeService{}, http.MethodDelete, "/api/v1/clips/nope", "", true)
	assert.Equal(t, "clip_not_found", code)
	_, code = do(t, &fakeService{}, http.MethodDelete, "/api/v1/comments/nope", "", true)
	assert.Equal(t, "comment_not_found", code)
}

func TestErrorCodes(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{invalid("url", "bad"), http.StatusBadRequest, "invalid_input"},
		{auth.ErrForbidden, http.StatusForbidden, "forbidden"},
		{ErrNotFound, http.StatusNotFound, "clip_not_found"},
		{ErrCommentNotFound, http.StatusNotFound, "comment_not_found"},
		{song.ErrNotFound, http.StatusNotFound, "song_not_found"},
		{event.ErrCancelled, http.StatusConflict, "event_cancelled"},
		{errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			status, code := do(t, &fakeService{err: tt.err}, http.MethodDelete, "/api/v1/clips/"+uuid.New().String(), "", true)
			assert.Equal(t, tt.status, status)
			assert.Equal(t, tt.code, code)
		})
	}
}
