package web

import (
	"errors"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// errControlForbidden is audited (and surfaced) when a caller may open the
// thread but is not authorized to cancel/reset it.
var errControlForbidden = errors.New("forbidden: not authorized to control this session")

// canControlSessionActor is canControlSession for a resolved actor and role
// (cookie session or user-MCP principal).
func canControlSessionActor(userID string, role config.WebRole, ent sessionstore.Entry) bool {
	if config.RoleAtLeast(role, config.WebRoleAdmin) {
		return true
	}
	if !ent.HasOwner() {
		return true
	}
	return ent.CanControl(userID)
}
