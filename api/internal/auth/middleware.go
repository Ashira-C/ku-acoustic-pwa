package auth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

const principalKey = "auth.principal"

type accessVerifier interface {
	Verify(token string) (Principal, error)
}

// RequireAuth rejects requests without a valid "Authorization: Bearer <token>"
// header and stores the Principal for later handlers and the RBAC middleware.
func RequireAuth(v accessVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			unauthorized(c)
			return
		}
		p, err := v.Verify(token)
		if err != nil {
			unauthorized(c)
			return
		}
		c.Set(principalKey, p)
		c.Next()
	}
}

// PrincipalFrom returns the authenticated user. ok is false if RequireAuth
// did not run on this route, which is a wiring bug in the router.
func PrincipalFrom(c *gin.Context) (Principal, bool) {
	v, exists := c.Get(principalKey)
	if !exists {
		return Principal{}, false
	}
	p, ok := v.(Principal)
	return p, ok
}

func bearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func unauthorized(c *gin.Context) {
	// Tells clients which scheme to use; the frontend reacts to 401 by refreshing.
	c.Header("WWW-Authenticate", `Bearer realm="api"`)
	httpx.Error(c, http.StatusUnauthorized, "unauthorized", "missing or invalid access token")
}
