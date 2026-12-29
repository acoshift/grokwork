package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func (s *Server) userAPIWhoami(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolWhoami, nil)
}
func (s *Server) userAPIProjects(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolProjectsList, nil)
}
func (s *Server) userAPIProjectGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolProjectGet, map[string]any{"project": r.PathValue("project")})
}
func (s *Server) userAPIToday(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolTodayList, userAPIQueryArgs(r))
}
func (s *Server) userAPITodayScoped(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolTodayList, args)
}
func (s *Server) userAPIInbox(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolInboxList, nil)
}
func (s *Server) userAPISearch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSearch, userAPIQueryArgs(r))
}
func (s *Server) userAPIReviews(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolReviewsList, userAPIQueryArgs(r))
}
func (s *Server) userAPISessions(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionsList, userAPIQueryArgs(r))
}
func (s *Server) userAPISessionsScoped(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolSessionsList, args)
}
func (s *Server) userAPISessionGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionGet, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionStatus(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionStatus, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionStart(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolSessionStart, args)
}
func (s *Server) userAPISessionContinue(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["sessionId"] = r.PathValue("sessionId")
	s.userAPICall(w, r, p, usermcp.ToolSessionContinue, args)
}
func (s *Server) userAPISessionCancel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionCancel, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionReset(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionReset, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionDequeue(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["sessionId"] = r.PathValue("sessionId")
	s.userAPICall(w, r, p, usermcp.ToolSessionDequeue, args)
}
func (s *Server) userAPISessionClaim(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionClaim, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionVerify(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionVerify, map[string]any{"sessionId": r.PathValue("sessionId")})
}

// userAPISessionShip ships a session that was held back, after its checks or, with
// anyway, without them.
func (s *Server) userAPISessionShip(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id := r.PathValue("sessionId")
	_, project, err := s.userMCPLoadVisibleSession(p, id)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	if !s.checksWrite(w, p, project) {
		return
	}
	anyway, _ := opsArgBool(args, "anyway")
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		err = errUserMCPForbidden
	} else {
		err = s.bot.ShipAgain(id, anyway, bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName})
	}
	s.auditUserP(p, audit.ActionSessionShip, err, map[string]any{"threadId": id, "project": project, "anyway": anyway})
	s.writeUserAPIResult(w, err, map[string]any{"ok": err == nil, "sessionId": id})
}
func (s *Server) userAPISessionLabel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["sessionId"] = r.PathValue("sessionId")
	s.userAPICall(w, r, p, usermcp.ToolSessionLabel, args)
}
func (s *Server) userAPISessionGoal(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["sessionId"] = r.PathValue("sessionId")
	s.userAPICall(w, r, p, usermcp.ToolSessionGoal, args)
}
func (s *Server) userAPISessionWatch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionWatch, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionUnwatch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolSessionUnwatch, map[string]any{"sessionId": r.PathValue("sessionId")})
}
func (s *Server) userAPISessionQuestionAnswer(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	out, err := s.userAPIAnswerQuestion(p, r.PathValue("sessionId"), r.PathValue("qid"), args)
	s.writeUserAPIResult(w, err, out)
}
func (s *Server) userAPISessionDiff(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["sessionId"] = r.PathValue("sessionId")
	s.userAPICall(w, r, p, usermcp.ToolSessionDiff, args)
}

func (s *Server) userAPICases(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolCasesList, userAPIQueryArgs(r))
}
func (s *Server) userAPICasesScoped(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolCasesList, args)
}
func (s *Server) userAPICaseGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	key := r.PathValue("key")
	args := map[string]any{}
	if strings.HasPrefix(key, "w_") || looksLikeSessionID(key) {
		args["sessionId"] = key
	} else {
		args["key"] = key
	}
	s.userAPICall(w, r, p, usermcp.ToolCaseGet, args)
}
func looksLikeSessionID(id string) bool {
	if strings.HasPrefix(id, "w_") {
		return true
	}
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(id) >= 16
}
func (s *Server) userAPICaseCreate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolCaseCreate, args)
}
func (s *Server) userAPICaseEscalate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseEscalate)
}
func (s *Server) userAPICaseAnswer(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseAnswer)
}
func (s *Server) userAPICaseClose(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseClose)
}
func (s *Server) userAPICaseReopen(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseReopen)
}
func (s *Server) userAPICaseCustomerUpdate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseCustomerUpdate)
}
func (s *Server) userAPICaseLink(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseLink)
}
func (s *Server) userAPICaseUnlink(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICaseAction(w, r, p, usermcp.ToolCaseUnlink)
}
func (s *Server) userAPICaseAction(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["sessionId"] = r.PathValue("sessionId")
	s.userAPICall(w, r, p, tool, args)
}

