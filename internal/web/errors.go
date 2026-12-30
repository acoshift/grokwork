package web

import (
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	"github.com/acoshift/grokwork/internal/errsrc/gcperr"
	sentrycli "github.com/acoshift/grokwork/internal/errsrc/sentry"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

const (
	errorListCap           = 50
	errorNotFound          = "Error not found"
	errorDeploysLocator    = "location and name are required"
	errorCannotResolve     = "cannot resolve error"
	errorGrokBannerBuilder = "This investigate run is on Grok, which cannot attach grokwork MCP (`--deny MCPTool`). It will not fetch the sample stack. Pick Claude for this session, or use **Fix** (ship/fix attaches MCP)."
	errorGrokBannerOther   = "This investigate run is on Grok, which cannot attach grokwork MCP. It will not fetch the sample stack. Ask a builder to start this session on Claude, or to Fix it."
)

func (s *Server) deploysClient(project string) *deploys.Client {
	opts := deploys.Options{
		Token: s.cfg.ProjectDeploysAPIToken(project),
	}
	opts.BasicUser, opts.BasicPass = s.cfg.ProjectDeploysBasicAuth(project)
	if s.deploysNew != nil {
		return s.deploysNew(opts)
	}
	return deploys.New(opts)
}

func (s *Server) sentryClient(project string) *sentrycli.Client {
	tok := s.cfg.ProjectSentryAuthToken(project)
	org, proj, base := "", "", ""
	if c := s.cfg.ProjectSentry(project); c != nil {
		org, proj, base = c.Org, c.Project, c.BaseURL
	}
	if s.sentryNew != nil {
		return s.sentryNew(tok, org, proj, base)
	}
	return sentrycli.New(tok, org, proj, base)
}

func (s *Server) gcpClient(project string) *gcperr.Client {
	if s.gcpNew != nil {
		return s.gcpNew(project)
	}
	c := s.cfg.ProjectGCPErrors(project)
	if c == nil {
		return &gcperr.Client{}
	}
	return &gcperr.Client{
		ProjectID: c.ProjectID,
		Service:   c.Service,
		Tokens:    gcperr.TokenSourceFor(c.CredentialsFile),
	}
}

func fillErrorOptsFromGroup(opts *bot.ErrorStartOpts, got errsrc.GroupDetail) {
	if opts == nil {
		return
	}
	opts.Title = got.Title
	opts.URL = got.URL
	opts.Status = got.Status
	opts.Fingerprint = got.Fingerprint
	opts.Count = got.Count
	opts.LastSeen = got.LastSeen
	if got.Location != "" {
		opts.Location = got.Location
	}
	if got.Resource != "" {
		opts.Resource = got.Resource
	}
}

// grokInvestigateLacksMCP is true when an investigate run on this project would
// not attach grokwork MCP because it is Grok and the project has not opted into
// AgentMCPAlways (or the host kill switch is off).
func (s *Server) grokInvestigateLacksMCP(project, actorID, reuseThread string) bool {
	if s.cfg != nil && s.cfg.AgentMCPEnabled() && s.cfg.AgentMCPAlwaysFor(project, actorID) {
		return false
	}
	return s.errorInvestigateOnGrok(project, reuseThread)
}

func (s *Server) errorInvestigateOnGrok(project, reuseThread string) bool {
	if reuseThread != "" && s.bot != nil {
		return s.bot.ThreadAgent(reuseThread) == grokrun.AgentGrok
	}
	if s.cfg == nil {
		return true
	}
	if s.cfg.AutoTaskModel() {
		return s.autoMayUseGrok()
	}
	return s.cfg.ResolveAgentCLI("").Agent.Resolve() == grokrun.AgentGrok
}

func errorGrokBannerCopy(canShip bool) string {
	if canShip {
		return errorGrokBannerBuilder
	}
	return errorGrokBannerOther
}

// sessionErrorNotice is what to know about a session that investigates an error
// on grok, which cannot read the error source. Empty when it does not apply.
func (s *Server) sessionErrorNotice(ent sessionstore.Entry, threadID, actorID string) string {
	if len(ent.Errors) == 0 || ent.Mode != bot.ModeInvestigate {
		return ""
	}
	if s.bot == nil || s.bot.ThreadAgent(threadID) != grokrun.AgentGrok {
		return ""
	}
	if s.cfg == nil || s.cfg.AgentMCPEnabled() && s.cfg.AgentMCPAlwaysFor(ent.Project, actorID) {
		return ""
	}
	return errorGrokBannerCopy(s.cfg.ResolveCapabilities(ent.Project, actorID).CanShip())
}

// lastRunTranscript is what the newest run wrote. A run that was cancelled or
// ran out of turns leaves no reply in the history, and this is the only copy.
func (s *Server) lastRunTranscript(threadID string) string {
	if s.bot == nil {
		return ""
	}
	events := s.bot.Events()
	if events == nil {
		return ""
	}
	evs, err := events.Read(threadID)
	if err != nil {
		return ""
	}
	return timeline.LastRunTranscript(evs)
}

type ErrorTab struct {
	Src   string
	Label string
}

func (s *Server) errorTabs(project string) []ErrorTab {
	var tabs []ErrorTab
	if s.cfg.ProjectDeploysErrorsEnabled(project) {
		tabs = append(tabs, ErrorTab{Src: errsrc.ProviderDeploys, Label: "deploys.app"})
	}
	if s.cfg.ProjectSentryEnabled(project) {
		tabs = append(tabs, ErrorTab{Src: errsrc.ProviderSentry, Label: "Sentry"})
	}
	if s.cfg.ProjectGCPErrorsEnabled(project) {
		tabs = append(tabs, ErrorTab{Src: errsrc.ProviderGCP, Label: "GCP"})
	}
	return tabs
}

func (s *Server) errorSrcEnabled(project, src string) bool {
	switch src {
	case errsrc.ProviderDeploys:
		return s.cfg.ProjectDeploysErrorsEnabled(project)
	case errsrc.ProviderSentry:
		return s.cfg.ProjectSentryEnabled(project)
	case errsrc.ProviderGCP:
		return s.cfg.ProjectGCPErrorsEnabled(project)
	}
	return false
}

func validErrorSrc(src string) bool {
	switch src {
	case errsrc.ProviderDeploys, errsrc.ProviderSentry, errsrc.ProviderGCP:
		return true
	}
	return false
}
