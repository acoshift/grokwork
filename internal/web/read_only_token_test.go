package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func readOnlyToken(t *testing.T, srv *Server, owner string) string {
	t.Helper()
	wire, _, err := srv.loginTokens.Mint(logintoken.MintOpts{OwnerID: owner, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

// The token of an admin, on a server with everything on, still only reads.
func TestReadOnlyTokenOnlyReads(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features = config.WebAuthFeatures{StartSessions: true, GitHubWrites: true, Merge: true, PRReviews: true, Deploy: true, Storage: true, ProjectAgent: true}
		cfg.Projects["other"] = config.ProjectConfig{Path: t.TempDir()}
	})
	enableUserMCP(t, f.cfg)
	token := readOnlyToken(t, f.srv, "admin-1")

	var list struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(mcpRPC(t, f.srv, token, "tools/list", nil).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var offered []string
	for _, tool := range list.Result.Tools {
		offered = append(offered, tool.Name)
	}
	if !slices.Contains(offered, usermcp.ToolCodeSearch) || !slices.Contains(offered, usermcp.ToolSessionGet) {
		t.Errorf("offered %v", offered)
	}
	for _, def := range usermcp.ToolDefs() {
		reads := def.Annotations.ReadOnlyHint
		if slices.Contains(offered, def.Name) && !reads {
			t.Errorf("offered %s", def.Name)
		}
		if reads {
			continue
		}
		if out, isErr, _ := mcpTool(t, f.srv, token, def.Name, map[string]any{"project": "proj"}); !isErr {
			t.Errorf("%s: %v", def.Name, out)
		}
	}
	me, _, _ := mcpTool(t, f.srv, token, usermcp.ToolWhoami, nil)
	caps, _ := json.Marshal(me["capabilities"])
	if me["readOnly"] != true || me["role"] != "viewer" || strings.Contains(string(caps), "true") {
		t.Errorf("whoami: %v", me)
	}
	// All projects come with the admin role, which the token does not have.
	if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolCodeList, map[string]any{"project": "other"}); !isErr {
		t.Errorf("read a project its owner is no member of: %v", out)
	}
	if row := lastAuditRow(t, f.srv, audit.ActionAccessDeny, false); row.Detail["readOnly"] != true {
		t.Errorf("audit: %+v", row)
	}
}

// Everywhere else the token would be worth more than reading.
func TestReadOnlyTokenWorksForTheUserMCPOnly(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	if err := f.cfg.SetUserAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	h := f.srv.Handler()
	token, full := readOnlyToken(t, f.srv, "member-1"), mintMemberLoginToken(t, f.srv)
	if sid := postedSessionID(postLoginToken(t, h, token, "/")); sid != "" {
		t.Error("signed in")
	}
	if sid := postedSessionID(postLoginToken(t, h, full, "/")); sid == "" {
		t.Error("a full token did not sign in")
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", token, "", ""); w.Code != http.StatusForbidden {
		t.Errorf("API: %d %s", w.Code, w.Body)
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", full, "", ""); w.Code != http.StatusOK {
		t.Errorf("API with a full token: %d %s", w.Code, w.Body)
	}
}

// What reads the role again, later in a call or for a link, must lower it again.
func TestReadOnlyTokenStaysReadOnlyLater(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	_, rec, err := f.srv.loginTokens.Mint(logintoken.MintOpts{OwnerID: "admin-1", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	p := userMCPPrincipal{ActorID: "admin-1", Role: config.WebRoleViewer, TokenID: rec.ID, ReadOnly: true}
	if p, err := f.srv.userMCPStillAllowed(p); err != nil || p.Role != config.WebRoleViewer {
		t.Errorf("role=%s err=%v", p.Role, err)
	}
	p.ReadOnly = false
	if p, err := f.srv.userMCPStillAllowed(p); err != nil || p.Role != config.WebRoleAdmin {
		t.Errorf("full token: role=%s err=%v", p.Role, err)
	}
}

func TestAccountAPIMakesReadOnlyTokens(t *testing.T) {
	f := newAuthFixture(t, nil)
	c := signIn(t, f.srv, "member-1", config.WebRoleMember)
	c.post("/account/tokens", map[string]any{"readOnly": true}).want(200, `"secret":"gr_`)
	c.get("/account/tokens").want(200, `"readOnly":true`)
	if row := lastAuditRow(t, f.srv, audit.ActionLoginTokenCreate, true); row.Detail["readOnly"] != true {
		t.Errorf("audit: %+v", row)
	}
	// Anything unclear must not become a token with full rights.
	c.post("/account/tokens", map[string]any{"readOnly": "yes"}).want(400)
	c.post("/account/tokens", nil).want(200, `"secret":"gl_`)
}