func (s *Server) userAPIIssues(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolIssuesList, args)
}
func (s *Server) userAPIIssueGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["number"] = pathInt(r, "n")
	s.userAPICall(w, r, p, usermcp.ToolIssueGet, args)
}
func (s *Server) userAPIIssueCreate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolIssueCreate)
}
func (s *Server) userAPIIssueComment(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIIssueNBody(w, r, p, usermcp.ToolIssueComment)
}
func (s *Server) userAPIIssueClose(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIIssueNBody(w, r, p, usermcp.ToolIssueClose)
}
func (s *Server) userAPIIssueFix(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIIssueNBody(w, r, p, usermcp.ToolIssueFix)
}
func (s *Server) userAPIIssueImplement(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIIssueNBody(w, r, p, usermcp.ToolIssueImplement)
}
func (s *Server) userAPIIssuePlan(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIIssueNBody(w, r, p, usermcp.ToolIssuePlan)
}
func (s *Server) userAPIIssueItemStart(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIIssueNBody(w, r, p, usermcp.ToolIssueItemStart)
}
func (s *Server) userAPIIssueNBody(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	args["number"] = pathInt(r, "n")
	s.userAPICall(w, r, p, tool, args)
}
func (s *Server) userAPIProjectBody(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, tool, args)
}

func (s *Server) userAPILinearList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolLinearList, map[string]any{"project": r.PathValue("project")})
}
func (s *Server) userAPILinearGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolLinearGet, map[string]any{"project": r.PathValue("project"), "identifier": r.PathValue("identifier")})
}
func (s *Server) userAPILinearFix(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	args["identifier"] = r.PathValue("identifier")
	s.userAPICall(w, r, p, usermcp.ToolLinearFix, args)
}
func (s *Server) userAPIClickUpList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolClickUpList, map[string]any{"project": r.PathValue("project")})
}
func (s *Server) userAPIClickUpGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolClickUpGet, map[string]any{"project": r.PathValue("project"), "id": r.PathValue("id")})
}
func (s *Server) userAPIClickUpFix(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	args["id"] = r.PathValue("id")
	s.userAPICall(w, r, p, usermcp.ToolClickUpFix, args)
}
func (s *Server) userAPIErrorsList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolErrorsList, args)
}
func (s *Server) userAPIErrorGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["src"] = r.PathValue("src")
	args["id"] = r.PathValue("id")
	s.userAPICall(w, r, p, usermcp.ToolErrorGet, args)
}
func (s *Server) userAPIErrorInvestigate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIErrorStart(w, r, p, usermcp.ToolErrorInvestigate)
}
func (s *Server) userAPIErrorFix(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIErrorStart(w, r, p, usermcp.ToolErrorFix)
}
func (s *Server) userAPIErrorResolve(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIErrorStart(w, r, p, usermcp.ToolErrorResolve)
}
func (s *Server) userAPIErrorStart(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	args["src"] = r.PathValue("src")
	args["id"] = r.PathValue("id")
	s.userAPICall(w, r, p, tool, args)
}

func (s *Server) userAPIShip(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolShipList, userAPIQueryArgs(r))
}
func (s *Server) userAPIShipScoped(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolShipList, args)
}
func (s *Server) userAPIReviewsScoped(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolReviewsList, args)
}
func (s *Server) userAPIPRArgs(r *http.Request, body bool, w http.ResponseWriter) (map[string]any, bool) {
	args := userAPIQueryArgs(r)
	if body {
		decoded, ok := s.userAPIBody(w, r)
		if !ok {
			return nil, false
		}
		args = userAPIMerge(args, decoded)
	}
	args["owner"] = r.PathValue("owner")
	args["repo"] = r.PathValue("repo")
	args["number"] = pathInt(r, "n")
	return args, true
}
func (s *Server) userAPIPRGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIPRArgs(r, false, w)
	if !ok {
		return
	}
	s.userAPICall(w, r, p, usermcp.ToolPRGet, args)
}
func (s *Server) userAPIPRDiff(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIPRArgs(r, false, w)
	if !ok {
		return
	}
	s.userAPICall(w, r, p, usermcp.ToolPRDiff, args)
}
func (s *Server) userAPIPRComment(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRComment)
}
func (s *Server) userAPIPRClose(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRClose)
}
func (s *Server) userAPIPRTeamReview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRTeamReview)
}
func (s *Server) userAPIPRGitHubReview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRGitHubReview)
}
func (s *Server) userAPIPRReviewRequest(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRReviewRequest)
}
func (s *Server) userAPIPRReviewCancel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRReviewRequestCancel)
}
func (s *Server) userAPIPRAgentReview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRAgentReview)
}
func (s *Server) userAPIPRQuickReview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRQuickReview)
}
func (s *Server) userAPIPRFixFindings(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRFixFindings)
}
func (s *Server) userAPIPRAddressCI(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRAddressCI)
}
func (s *Server) userAPIPRAddressReview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRAddressReview)
}
func (s *Server) userAPIPRAsk(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRAsk)
}
func (s *Server) userAPIPRResolveConflicts(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRResolveConflicts)
}
func (s *Server) userAPIPRUpdateBranch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRUpdateBranch)
}
func (s *Server) userAPIPRMerge(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRMerge)
}
func (s *Server) userAPIPRMergeCancel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIPRBody(w, r, p, usermcp.ToolPRMergeCancel)
}
func (s *Server) userAPIPRBody(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string) {
	args, ok := s.userAPIPRArgs(r, true, w)
	if !ok {
		return
	}
	s.userAPICall(w, r, p, tool, args)
}

