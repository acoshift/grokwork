package web

import (
	"net/url"
	"strings"

	"github.com/moonrhythm/hime"

	"github.com/acoshift/grokwork/internal/audit"
)

// accountSettings is a person's own settings. It says whether a Cursor API key
// is set and never carries the key, so no template can print it.
type accountSettings struct {
	Available     bool // signed in, and the key store loaded
	CursorKeySet  bool
	CursorKeyDate string
	// WakeOn is false while an admin has not turned the wake hook on for this
	// account. A key may still be saved; it is just not used yet.
	WakeOn  bool
	ActorID string
}

func (s *Server) accountSettingsPage(ctx *hime.Context) error {
	d := s.basePage(ctx)
	d.Title = "Settings"
	d.IsAccount = true
	d.Flash = strings.TrimSpace(ctx.FormValue("ok"))
	d.Error = strings.TrimSpace(ctx.FormValue("err"))
	sess := sessionFromContext(ctx.Context())
	keys := s.bot.CursorKeys()
	if s.cfg.WebAuthEnabled() && sess != nil && keys != nil {
		d.AccountSettings = accountSettings{
			Available: true,
			WakeOn:    s.cfg.GrokBuildHookAllowed(sess.DiscordUserID),
			ActorID:   sess.DiscordUserID,
		}
		if at, ok := keys.SavedAt(sess.DiscordUserID); ok {
			d.AccountSettings.CursorKeySet = true
			d.AccountSettings.CursorKeyDate = at.Local().Format("2006-01-02")
		}
	}
	return s.viewPage(ctx, "account_settings", d)
}

// postCursorKey saves or replaces the signed-in person's key. No message or
// audit row may carry the submitted value.
func (s *Server) postCursorKey(ctx *hime.Context) error {
	sess := sessionFromContext(ctx.Context())
	replaced, err := s.bot.CursorKeys().Set(sess.DiscordUserID, ctx.PostFormValue("key"))
	s.auditAction(ctx, audit.ActionCursorKeySet, err, map[string]any{"replaced": replaced})
	if err != nil {
		return settingsRedirect(ctx, "err", err.Error())
	}
	if replaced {
		return settingsRedirect(ctx, "ok", "Cursor API key replaced")
	}
	return settingsRedirect(ctx, "ok", "Cursor API key saved")
}

func (s *Server) postCursorKeyClear(ctx *hime.Context) error {
	sess := sessionFromContext(ctx.Context())
	had, err := s.bot.CursorKeys().Clear(sess.DiscordUserID)
	s.auditAction(ctx, audit.ActionCursorKeyClear, err, map[string]any{"had": had})
	if err != nil {
		return settingsRedirect(ctx, "err", err.Error())
	}
	return settingsRedirect(ctx, "ok", "Cursor API key cleared")
}

func settingsRedirect(ctx *hime.Context, key, msg string) error {
	return ctx.Redirect("/account/settings?" + url.Values{key: {audit.ScrubPaths(msg)}}.Encode())
}
