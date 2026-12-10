package user

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

type fakeService struct {
	err       error
	gotActor  auth.Principal
	gotTarget uuid.UUID
}

func (f *fakeService) UnlinkGoogle(_ context.Context, actor auth.Principal, target uuid.UUID) error {
	f.gotActor, f.gotTarget = actor, target
	return f.err
}

func TestUnlinkGoogleEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	access, err := auth.NewAccessTokens("user-handler-test-secret-32-bytes!!", 15*time.Minute)
	require.NoError(t, err)

	token := func(role auth.Role) string {
		tok, _, err := access.Issue(auth.Principal{UserID: uuid.New(), Role: role})
		require.NoError(t, err)
		return tok
	}

	target := uuid.New()
	tests := []struct {
		name       string
		path       string
		token      string
		svcErr     error
		wantStatus int
	}{
		{"admin", "/api/v1/users/" + target.String() + "/google-link", token(auth.RoleAdmin), nil, http.StatusNoContent},
		{"manager blocked by token role", "/api/v1/users/" + target.String() + "/google-link", token(auth.RoleManager), nil, http.StatusForbidden},
		{"no token", "/api/v1/users/" + target.String() + "/google-link", "", nil, http.StatusUnauthorized},
		{"bad id", "/api/v1/users/not-a-uuid/google-link", token(auth.RoleAdmin), nil, http.StatusNotFound},
		{"self", "/api/v1/users/" + target.String() + "/google-link", token(auth.RoleAdmin), ErrCannotUnlinkSelf, http.StatusConflict},
		{"demoted since token", "/api/v1/users/" + target.String() + "/google-link", token(auth.RoleAdmin), auth.ErrForbidden, http.StatusForbidden},
		{"unknown target", "/api/v1/users/" + target.String() + "/google-link", token(auth.RoleAdmin), ErrNotFound, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeService{err: tt.svcErr}
			r := gin.New()
			NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil))).
				RegisterRoutes(r.Group("/api/v1"), auth.RequireAuth(access))

			req := httptest.NewRequest(http.MethodDelete, tt.path, nil)
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantStatus == http.StatusNoContent {
				assert.Equal(t, target, svc.gotTarget)
			}
		})
	}
}
