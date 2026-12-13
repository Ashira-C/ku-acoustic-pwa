package auth

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/httpx"
)

// ErrForbidden: authenticated, but the role does not allow this action.
var ErrForbidden = errors.New("auth: not allowed")

// roleRank encodes the hierarchy ADMIN ⊇ MANAGER ⊇ MEMBER.
var roleRank = map[Role]int{
	RoleMember:  1,
	RoleManager: 2,
	RoleAdmin:   3,
}

// AtLeast reports whether r includes every permission of min.
// Unknown roles never pass, so a typo cannot open a door.
func (r Role) AtLeast(min Role) bool {
	return r.Valid() && min.Valid() && roleRank[r] >= roleRank[min]
}

// RequireRole rejects requests whose access token carries a role below min.
// It must run after RequireAuth. The role comes from the token, so it can be up
// to one access-token lifetime (15 min) old; actions that change accounts or
// roles re-check the actor's current role in the database (see internal/user).
func RequireRole(min Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, ok := PrincipalFrom(c)
		if !ok {
			// RequireAuth did not run before this: a routing bug, not the user's fault.
			httpx.Error(c, http.StatusInternalServerError, "internal_error", "something went wrong")
			return
		}
		if !p.Role.AtLeast(min) {
			httpx.Error(c, http.StatusForbidden, "forbidden", "you do not have permission to do this")
			return
		}
		c.Next()
	}
}

// CheckRoleChange holds the role rules from Phase 0 in one place, so every
// feature that changes a role (member management, appoint manager) applies
// the same rules:
//
//   - granting or removing ADMIN: only an ADMIN
//   - MEMBER → MANAGER (appoint) and MANAGER → MEMBER (remove): a MANAGER or
//     ADMIN, so the outgoing committee can hand over to the next one
//     (appoint the new team, then step down) without needing the admin
//
// "Never leave zero admins" needs a count from the database, so the caller
// checks it inside the same transaction as the update.
func CheckRoleChange(actor, from, to Role) error {
	if !actor.Valid() || !from.Valid() || !to.Valid() {
		return ErrForbidden
	}
	switch {
	case from == to:
		return nil
	case from == RoleAdmin || to == RoleAdmin:
		if actor == RoleAdmin {
			return nil
		}
	case (from == RoleMember && to == RoleManager) || (from == RoleManager && to == RoleMember):
		if actor.AtLeast(RoleManager) {
			return nil
		}
	}
	return ErrForbidden
}
