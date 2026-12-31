package web

import (
	"cmp"
	"errors"
	"log"
	"time"

	"github.com/acoshift/grokwork/internal/config"
)

// setProjectSpendLimit saves a project's spending limit. A null amount
// removes it. A field that is left out stays as stored.
func (s *Server) setProjectSpendLimit(project string, args map[string]any) (map[string]any, error) {
	now, _ := s.cfg.ProjectSpendLimit(project)
	usd := now.MonthlyUSD
	if v, ok := args["monthlyUsd"]; ok {
		switch v := v.(type) {
		case nil:
			usd = nil
		case float64:
			usd = &v
		default:
			return nil, errors.New("monthlyUsd must be a number of dollars, or null for no limit")
		}
	}
	err := s.cfg.SetProjectSpendLimit(project, usd, argStringOrStored(args, "atLimit", cmp.Or(now.AtLimit, config.SpendLimitWarn)))
	if err != nil {
		return nil, err
	}
	s.bot.NoteSpend(project)
	return map[string]any{"ok": true}, nil
}

// addSpendLimitJSON adds how much of the project's limit is used, if it has one. The
// caller has checked that the viewer may see the project.
func (s *Server) addSpendLimitJSON(out map[string]any, project string) error {
	st, ok, err := s.bot.SpendLimit(project)
	if err != nil {
		log.Printf("error: spending limit project=%s: %v", project, err)
		return err
	}
	if !ok {
		return nil
	}
	out["limit"] = map[string]any{
		"month": st.Key, "limitUsd": st.LimitUSD, "usedUsd": st.Dollars, "percent": st.Percent(),
		"atLimit": map[bool]string{true: config.SpendLimitStop, false: config.SpendLimitWarn}[st.Stops],
		"reached": st.Reached(), "resetsAt": st.End().Format(time.RFC3339),
		// With one of these above 0, usedUsd is a minimum.
		"minimum": st.Minimum(), "unpriced": st.Unpriced, "unreported": st.Unreported,
		"unpricedModels": userMCPStringList(st.UnpricedModels),
	}
	return nil
}
