package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

// TestTeamMemberIsEligibleReviewer pins the reviewer dropdown against the bug
// the team model exposes: it read AllowedUserIDs, so a builder who was only on
// the project through a team could never be asked for a review.
func TestTeamMemberIsEligibleReviewer(t *testing.T) {
	srv, cfg, _ := testServer(t)
	if err := cfg.SetProjectTeam("proj", "eng", "Engineering", "builder"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddProjectTeamMember("proj", "eng", "discord:eng-1"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectTeam("proj", "support", "Support", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddProjectTeamMember("proj", "support", "sup-1"); err != nil {
		t.Fatal(err)
	}

	if !srv.canRequestReviewer("proj", "eng-1") {
		t.Fatal("team-only builder is not an eligible reviewer")
	}
	if srv.canRequestReviewer("proj", "sup-1") {
		t.Fatal("operator team must not be reviewer-eligible (not builder-class)")
	}

	opts := srv.reviewerOptions("proj")
	ids := make(map[string]bool, len(opts))
	for _, o := range opts {
		ids[o.ID] = true
	}
	// The option id is the bare snowflake, not "discord:eng-1": reviewstore
	// compares reviewer ids verbatim and the GitHub-login map is snowflake-keyed.
	if !ids["eng-1"] {
		t.Fatalf("reviewer dropdown missing the team-only builder: %+v", opts)
	}
	if ids["discord:eng-1"] {
		t.Fatalf("reviewer id must be the bare subject: %+v", opts)
	}
	if ids["sup-1"] {
		t.Fatalf("reviewer dropdown offered a non-builder: %+v", opts)
	}
}

// TestReviewerAdminIDAcceptsNamespaced covers the one raw-string actor compare
// left in the web layer: webAuth.adminDiscordIds written as "discord:<id>" has
// to match a runtime bare snowflake, like containsID does everywhere else.
func TestReviewerAdminIDAcceptsNamespaced(t *testing.T) {
	srv, cfg, _ := testServer(t)
	cfg.WebAuth = &config.WebAuthConfig{AdminDiscordIDs: []string{"discord:root-1"}}
	if !srv.reviewerOnProject("proj", "root-1") {
		t.Fatal(`admin id "discord:root-1" did not match runtime id "root-1"`)
	}
	if srv.reviewerOnProject("proj", "root-2") {
		t.Fatal("unrelated id matched the admin list")
	}
}

// TestConfigDigestTracksTeams: the config page auto-refreshes off fpConfig, so a
// team edit that leaves the digest unchanged makes the Access tab go stale.
func TestConfigDigestTracksTeams(t *testing.T) {
	srv, cfg, _ := testServer(t)
	base := srv.fpConfig()

	if err := cfg.SetProjectTeam("proj", "eng", "Engineering", "builder"); err != nil {
		t.Fatal(err)
	}
	afterCreate := srv.fpConfig()
	if afterCreate == base {
		t.Fatal("creating a team did not move the config digest")
	}

	if err := cfg.AddProjectTeamMember("proj", "eng", "eng-1"); err != nil {
		t.Fatal(err)
	}
	afterMember := srv.fpConfig()
	if afterMember == afterCreate {
		t.Fatal("adding a team member did not move the config digest")
	}

	// A rename changes no membership, so MemberIDs alone would not notice it.
	if err := cfg.SetProjectTeam("proj", "eng", "Platform", "builder"); err != nil {
		t.Fatal(err)
	}
	if srv.fpConfig() == afterMember {
		t.Fatal("renaming a team did not move the config digest")
	}
}

// TestConfigDigestTracksIntraProjectTeamMove covers the gap TestConfigDigestTracksTeams
// leaves: MemberIDs is a deduped UNION of direct members and every team's
// members, so moving one person from team A to team B inside the same project
// leaves that union byte-identical. Before each team contributed its own member
// list to the digest, the Access tab kept showing the old assignment to every
// other viewer — and that page is the audit surface for adminProject now that
// the Discord mod bypass is gone.
func TestConfigDigestTracksIntraProjectTeamMove(t *testing.T) {
	srv, cfg, _ := testServer(t)

	for _, team := range []struct{ key, label string }{{"eng", "Engineering"}, {"support", "Support"}} {
		if err := cfg.SetProjectTeam("proj", team.key, team.label, "builder"); err != nil {
			t.Fatal(err)
		}
	}
	if err := cfg.AddProjectTeamMember("proj", "eng", "mover-1"); err != nil {
		t.Fatal(err)
	}
	before := srv.fpConfig()

	// Move the same person across teams: the union of all members is unchanged.
	if err := cfg.RemoveProjectTeamMember("proj", "eng", "mover-1"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddProjectTeamMember("proj", "support", "mover-1"); err != nil {
		t.Fatal(err)
	}

	if got := srv.fpConfig(); got == before {
		t.Fatal("moving a member between two teams did not move the config digest — " +
			"per-team member lists are missing from fpConfig, so the Access tab goes stale")
	}
}