func (s *Server) userAPICommitsList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolCommitsList, args)
}
func (s *Server) userAPICommitGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["sha"] = r.PathValue("sha")
	s.userAPICall(w, r, p, usermcp.ToolCommitGet, args)
}
func (s *Server) userAPICommitDiff(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["sha"] = r.PathValue("sha")
	s.userAPICall(w, r, p, usermcp.ToolCommitDiff, args)
}
func (s *Server) userAPICommitsFetch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolCommitsFetch)
}
func (s *Server) userAPICommitReview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	args["sha"] = r.PathValue("sha")
	s.userAPICall(w, r, p, usermcp.ToolCommitReview, args)
}
func (s *Server) userAPICommitRevert(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	args["sha"] = r.PathValue("sha")
	s.userAPICall(w, r, p, usermcp.ToolCommitRevert, args)
}
func (s *Server) userAPICherryPick(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolCommitsCherryPick)
}
func (s *Server) userAPICodeList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolCodeList, args)
}
func (s *Server) userAPICodeRaw(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	out, err := s.userMCPCodeRaw(p, args)
	s.writeUserAPIResult(w, err, out)
}
func (s *Server) userAPICodeFetch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolCodeFetch)
}

func (s *Server) userAPIDeployList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolDeployList, args)
}
func (s *Server) userAPIDeployGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolDeployGet, map[string]any{"project": r.PathValue("project"), "runId": r.PathValue("runId")})
}
func (s *Server) userAPIDeployLog(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["runId"] = r.PathValue("runId")
	s.userAPICall(w, r, p, usermcp.ToolDeployLog, args)
}
func (s *Server) userAPIDeployTrigger(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolDeployTrigger)
}
func (s *Server) userAPIDeployCancel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolDeployCancel, map[string]any{"project": r.PathValue("project"), "runId": r.PathValue("runId")})
}
func (s *Server) userAPIDeployRedeploy(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolDeployRedeploy, map[string]any{"project": r.PathValue("project"), "runId": r.PathValue("runId")})
}
func (s *Server) userAPIDeployGenerate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolDeployGenerate)
}
func (s *Server) userAPIActionsList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolActionsList, args)
}
func (s *Server) userAPIActionsRun(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["runId"] = r.PathValue("runId")
	s.userAPICall(w, r, p, usermcp.ToolActionsRun, args)
}
func (s *Server) userAPIActionsJobLog(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	args["runId"] = r.PathValue("runId")
	if args["jobId"] == nil && args["job"] != nil {
		args["jobId"] = args["job"]
	}
	if _, err := s.userMCPOpsProject(p, r.PathValue("project")); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	jobID, ok := opsArgInt64(args, "jobId")
	if !ok || jobID <= 0 {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", "invalid job id")
		return
	}
	args["jobId"] = jobID
	s.userAPICall(w, r, p, usermcp.ToolActionsRun, args)
}
func (s *Server) userAPIActionsDispatch(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolActionsDispatch)
}
func (s *Server) userAPIFilesList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolFilesList, args)
}
func (s *Server) userAPIFilesDownload(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolFilesDownload, args)
}
func (s *Server) userAPIFilesPreview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	out, err := s.userMCPFilesPreview(p, args)
	if err != nil && strings.Contains(err.Error(), "cannot be previewed") {
		writeUserAPIError(w, http.StatusUnsupportedMediaType, "unsupported", err.Error())
		return
	}
	s.writeUserAPIResult(w, err, out)
}
func (s *Server) userAPIFilesUpload(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolFilesUpload)
}
func (s *Server) userAPIFilesDelete(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPIProjectBody(w, r, p, usermcp.ToolFilesDelete)
}
func (s *Server) userAPIWorktrees(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolWorktreesList, userAPIQueryArgs(r))
}
func (s *Server) userAPIWorktreesScoped(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolWorktreesList, args)
}
func (s *Server) userAPIWorktreesPrune(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	s.userAPICall(w, r, p, usermcp.ToolWorktreesPrune, args)
}
func (s *Server) userAPIWorktreesPruneIdle(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolWorktreesPruneIdle, nil)
}
func (s *Server) userAPITokensList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolAPITokensList, nil)
}
func (s *Server) userAPITokensMint(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	s.userAPICall(w, r, p, usermcp.ToolAPITokensMint, args)
}
func (s *Server) userAPITokensRevoke(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	s.userAPICall(w, r, p, usermcp.ToolAPITokensRevoke, args)
}

func pathInt(r *http.Request, key string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(r.PathValue(key)))
	return n
}
