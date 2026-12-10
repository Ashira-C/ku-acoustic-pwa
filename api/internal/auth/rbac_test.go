package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoleAtLeast(t *testing.T) {
	tests := []struct {
		role, min Role
		want      bool
	}{
		{RoleAdmin, RoleAdmin, true},
		{RoleAdmin, RoleManager, true},
		{RoleAdmin, RoleMember, true},
		{RoleManager, RoleAdmin, false},
		{RoleManager, RoleManager, true},
		{RoleManager, RoleMember, true},
		{RoleMember, RoleAdmin, false},
		{RoleMember, RoleManager, false},
		{RoleMember, RoleMember, true},
		{"SUPERUSER", RoleMember, false},
		{RoleAdmin, "SUPERUSER", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(string(tt.role)+"_vs_"+string(tt.min), func(t *testing.T) {
			assert.Equal(t, tt.want, tt.role.AtLeast(tt.min))
		})
	}
}

func TestRequireRole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	access := newTestAccessTokens(t, time.Now())

	r := gin.New()
	r.GET("/manager-only", RequireAuth(access), RequireRole(RoleManager), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	r.GET("/miswired", RequireRole(RoleMember), func(c *gin.Context) { c.Status(http.StatusNoContent) })

	call := func(path string, role Role) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if role != "" {
			tok, _, err := access.Issue(Principal{UserID: uuid.New(), Role: role})
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	assert.Equal(t, http.StatusNoContent, call("/manager-only", RoleAdmin))
	assert.Equal(t, http.StatusNoContent, call("/manager-only", RoleManager))
	assert.Equal(t, http.StatusForbidden, call("/manager-only", RoleMember))
	assert.Equal(t, http.StatusUnauthorized, call("/manager-only", ""), "no token: 401 before the role check")
	assert.Equal(t, http.StatusInternalServerError, call("/miswired", RoleAdmin), "RequireRole without RequireAuth is a bug")
}

func TestCheckRoleChange(t *testing.T) {
	A, M, U := RoleAdmin, RoleManager, RoleMember
	tests := []struct {
		name            string
		actor, from, to Role
		allowed         bool
	}{
		{"admin makes admin", A, M, A, true},
		{"admin removes admin", A, A, M, true},
		{"admin appoints manager", A, U, M, true},
		{"admin removes manager", A, M, U, true},
		{"manager appoints manager", M, U, M, true},
		{"manager removes manager (committee handover)", M, M, U, true},
		{"manager cannot make admin", M, M, A, false},
		{"manager cannot make member admin", M, U, A, false},
		{"manager cannot demote admin", M, A, M, false},
		{"member cannot appoint", U, U, M, false},
		{"no change is fine", U, M, M, true},
		{"unknown target role", A, U, "OWNER", false},
		{"unknown actor role", "OWNER", U, M, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckRoleChange(tt.actor, tt.from, tt.to)
			if tt.allowed {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, ErrForbidden)
			}
		})
	}
}
