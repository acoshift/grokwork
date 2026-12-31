import Foundation

struct APIErrorBody: Decodable {
    struct Inner: Decodable {
        var code: String?
        var message: String?
    }
    var error: Inner?
    var message: String?
}

struct WhoAmI: Decodable, Hashable {
    var actorId: String
    var displayName: String
    var role: String
    var projects: [String]
    var features: Features
    var capabilities: [String: Caps]

    struct Features: Decodable, Hashable {
        var githubWrites: Bool
        var merge: Bool
        var startSessions: Bool
        var prReviews: Bool
        var deploy: Bool
        var storage: Bool
        var projectAgent: Bool? = nil
    }

    struct Caps: Decodable, Hashable {
        var investigate: Bool?
        var draftCustomerReply: Bool?
        var fileEscalation: Bool?
        var safeOps: Bool?
        var startSessions: Bool?
        var githubWrites: Bool?
        var merge: Bool?
        var approve: Bool?
        var adminProject: Bool?
        var canShip: Bool?
        var canMergePRs: Bool? = nil
    }
}

struct ProjectList: Decodable {
    var projects: [ProjectName]
    var runs: [ActiveRun]?
    struct ProjectName: Decodable, Hashable, Identifiable {
        var name: String
        var running: Int?
        var queued: Int?
        var openPRs: Int?
        var checksFailing: Int?
        var sessions: Int?
        var lastActivity: String?
        var inactive: Bool?
        var id: String { name }
    }
}

struct ActiveRun: Decodable, Hashable, Identifiable {
    var sessionId: String
    var project: String?
    var elapsed: String?
    var queueLen: Int?
    var activity: String?
    var goal: String?
    var sessionKind: String?
    var askPrKey: String?
    var id: String { sessionId }

    /// A run can be the person's own private chat, which has its own screen.
    var route: Route {
        if sessionKind == "project_agent", let project, !project.isEmpty { return .projectAgent(project) }
        if sessionKind == "pr_ask", let project, let key = askPrKey,
           let match = key.wholeMatch(of: /([^\/]+)\/([^#]+)#(\d+)/), let number = Int(match.3) {
            return .prAsk(project, String(match.1), String(match.2), number)
        }
        return .session(sessionId)
    }

    /// The goal says which session this is. What it is doing now goes below.
    var title: String { sessionKind == "project_agent" ? "Your agent chat" : SessionTitle.display(goal, fallback: activityText) }
    var activityText: String { activity?.isEmpty == false ? activity ?? "" : "Working" }
}

struct ProjectOverview: Decodable, Hashable {
    var project: String
    var running: Int?
    var queued: Int?
    var openPRs: Int?
    var checksFailing: Int?
    var casesOpen: Int?
    var investigate: Int?
    var engineering: Int?
    var draft: Int?
    var closed: Int?
    var intake: Int?
    var answered: Int?
    var fixing: Int?
    var shipping: Int?
    var runs: [ActiveRun]?
    var recent: [SessionRow]?
    var recentShown: Int?
    var forcePushTargets: Bool?
    var defaultMode: String?
    var githubRepos: [GitHubRepoRef]?
    var errorSources: [ErrorSource]?
    var linearEnabled: Bool?
    var clickUpEnabled: Bool?
    var deployEnabled: Bool?
    var storageEnabled: Bool?
    var folderEnabled: Bool?
    var checksEnabled: Bool?

    /// The overview sends its runs without goals. The session list has them.
    var namedRuns: [ActiveRun] {
        (runs ?? []).map { run in
            guard run.goal?.isEmpty != false, let row = recent?.first(where: { $0.sessionId == run.sessionId }) else { return run }
            var named = run
            named.goal = row.goal
            return named
        }
    }

    /// Optional screens the project has turned on. A host too old to send a
    /// flag keeps the row, so nothing that works disappears.
    var showsLinear: Bool { linearEnabled ?? true }
    var showsClickUp: Bool { clickUpEnabled ?? true }
    var showsErrors: Bool { errorSources.map { !$0.isEmpty } ?? true }
    var showsDeploys: Bool { deployEnabled ?? true }
    var showsFiles: Bool { storageEnabled ?? true }
    /// The web lists Checks only when the project runs them on this server.
    var showsChecks: Bool { checksEnabled == true }
}

struct ErrorSource: Decodable, Hashable, Identifiable {
    var src: String
    var label: String?
    var id: String { src }
}

struct GitHubRepoRef: Decodable, Hashable, Identifiable {
    var owner: String
    var repo: String
    var id: String { "\(owner)/\(repo)" }
    var slug: String { id }
}

struct QueueItem: Decodable, Hashable, Identifiable {
    var taskId: String
    var authorId: String?
    var authorName: String?
    var mode: String?
    var intent: String?
    var position: Int?
    var id: String { taskId }
}

struct SessionRow: Decodable, Hashable, Identifiable {
    var sessionId: String
    var project: String?
    var goal: String?
    var label: String?
    var mode: String?
    var ownerId: String?
    var ownerName: String?
    var running: Bool?
    var updatedAt: String?
    var url: String?
    var watcherIds: [String]?
    var watching: Bool?
    var caseKey: String?
    var turnCount: Int?
    var lastUser: String?
    var lastPrompt: String?
    var prs: [TrackedPR]?
    var phase: String?
    var resolution: String?
    var sessionKind: String?
    var id: String { sessionId }

    var displayTitle: String {
        SessionTitle.display(goal, fallback: sessionId)
    }
}

enum SessionTitle {
    /// Short row title. A stored goal that is still the raw task prompt is
    /// reduced to the first readable task line, matching a clamped web goal.
    static func display(_ raw: String?, fallback: String = "") -> String {
        let text = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return fallback }
        guard looksLikeRawPrompt(text) else { return text }
        if let line = readableLine(from: text) {
            return shorten(line)
        }
        return shorten(text.replacingOccurrences(of: "\n", with: " "))
    }

    /// Focused-session banner label: case key plus a short title when both exist.
    static func banner(goal: String?, caseKey: String?, fallback: String) -> String {
        let title = display(goal, fallback: "")
        let key = (caseKey ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !key.isEmpty && !title.isEmpty {
            return "\(key) · \(shorten(title, max: 48))"
        }
        if !title.isEmpty { return shorten(title, max: 56) }
        if !key.isEmpty { return key }
        return fallback
    }

    static func looksLikeRawPrompt(_ text: String) -> Bool {
        text.contains("## Task") || text.contains("\n") || text.hasPrefix("#")
    }

    private static func readableLine(from text: String) -> String? {
        var collected: [String] = []
        for raw in text.split(separator: "\n", omittingEmptySubsequences: false) {
            let line = raw.trimmingCharacters(in: .whitespaces)
            if line.isEmpty {
                if !collected.isEmpty { break }
                continue
            }
            if line.hasPrefix("#") {
                if !collected.isEmpty { break }
                continue
            }
            let lower = line.lowercased()
            if lower.hasPrefix("url:") || lower.hasPrefix("state:") || lower.hasPrefix("status:") {
                if !collected.isEmpty { break }
                continue
            }
            if line.hasPrefix("http://") || line.hasPrefix("https://") {
                if !collected.isEmpty { break }
                continue
            }
            collected.append(line)
        }
        let joined = collected.joined(separator: " ")
        return joined.isEmpty ? nil : joined
    }

    private static func shorten(_ text: String, max: Int = 100) -> String {
        let summary = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        if summary.count <= max { return summary }
        let idx = summary.index(summary.startIndex, offsetBy: max - 1)
        let cut = summary[..<idx]
        if let space = cut.lastIndex(of: " "), cut.distance(from: cut.startIndex, to: space) >= max / 3 {
            return String(cut[..<space]) + "…"
        }
        return String(cut) + "…"
    }
}

struct SessionList: Decodable {
    var sessions: [SessionRow]
    var total: Int?
    var unfilteredTotal: Int?
}

struct SessionSpend: Decodable, Hashable {
    var turns: Int?
    var tokens: Int?
    var dollars: Double?
    var hasCost: Bool?
    var partial: Bool?
    var unpriced: Int?

    var strip: String {
        let billed = turns ?? 0
        guard billed > 0 else { return "" }
        let tokenText = "\(tokens ?? 0) tokens"
        let cost: String
        if hasCost == true {
            let amount = String(format: "$%.2f", dollars ?? 0)
            cost = partial == true ? "≥ \(amount)" : amount
        } else {
            cost = "—"
        }
        let turnsText = billed == 1 ? "1 billed turn" : "\(billed) billed turns"
        return "\(tokenText) · \(cost) · \(turnsText)"
    }
}

struct BoundSession: Decodable, Hashable, Identifiable {
    var sessionId: String
    var goal: String?
    var label: String?
    var ownerId: String?
    var ownerName: String? = nil
    var sessionKind: String?
    var busy: Bool? = nil
    var queueLen: Int? = nil
    var id: String { sessionId }

    var displayOwner: String? {
        let name = (ownerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        let id = (ownerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? nil : id
    }

    var kindBadge: String? {
        switch sessionKind {
        case "pr_review": return "review"
        case "imported_pr": return "imported"
        default: return nil
        }
    }

    var reuseLabel: String {
        let goal = (goal ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        var text = goal.isEmpty ? sessionId : "\(label ?? sessionId) — \(goal)"
        if busy == true { text += " · busy" }
        return text
    }
}

struct SessionDetail: Decodable, Hashable {
    var sessionId: String
    var project: String?
    var goal: String?
    var mode: String?
    var label: String?
    var ownerId: String?
    var ownerName: String?
    var running: Bool?
    var queueLen: Int?
    var activity: String?
    var prs: [TrackedPR]?
    var url: String?
    var discordUrl: String?
    var turns: [Turn]?
    var caseKey: String?
    var phase: String?
    var casePhase: String?
    var closed: Bool?
    /// False when only history remains. Missing means the session is stored.
    var stored: Bool?
    var watcherIds: [String]?
    var watching: Bool?
    var coOwnerIds: [String]?
    var openQuestions: [OpenQuestion]?
    var openQuestionCount: Int?
    var elapsed: String?
    var phases: PhaseText?
    var startedAt: String?
    var files: [SessionFile]?
    var runFiles: [SessionFile]?
    var artifacts: [SessionFile]?
    var queue: [QueueItem]?
    var spend: SessionSpend?
    var agent: String?
    var model: String?
    var lastVerify: LastVerify?
    var canVerify: Bool?
    var verifying: Bool?
    var verifyRunId: String?
    /// Why work without a pull request was not pushed to the main branch.
    var shipBlocked: String?
    var completion: SessionCompletion?
    var turnCount: Int?
    var origin: String?
    var hasWorktree: Bool?
    var worktreeCleaned: Bool?
    var labelManual: Bool?
    var issues: [BoundIssue]?
    /// Auto has still to choose the model.
    var autoPending: Bool?
    var autoReason: String?
    /// Other sessions that change the same files, the ones that conflict first.
    var overlaps: [SessionOverlap]?
    /// What started it, when nobody did.
    var schedule: SessionSchedule?
    var notice: String?

    /// Files that both changed and that merge cleanly need nobody's attention.
    var overlapWarnings: [SessionOverlap] {
        (overlaps ?? []).filter { $0.state != "clean" }
    }

    var overlapWarning: String? {
        let warn = overlapWarnings
        guard !warn.isEmpty else { return nil }
        let conflicts = warn.filter { $0.state == "conflict" }.count
        var text = "\(warn.count) other session\(warn.count == 1 ? "" : "s") \(warn.count == 1 ? "changes" : "change") the same files as this one"
        if conflicts > 0 {
            if conflicts == warn.count {
                text += conflicts == 1 ? ", and it conflicts" : ", and they conflict"
            } else if conflicts == 1 {
                text += ", and 1 of them conflicts"
            } else {
                text += ", and \(conflicts) of them conflict"
            }
        }
        return text + "."
    }

    var isClosedCase: Bool {
        if closed == true { return true }
        let value = (phase ?? casePhase ?? "").lowercased()
        return value == "closed"
    }

    /// Web hides continue, watch, claim, label, goal, Cancel, and Abandon when `stored === false`.
    var isStored: Bool { stored != false }

    /// The session GET holds only the newest turns. This is how many came before them.
    var earlierTurnCount: Int { max(0, (turns?.first?.n ?? 1) - 1) }

    /// `all` is the full history, read once. Turns the session GET holds win.
    func turns(withEarlier all: [Turn]) -> [Turn] {
        all.filter { ($0.n ?? 0) <= earlierTurnCount } + (turns ?? [])
    }

    /// Files of the session and of the run in progress. The files of a turn are
    /// listed with that turn in the transcript.
    var listedFiles: [SessionListedFile] {
        var out: [SessionListedFile] = []
        for file in artifacts ?? files ?? [] {
            out.append(SessionListedFile(file: file, source: .artifact))
        }
        for file in runFiles ?? [] {
            out.append(SessionListedFile(file: file, source: .run))
        }
        return out
    }
}

struct SessionListedFile: Hashable, Identifiable {
    enum Source: Hashable {
        case artifact
        case run
    }

    var file: SessionFile
    var source: Source
    var id: String {
        switch source {
        case .artifact: return "artifact-\(file.name)"
        case .run: return "run-\(file.name)"
        }
    }

    var label: String {
        switch source {
        case .artifact: return file.summary
        case .run: return "Run · \(file.summary)"
        }
    }

    func downloadPath(sessionId: String) -> String {
        switch source {
        case .artifact:
            return UserAPI.path("sessions", sessionId, "artifacts", file.name)
        case .run:
            return UserAPI.path("sessions", sessionId, "run", "files", file.name)
        }
    }
}

struct TrackedPR: Decodable, Hashable, Identifiable {
    var number: Int?
    var url: String?
    var state: String?
    var owner: String?
    var repo: String?
    var failing: Bool?
    var isDraft: Bool?
    var title: String?
    var id: String { "\(owner ?? "")/\(repo ?? "")#\(number ?? 0)" }
}

struct BoundIssue: Decodable, Hashable, Identifiable {
    var displayRef: String?
    var keyword: String?
    var url: String?
    var owner: String?
    var repo: String?
    var number: Int?
    var provider: String?
    var title: String?
    var identifier: String?
    var customId: String?
    var clickUpId: String?
    var id: String { displayRef ?? url ?? "\(owner ?? "")/\(repo ?? "")#\(number ?? 0)" }

    var label: String {
        "\(displayRef ?? title ?? "issue") (\(keyword ?? "Refs"))"
    }
}

enum BoundIssueOpen {
    enum Target: Equatable {
        case issue(number: Int, owner: String, repo: String)
        case linear(String)
        case clickup(String)
        case external(String)
        case none
    }

    /// Same order as web `trackedIssueHref`, then the provider URL.
    static func target(project: String?, issue: BoundIssue) -> Target {
        let project = (project ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !project.isEmpty {
            switch (issue.provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
            case "clickup":
                if let ref = clickUpRef(issue) { return .clickup(ref) }
            case "linear":
                if let id = linearRef(issue) { return .linear(id) }
            default:
                if let number = issue.number, number > 0 {
                    return .issue(number: number, owner: issue.owner ?? "", repo: issue.repo ?? "")
                }
            }
        }
        if let url = issue.url?.trimmingCharacters(in: .whitespacesAndNewlines), !url.isEmpty {
            return .external(url)
        }
        return .none
    }

    private static func clickUpRef(_ issue: BoundIssue) -> String? {
        for value in [issue.customId, issue.clickUpId, issue.displayRef] {
            let trimmed = (value ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty, !trimmed.contains("://") { return trimmed }
        }
        return nil
    }

    private static func linearRef(_ issue: BoundIssue) -> String? {
        for value in [issue.identifier, issue.displayRef] {
            let trimmed = (value ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty, !trimmed.contains("://") { return trimmed }
        }
        return nil
    }
}

enum WorktreeDiff {
    /// Web disables Worktree diff when the worktree is gone.
    static func enabled(hasWorktree: Bool?) -> Bool {
        hasWorktree != false
    }
}

enum QueuePosition {
    static func label(_ position: Int?) -> String? {
        guard let position else { return nil }
        return "#\(position)"
    }
}

struct SessionCompletion: Decodable, Hashable {
    var status: String?
    var fileCount: Int?
    var insertions: Int?
    var deletions: Int?
    var uncommitted: Bool?
    var risky: [String]?
    var projectFiles: [String]?
    var projectFilesShared: Bool?
}

struct SessionOverlap: Decodable, Hashable, Identifiable {
    var sessionId: String
    var goal: String?
    var ownerId: String?
    var ownerName: String?
    var running: Bool?
    /// unknown is for changes that are not committed yet.
    var state: String?
    var files: [String]?
    var fileCount: Int?
    var pr: SessionOverlapPR?
    var id: String { sessionId }

    var stateLabel: String {
        switch state {
        case "conflict": "Conflicts"
        case "clean": "Merges cleanly"
        default: "Not committed yet"
        }
    }

    var filesLine: String {
        let names = files ?? []
        let shown = names.prefix(5).joined(separator: ", ")
        let extra = (fileCount ?? names.count) - min(5, names.count)
        if extra > 0 { return shown + " and \(extra) more" }
        return shown
    }
}

struct SessionOverlapPR: Decodable, Hashable {
    var owner: String?
    var repo: String?
    var number: Int?
}

struct SessionSchedule: Decodable, Hashable {
    var id: String
    var name: String
}

struct LastVerify: Decodable, Hashable {
    var name: String?
    var ok: Bool?
    var exitCode: Int?
    var at: String?
    var summary: String?
    var logTail: String?
    var runId: String?
}

struct Turn: Decodable, Hashable, Identifiable {
    var n: Int?
    var at: String?
    var user: String?
    var prompt: String?
    var response: String?
    var status: String?
    var error: String?
    var elapsed: String?
    var exitCode: Int?
    var sessionId: String?
    var files: [SessionFile]?
    var artifacts: [SessionFile]?
    var id: String { n.map(String.init) ?? "\(at ?? "")-\(user ?? "")-\(prompt?.prefix(24) ?? "")" }
}

struct SessionFile: Decodable, Hashable, Identifiable {
    var name: String
    var kind: String?
    var contentType: String?
    var size: Int?
    var id: String { name }

    var summary: String {
        var parts: [String] = [name]
        if let contentType, !contentType.isEmpty { parts.append(contentType) }
        if let size { parts.append("\(size) B") }
        return parts.joined(separator: " · ")
    }
}

struct OpenQuestion: Decodable, Hashable, Identifiable {
    var id: String
    var text: String?
    var status: String?
    var answer: String?
    var options: [String]?
}

/// Backend session GET and status send `phases` as a string. Older fixtures may still send an array.
struct PhaseText: Decodable, Hashable {
    var text: String

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let value = try? c.decode(String.self) {
            text = value
            return
        }
        if let values = try? c.decode([String].self) {
            text = values.joined(separator: ", ")
            return
        }
        text = ""
    }
}

struct SessionStatus: Decodable, Hashable {
    var sessionId: String
    var running: Bool
    var queueLen: Int
    var activity: String?
    var idle: Bool?
    var elapsed: String?
    var phases: PhaseText?
    var startedAt: String?
    var label: String?
    var goal: String?
    var caseKey: String?
    var casePhase: String?
    var openQuestionCount: Int?
    var project: String?

    var isIdle: Bool {
        if let idle { return idle }
        return SessionIdle.isIdle(running: running, queueLen: queueLen)
    }
}

struct StartResult: Decodable {
    var sessionId: String
    var status: String?
    var queuePos: Int?
    var created: Bool?
    var url: String?
    var discordUrl: String?
}

struct InboxList: Decodable {
    var items: [InboxItem]
}

struct InboxItem: Decodable, Hashable, Identifiable {
    var seq: Int64
    var at: String?
    var kind: String
    var subject: String?
    var body: String?
    var url: String?
    var unitId: String?
    var project: String?
    var unread: Bool?
    var id: Int64 { seq }

    /// Kind shown on the inbox row. The host stores every finished run as
    /// `run.done`; cancelled and failed runs are distinguished only by subject.
    var displayKind: String {
        InboxKind.display(kind: kind, subject: subject)
    }
}

enum InboxKind {
    static func display(kind: String, subject: String?) -> String {
        let title = (subject ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if title.hasPrefix("Run cancelled") { return "run.cancelled" }
        if title.hasPrefix("Run failed") { return "run.failed" }
        if title.hasPrefix("Run done") { return "run.done" }
        return kind
    }
}

struct TodayBoard: Decodable {
    var project: String?
    var waiting: [TodayItem]?
    var sessions: [SessionRow]?
    var waitingMatched: Int?
    var waitingShown: Int?
    var ready: [ShipRow]?
    var readyMatched: Int?
    var oldPrs: Int?
    var conflicts: [ShipRow]?
    var conflictsMatched: Int?
    var sessionMatched: Int?
    var sessionShown: Int?
}

struct TodayItem: Decodable, Hashable, Identifiable {
    var kind: String?
    var sessionId: String?
    var project: String?
    var title: String?
    var caseKey: String?
    var url: String?
    var reasons: [String]?
    var updatedAt: String?
    var decisionText: String?
    var prNumber: Int?
    var prUrl: String?
    var id: String { "\(kind ?? "")-\(sessionId ?? "")-\(title ?? "")-\(prNumber ?? 0)" }

    var displayTitle: String {
        SessionTitle.display(title, fallback: caseKey ?? sessionId ?? "Item")
    }
}

struct SearchResponse: Decodable {
    var query: String?
    var redirect: SearchRedirect?
    var groups: [SearchGroup]?
    var shown: Int?
    var total: Int?
    var kindCap: Int?
    var commitScan: Int?
    var commitsSearched: Bool?
    var commitRepo: String?
    var commitRef: String?
    var commitNote: String?

    var boundsNote: String {
        var parts: [String] = []
        if let kindCap {
            parts.append("Each kind returns at most \(kindCap) matches, newest first.")
        }
        if commitsSearched == true {
            var commit = "Commits: the newest \(commitScan ?? 0)"
            if let commitRef, !commitRef.isEmpty { commit += " on \(commitRef)" }
            if let commitRepo, !commitRepo.isEmpty { commit += " in \(commitRepo)" }
            parts.append(commit + ".")
        } else if let commitNote, !commitNote.isEmpty {
            parts.append("Commits: not searched — \(commitNote)")
        }
        return parts.joined(separator: " ")
    }
}

struct SearchRedirect: Decodable {
    var sessionId: String?
    var project: String?
    var caseKey: String?
}

struct SearchGroup: Decodable, Hashable, Identifiable {
    var kind: String?
    var label: String?
    var hits: [SearchHit]?
    var total: Int?
    var capped: Bool?
    var id: String { kind ?? label ?? UUID().uuidString }
}

struct SearchHit: Decodable, Hashable, Identifiable {
    var kind: String?
    var title: String?
    var detail: String?
    var mono: String?
    var project: String?
    var badge: String?
    var href: String?
    var id: String { "\(kind ?? "")-\(title ?? "")-\(href ?? "")" }

    var displayTitle: String {
        SessionTitle.display(title, fallback: "Hit")
    }
}

struct CaseList: Decodable {
    var cases: [CaseRow]
    var shown: Int?
    var openTotal: Int?
    var total: Int?
    var intake: Int?
    var investigate: Int?
    var answered: Int?
    var fixing: Int?
    var shipping: Int?
    var closed: Int?
    var mine: Int?
    var unassigned: Int?
    var breached: Int?
}

struct CaseRow: Decodable, Hashable, Identifiable {
    var sessionId: String
    var project: String?
    var caseKey: String?
    var phase: String?
    var severity: String?
    var title: String?
    var customerRef: String?
    var ownerName: String?
    var engineerName: String?
    var reporterName: String?
    var origin: String?
    var discordUrl: String?
    var updatedAt: String?
    var needsEngineer: Bool?
    var slaBreached: Bool?
    var slaHeld: Bool?
    var slaBadge: String?
    var slaDetail: String?
    var prNumber: Int?
    var prState: String?
    var prChecksFailing: Bool?
    var running: Bool?
    var queue: Int?
    var customerUpdate: String?
    var dossierSummary: String?
    var resolution: String?
    var id: String { sessionId }
}

struct CaseDetail: Decodable, Hashable {
    var sessionId: String
    var project: String?
    var caseKey: String?
    var phase: String?
    var severity: String?
    var customerTitle: String?
    var customerRef: String?
    var customerUpdate: String?
    var resolution: String?
    var reporterId: String?
    var reporterName: String?
    var engineerName: String?
    var ownerId: String?
    var coOwnerIds: [String]?
    var closed: Bool?
    var goal: String?
    var related: [RelatedCase]?
    var sla: CaseSLA?
    var resolutionNote: String?
    var dossier: CaseDossier?
    var intakeSource: String?

    var isClosed: Bool {
        ClosedCaseGate.isClosed(closed: closed, phase: phase)
    }

    var isShipPhase: Bool {
        let value = (phase ?? "").lowercased()
        return value == "fixing" || value == "shipping"
    }

    var displayReporter: String? {
        let name = (reporterName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        let id = (reporterId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? nil : id
    }
}

struct RelatedCase: Decodable, Hashable, Identifiable {
    var caseKey: String?
    var sessionId: String?
    var title: String?
    var phase: String?
    var inbound: Bool?
    var id: String { caseKey ?? sessionId ?? UUID().uuidString }

    var displayLine: String {
        var parts: [String] = []
        if let caseKey, !caseKey.isEmpty { parts.append(caseKey) }
        if inbound == true { parts.append("references this") }
        if let phase, !phase.isEmpty { parts.append(phase) }
        if let title, !title.isEmpty { parts.append(title) }
        return parts.joined(separator: " · ")
    }
}

struct CaseSLA: Decodable, Hashable {
    var active: Bool?
    var breached: Bool?
    var held: Bool?
    var badge: String?
    var detail: String?
}

struct CaseDossier: Decodable, Hashable {
    var summary: String?
    var reproSteps: [String]?
    var environment: String?
    var evidence: [String]?
    var hypotheses: [String]?
    var knownBugHits: [String]?
    var nextActions: [String]?
    var updatedAt: String?
}

struct IssueList: Decodable {
    var issues: [IssueRow]
    var owner: String?
    var repo: String?
}

struct IssueRow: Decodable, Hashable, Identifiable {
    var number: Int
    var title: String?
    var state: String?
    var author: String?
    var workState: String?
    var url: String?
    var body: String?
    var labels: [String]?
    var comments: [CommentRow]?
    var sessions: [BoundSession]?
    var fixHits: [BoundSession]?
    var tasklist: [TasklistItem]?
    var tasklistDone: Int?
    var tasklistTotal: Int?
    var plan: Bool?
    var linkedPRs: [IssueLinkedPR]?
    var truncated: Bool?
    var createdAt: String?
    var updatedAt: String?
    var id: Int { number }

    var breakdownHeading: String {
        let total = tasklistTotal ?? tasklist?.count ?? 0
        let done = tasklistDone ?? (tasklist ?? []).filter { $0.checked == true }.count
        return "Breakdown \(done)/\(total)"
    }
}

struct IssueLinkedPR: Decodable, Hashable, Identifiable {
    var number: Int
    var url: String?
    var title: String?
    var state: String?
    var isDraft: Bool?
    var owner: String?
    var repo: String?
    var id: String { "\(owner ?? "")/\(repo ?? "")#\(number)" }
}

struct TasklistItem: Decodable, Hashable, Identifiable {
    var text: String?
    var checked: Bool?
    var rawLine: String?
    var sessionUrl: String?
    var threadId: String?
    var id: String { rawLine ?? text ?? "" }

    var sessionId: String? {
        if let threadId, !threadId.isEmpty { return threadId }
        guard let sessionUrl, !sessionUrl.isEmpty else { return nil }
        if case .session(let id) = DeepLink.parse(sessionUrl) { return id }
        return nil
    }
}

struct CommentRow: Decodable, Hashable, Identifiable {
    var author: String?
    var body: String?
    var url: String?
    var createdAt: String?
    var id: String { "\(author ?? "")-\(createdAt ?? "")-\(body?.prefix(20) ?? "")" }
}

struct LinearList: Decodable {
    var issues: [LinearIssue]
    var team: String?
}

struct LinearIssue: Decodable, Hashable, Identifiable {
    var identifier: String
    var title: String?
    var state: String?
    var url: String?
    var description: String?
    var teamKey: String?
    var workState: String?
    var sessions: [BoundSession]?
    var fixHits: [BoundSession]?
    var id: String { identifier }
}

struct ClickUpList: Decodable {
    var tasks: [ClickUpTask]?
    var issues: [ClickUpTask]?
    var listId: String?
    var items: [ClickUpTask] { tasks ?? issues ?? [] }
}

struct ClickUpTask: Decodable, Hashable, Identifiable {
    var id: String
    var title: String?
    var name: String?
    var status: String?
    var url: String?
    var description: String?
    var customId: String?
    var workState: String?
    var sessions: [BoundSession]?
    var fixHits: [BoundSession]?
    var displayTitle: String { title ?? name ?? id }
    var displayId: String {
        if let customId, !customId.isEmpty { return customId }
        return id
    }
}

struct ErrorList: Decodable {
    var errors: [ErrorRow]?
    var groups: [ErrorRow]?
    var nextCursor: String?
    var src: String?
    var sources: [ErrorSource]?
    var items: [ErrorRow] { errors ?? groups ?? [] }
}

struct ErrorEvent: Decodable, Hashable, Identifiable {
    var timestamp: String?
    var message: String?
    var culprit: String?
    var extra: String?
    var id: String { "\(timestamp ?? "")|\(culprit ?? "")|\(extra ?? "")|\(message ?? "")" }
}

struct ErrorRow: Decodable, Hashable, Identifiable {
    var errorId: String
    var title: String?
    var name: String?
    var src: String?
    var provider: String?
    var location: String?
    var resource: String?
    var count: Int?
    var status: String?
    var url: String?
    var culprit: String?
    var lastSeen: String?
    var sample: String?
    var recent: [ErrorEvent]?
    var sessions: [BoundSession]?
    var watch: ErrorFound?
    var id: String { "\(errorId)|\(location ?? "")|\(resource ?? name ?? "")" }
    var displayTitle: String { title ?? name ?? errorId }
    var locatorName: String { resource ?? name ?? "" }
    var isResolved: Bool { (status ?? "").lowercased() == "resolved" }

    enum CodingKeys: String, CodingKey {
        case errorId = "id"
        case title, name, src, provider, location, resource, count, status, url, culprit, lastSeen, sample, recent, sessions, watch
    }
}

/// What the error watch knows about an error it found.
struct ErrorFound: Decodable, Hashable {
    var foundAt: String?
    var sessionId: String?
    var note: String?
    var cause: String?
    var running: Bool?
    var deploy: Deploy?

    struct Deploy: Decodable, Hashable {
        var env: String?
        var shortSha: String?
        var prs: [PR]?
    }

    struct PR: Decodable, Hashable {
        var owner: String
        var repo: String
        var number: Int
    }

    var text: String {
        if let cause, !cause.isEmpty { return cause }
        if running == true { return "An investigation is running" }
        if let note, !note.isEmpty { return "Not known: \(note)" }
        return "Not looked at yet"
    }
}

struct ShipBoard: Decodable {
    var rows: [ShipRow]
    var open: Int?
    var draft: Int?
    var checksFailing: Int?
    var changesRequested: Int?
    var approved: Int?
    var merged: Int?
    var closed: Int?
    var total: Int?
    var ready: Int?
    var old: Int?
}

struct ShipRow: Decodable, Hashable, Identifiable {
    var sessionId: String?
    var project: String?
    var number: Int?
    var title: String?
    var state: String?
    var checks: String?
    var review: String?
    var ghOwner: String?
    var ghRepo: String?
    var checksFailing: Bool?
    var isDraft: Bool?
    var ownerId: String?
    var ownerName: String?
    var goal: String?
    var createdAt: String?
    var mergeState: String?
    var teamRollup: String?
    var fromCase: Bool?
    var imported: Bool?
    var sessionCount: Int?
    var running: Bool?
    var label: String?
    var queue: Int?
    var teamReviewSummary: String?
    var caseTitle: String?
    var casePhase: String?
    var labelManual: Bool?
    var ready: Bool?
    var old: Bool?
    var mergeJob: MergeJob?
    var quickReview: QuickReviewBrief?
    var id: String { "\(ghOwner ?? "")/\(ghRepo ?? "")#\(number ?? 0)-\(sessionId ?? "")" }

    var displayOwner: String? {
        let name = (ownerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        let id = (ownerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? nil : id
    }

    var displayTitle: String {
        let titled = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !titled.isEmpty { return titled }
        let goalText = (goal ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !goalText.isEmpty { return goalText }
        let owner = (ghOwner ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let repo = (ghRepo ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !owner.isEmpty, !repo.isEmpty, let number {
            return "\(owner)/\(repo)#\(number)"
        }
        if let number { return "#\(number)" }
        return "PR"
    }
}

struct ScheduleList: Decodable {
    var schedules: [Schedule]
    var canCreate: Bool?
}

/// A task that a project runs at set times.
struct Schedule: Decodable, Hashable, Identifiable {
    struct Run: Decodable, Hashable {
        var at: String?
        var sessionId: String?
        var running: Bool?
        var label: String?
        var by: String?
        var skipped: String?
        var error: String?
    }

    var id: String
    var name: String
    var prompt: String?
    var mode: String?
    var model: String?
    var every: String?
    var time: String?
    var days: [Int]?
    var day: Int?
    /// When it runs, in words.
    var when: String?
    var timezone: String?
    var limitUsd: Double?
    var spentUsd: Double?
    var ownerId: String?
    var ownerName: String?
    var canManage: Bool?
    var paused: Bool?
    /// Why the server paused it.
    var stopped: String?
    var nextAt: String?
    var runs: [Run]?

    var whenText: String { (when ?? "").prefix(1).uppercased() + (when ?? "").dropFirst() }

    var stateText: String {
        if stopped?.isEmpty == false { return "stopped" }
        if paused == true { return "paused" }
        return (runs ?? []).contains { $0.running == true } ? "running" : "on"
    }
}

/// A small model's first look at a pull request.
struct QuickReview: Decodable, Hashable {
    struct Finding: Decodable, Hashable {
        var severity: String?
        var file: String?
        var line: Int?
        var title: String?
        var detail: String?
    }

    var running: Bool?
    var canRun: Bool?
    var error: String?
    var headSha: String?
    /// It is about a commit before the one shown.
    var old: Bool?
    var at: String?
    var model: String?
    var summary: String?
    var check: [String]?
    var findings: [Finding]?
    var deep: Bool?
    var deepReason: String?
    /// The session that was asked to fix the findings.
    var fixSession: String?
    var sensitive: [String]?
    var files: Int?
    var unread: [String]?
}

/// The same on a list, where only the number of findings is sent.
struct QuickReviewBrief: Decodable, Hashable {
    var running: Bool?
    var summary: String?
    var findings: Int?
    var high: Int?
    var deep: Bool?

    var label: String {
        if running == true { return "quick review running" }
        let count = findings ?? 0
        return count == 0 ? "no findings" : "\(count) finding\(count == 1 ? "" : "s")"
    }
}

struct PRDetail: Decodable, Hashable {
    var quickReview: QuickReview?
    var serverChecks: PRServerChecks?
    var project: String?
    var owner: String?
    var repo: String?
    var number: Int?
    var title: String?
    var state: String?
    var isDraft: Bool?
    var url: String?
    var body: String?
    var author: String?
    var headSha: String?
    var headRef: String?
    var baseRef: String?
    var reviewDecision: String?
    var checks: String?
    var mergeable: String?
    var mergeStateStatus: String?
    var githubUrl: String?
    var additions: Int?
    var deletions: Int?
    var changedFiles: Int?
    var commentsOmitted: Int?
    var truncated: Bool?
    var comments: [CommentRow]?
    var teamRollup: String?
    var teamReviews: [TeamReview]?
    var pendingReviewRequests: [ReviewRequest]?
    var mergeJob: MergeJob?
    var mergeMethod: String?
    var reviewers: [Reviewer]?
    var sessions: [BoundSession]?
    var fixHits: [BoundSession]?
}

/// A person who may be asked for a team review.
struct Reviewer: Decodable, Hashable, Identifiable {
    var id: String
    var name: String?
    var label: String { name?.isEmpty == false ? name ?? id : id }
}

struct TeamReview: Decodable, Hashable, Identifiable {
    var id: String
    var verdict: String?
    var body: String?
    var reviewerId: String?
    var reviewerName: String?
    var at: String?
    var headSha: String?
    var ghCommentUrl: String?

    var displayReviewer: String {
        let name = (reviewerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        return (reviewerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func freshness(currentHead: String?) -> String {
        let reviewHead = (headSha ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let now = (currentHead ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !reviewHead.isEmpty, !now.isEmpty, reviewHead.caseInsensitiveCompare(now) == .orderedSame {
            return "fresh"
        }
        if (verdict ?? "") == "changes_requested" {
            return "blocking"
        }
        return "stale"
    }

    var headShort: String {
        let sha = headSha ?? ""
        return sha.count > 7 ? String(sha.prefix(7)) : sha
    }
}

struct ReviewRequest: Decodable, Hashable, Identifiable {
    var id: String
    var reviewerId: String?
    var reviewerName: String?
    var requesterId: String?
    var requesterName: String?
    var note: String?

    var reviewerLabel: String {
        let name = (reviewerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        let id = (reviewerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? self.id : id
    }

    var fromLabel: String {
        let name = (requesterName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        return (requesterId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

struct MergeJob: Decodable, Hashable {
    var status: String?
    var phase: String?
    var error: String?
    var fixThreadId: String?
    /// Merges that go before this one in the queue.
    var ahead: Int?
}

struct ReviewList: Decodable {
    var reviews: [ReviewRow]?
    var items: [ReviewRow]?
    var pending: Int?
    var rows: [ReviewRow] { reviews ?? items ?? [] }
}

struct ReviewRow: Decodable, Hashable, Identifiable {
    var id: String
    var owner: String?
    var repo: String?
    var number: Int?
    var project: String?
    var status: String?
    var note: String?
    var stale: Bool?
    var requesterId: String?
    var requesterName: String?
    var createdAt: String?
    var headSha: String?
    var headNow: String?
    var state: String?
}

struct DiffIndex: Decodable {
    var files: [DiffFile]
    var totalAdds: Int?
    var totalDels: Int?
    var truncated: Bool?
    var base: String?
}

struct DiffFile: Decodable, Hashable, Identifiable {
    var path: String
    var oldPath: String?
    var status: String?
    var adds: Int?
    var dels: Int?
    var binary: Bool?
    var generated: Bool?
    var id: String { path }
    var changed: Int { (adds ?? 0) + (dels ?? 0) }
    var gated: Bool {
        if generated == true { return true }
        if binary == true { return true }
        if status == "deleted" || status == "D" { return true }
        if changed > 500 { return true }
        let lower = path.lowercased()
        return lower.hasSuffix(".lock") || lower.contains("generated") || lower.hasSuffix(".min.js")
    }
}

struct DiffFileBody: Decodable {
    var path: String?
    var truncated: Bool?
    var hunks: [DiffHunk]?
    var error: String?
}

struct DiffHunk: Decodable, Hashable {
    var header: String?
    var lines: [DiffLine]?

    enum CodingKeys: String, CodingKey {
        case header = "Header"
        case lines = "Lines"
        case headerCamel = "header"
        case linesCamel = "lines"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        header = try c.decodeIfPresent(String.self, forKey: .header)
            ?? c.decodeIfPresent(String.self, forKey: .headerCamel)
        lines = try c.decodeIfPresent([DiffLine].self, forKey: .lines)
            ?? c.decodeIfPresent([DiffLine].self, forKey: .linesCamel)
    }
}

struct DiffLine: Decodable, Hashable {
    var old: Int?
    var new: Int?
    var kind: String?
    var text: String?

    enum CodingKeys: String, CodingKey {
        case old = "Old"
        case new = "New"
        case kind = "Kind"
        case text = "Text"
        case oldCamel = "old"
        case newCamel = "new"
        case kindCamel = "kind"
        case textCamel = "text"
    }

    init(from decoder: Decoder) throws {
        // Live PR diffs send each hunk line as a unified-diff string
        // (`" keep"`, `"-old"`, `"+new"`). Session and commit diffs still
        // send objects with kind/text, including PascalCase keys.
        // Ask for a keyed container first: a JSONDecoder may refuse a
        // second container type after singleValueContainer() has been used.
        if let c = try? decoder.container(keyedBy: CodingKeys.self) {
            old = try c.decodeIfPresent(Int.self, forKey: .old) ?? c.decodeIfPresent(Int.self, forKey: .oldCamel)
            new = try c.decodeIfPresent(Int.self, forKey: .new) ?? c.decodeIfPresent(Int.self, forKey: .newCamel)
            kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? c.decodeIfPresent(String.self, forKey: .kindCamel)
            text = try c.decodeIfPresent(String.self, forKey: .text) ?? c.decodeIfPresent(String.self, forKey: .textCamel)
            return
        }
        let raw = try decoder.singleValueContainer().decode(String.self)
        text = raw
        kind = Self.kind(fromUnifiedLine: raw)
    }

    static func kind(fromUnifiedLine raw: String) -> String {
        if raw.hasPrefix("+") { return "add" }
        if raw.hasPrefix("-") { return "del" }
        if raw.hasPrefix("\\") { return "meta" }
        return "ctx"
    }
}

struct CommitList: Decodable {
    var commits: [CommitRow]
    var hasNext: Bool?
    var ref: String?
    var page: Int?
    var refs: [String]?
    var openCherryPickJob: CherryPickJobRef?
    var cherryPickTargets: [String]?
}

struct CherryPickJobRef: Decodable, Hashable {
    var id: String
    var target: String?
}

struct CommitRow: Decodable, Hashable, Identifiable {
    var sha: String
    var shortSha: String?
    var subject: String?
    var authorName: String?
    var authorEmail: String?
    var authorDate: String?
    var body: String?
    var files: [DiffFile]?
    var totalAdds: Int?
    var totalDels: Int?
    var revertTargets: [RevertTarget]?
    var cherryPickTargets: [String]?
    var id: String { sha }
}

struct RevertTarget: Decodable, Hashable, Identifiable {
    var branch: String
    var pullRequest: Bool?
    var id: String { branch }

    var label: String {
        let mode = pullRequest == true ? "opens a pull request" : "pushes directly"
        return "\(branch) (\(mode))"
    }
}

struct CommitRevertResult: Decodable {
    var ok: Bool?
    var project: String?
    var status: String?
    var target: String?
    var sha: String?
    var from: String?
    var to: String?
    var branch: String?
    var number: Int?
    var url: String?
    var pullRequest: String?
}

struct CodeList: Decodable {
    var entries: [CodeEntry]?
    var files: [CodeEntry]?
    var items: [CodeEntry] { entries ?? files ?? [] }
    var owner: String?
    var repo: String?
    var ref: String?
    var commit: String?
    var branches: [String]?
    var tags: [CodeTag]?
    var commits: [CodeCommitChoice]?
    var total: Int?
    var clipped: Bool?
    var query: String?
    var matches: [CodeMatch]?
    var queryShown: Int?
    var queryTotal: Int?
    var queryClipped: Bool?
    var queryNote: String?
}

struct CodeMatch: Decodable, Hashable, Identifiable {
    var name: String?
    var path: String?
    var id: String { path ?? name ?? UUID().uuidString }
}

struct CodeTag: Decodable, Hashable, Identifiable {
    var ref: String
    var label: String?
    var id: String { ref }
}

struct CodeCommitChoice: Decodable, Hashable, Identifiable {
    var sha: String
    var short: String?
    var subject: String?
    var id: String { sha }
}

struct CodeEntry: Decodable, Hashable, Identifiable {
    var name: String?
    var path: String?
    var kind: String?
    var size: Int?
    var meta: String?
    var id: String { path ?? name ?? UUID().uuidString }
}

struct CodeRead: Decodable {
    var path: String?
    var content: String?
    var tooMany: Bool?
    var tooBig: Bool?
    var binary: Bool?
    var linkText: String?
    var mode: String?
    var size: Int?
    var commit: String?
    var blob: String?
    var symlink: Bool?
    var submodule: Bool?
    var lfs: Bool?
    var empty: Bool?
    var missingObject: Bool?
    /// One row per line of [class, text] pairs, as the web colors the file.
    var tokens: [[[String]]]?

    var blobShort: String {
        let oid = blob ?? ""
        return oid.count > 7 ? String(oid.prefix(7)) : oid
    }
}

struct FileDownload: Decodable {
    var name: String?
    var contentType: String?
    var encoding: String?
    var content: String?
    var size: Int?
    var previewKind: String?
}

struct CodeRaw: Decodable {
    var path: String?
    var content: String?
    var encoding: String?
    var contentType: String?
    var binary: Bool?
    var symlink: Bool?
    var size: Int?
}

enum UserAPILimit {
    /// `userAPIJSONLimit` on ordinary JSON writes.
    static let requestBytes = 1 << 20
    /// `maxFileUploadBytes` after the upload body is decoded.
    static let decodedUploadBytes = 50 << 20
    /// `userAPIUploadLimit`: 50 MiB plus base64 expansion and JSON framing.
    static let uploadRequestBytes = decodedUploadBytes + decodedUploadBytes / 3 + (1 << 20)

    /// Start, continue, and case create may carry the same staged attachments as
    /// the web multipart forms, so those writes use the upload body limit.
    static func bodyLimit(for path: String) -> Int {
        if path.hasSuffix("/files/upload") || path.hasSuffix("/folder/upload") { return uploadRequestBytes }
        if path.hasSuffix("/continue") { return uploadRequestBytes }
        if path.contains("/projects/") && (path.hasSuffix("/sessions") || path.hasSuffix("/cases")) {
            return uploadRequestBytes
        }
        return requestBytes
    }
}

struct SpendReport: Decodable, Hashable {
    var total: SpendReportRow
    var byProject: [SpendReportRow]?
    var byActor: [SpendReportRow]?
    var bySession: [SpendReportRow]?
    var byMonth: [SpendReportRow]?
    var unpricedModels: [String]?
    var partial: Bool?
}

struct SpendReportRow: Decodable, Hashable, Identifiable {
    var key: String?
    var label: String?
    var project: String?
    var turns: Int?
    var tokens: Int?
    var dollars: Double?
    var priced: Int?
    var unpriced: Int?
    var input: Int?
    var cacheRead: Int?
    var cacheCreation: Int?
    var output: Int?
    var models: [String]?
    var lastAt: String?
    var id: String { key ?? label ?? project ?? lastAt ?? "row" }

    var costText: String {
        guard let dollars else { return "—" }
        return String(format: "$%.2f", dollars)
    }
}

struct DeployBoard: Decodable, Hashable {
    var lanes: [DeployLane]
    var truncated: Bool?
    var projects: Int?
    var live: Int?
    var attention: Int?
    var scanLimit: Int?
}

struct DeployLane: Decodable, Hashable, Identifiable {
    var project: String
    var repo: String?
    var service: String?
    var env: String?
    var hasCurrent: Bool?
    var currentUnknown: Bool?
    var latestRunId: String?
    var latestStatus: String?
    var runId: String?
    var sha: String?
    var shortSha: String?
    var subject: String?
    var actor: String?
    var age: String?
    var id: String { "\(project)/\(repo ?? "")/\(service ?? "")/\(env ?? "")" }
    var openRunId: String { (hasCurrent == true ? runId : nil) ?? latestRunId ?? runId ?? "" }

    var displaySHA: String {
        let short = (shortSha ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !short.isEmpty { return short }
        let full = (sha ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return full.count > 7 ? String(full.prefix(7)) : full
    }

    var liveLabel: String {
        if hasCurrent == true { return "live" }
        if currentUnknown == true { return "no deploy in window" }
        return "never deployed"
    }
}

struct CherryPickJob: Decodable, Hashable {
    var id: String
    var project: String?
    var target: String?
    var status: String?
    var current: String?
    var files: [CherryPickFile]?
}

struct CherryPickFile: Decodable, Hashable, Identifiable {
    var path: String
    var content: String?
    var tooBig: Bool?
    var binary: Bool?
    var id: String { path }
}

enum DeployListChrome {
    /// Web project Deploys prints this heading above the run table.
    static let recentRunsHeading = "Recent runs"
    /// Web project Deploys prints this heading when the manifest is missing.
    static let noPipelineHeading = "No pipeline yet"
    /// Web project Deploys prints this when the project deploy flag is off.
    static let deploysOffNotice = "Deploys are not enabled for this project"

    static func showTrigger(canDeploy: Bool, deployEnabled: Bool?, notConfigured: Bool?) -> Bool {
        canDeploy && deployEnabled == true && notConfigured != true
    }

    /// Web project Deploys draws Deploy only when canTrigger, the cell is deployable, and canDeploy[env].
    static func showCellDeploy(canTrigger: Bool, deployable: Bool?, env: String?, canDeploy: [String: Bool]?) -> Bool {
        canTrigger && deployable == true && canDeploy?[env ?? ""] == true
    }

    /// Environments the signed-in web would offer a Deploy button for.
    static func triggerEnvironments(canTrigger: Bool, rows: [DeployPipelineRow]?, canDeploy: [String: Bool]?) -> [String] {
        var seen = Set<String>()
        var out: [String] = []
        for row in rows ?? [] {
            for cell in row.cells ?? [] {
                let env = cell.env ?? ""
                if env.isEmpty || seen.contains(env) { continue }
                if showCellDeploy(canTrigger: canTrigger, deployable: cell.deployable, env: env, canDeploy: canDeploy) {
                    seen.insert(env)
                    out.append(env)
                }
            }
        }
        return out
    }

    static func stepCountLabel(_ steps: Int?) -> String {
        let n = steps ?? 0
        return n == 1 ? "1 step" : "\(n) steps"
    }

    static func timeoutLabel(_ ms: Int?) -> String {
        guard let ms, ms > 0 else { return "" }
        if ms % 60_000 == 0 { return "\(ms / 60_000)m" }
        if ms % 1_000 == 0 { return "\(ms / 1_000)s" }
        return "\(ms)ms"
    }

    static let clippedTailNotice = "Showing the tail only"
    static let defaultManifestPath = ".grokwork/deploy.yaml"
}

enum DeployBoardChrome {
    static func lanesHint(projects: Int?) -> String {
        let n = projects ?? 0
        return n == 1 ? "across 1 project" : "across \(n) projects"
    }

    static func truncatedNotice(scanLimit: Int?) -> String {
        let n = scanLimit ?? 0
        return "Showing lanes seen in the \(n) most recently updated deploy runs. A service that has not been deployed in a long time may be missing here, and a lane whose last success is older than that window shows no deploy in window rather than a commit — its project's own Deploys page still lists every run."
    }
}

struct DeployList: Decodable {
    var project: String?
    var deployEnabled: Bool?
    var featureOn: Bool?
    var environments: [String]?
    var gated: [String: Bool]?
    var runs: [DeployRun]
    var owner: String?
    var repo: String?
    var sha: String?
    var ref: String?
    var canGenerate: Bool?
    var canDeploy: [String: Bool]?
    var notConfigured: Bool?
    var pipelineError: String?
    var manifestPath: String?
    var repos: [GitHubRepoRef]?
    var rows: [DeployPipelineRow]?
}

struct DeployPipelineRow: Decodable, Hashable, Identifiable {
    var service: String
    var dir: String?
    var cells: [DeployPipelineCell]?
    var id: String { service }
}

struct DeployPipelineCell: Decodable, Hashable {
    var env: String?
    var deployable: Bool?
    var reason: String?
    var steps: Int?
    var planned: [DeployPlannedStep]?

    var cellLabel: String {
        let envName = env ?? ""
        if deployable == true {
            return "\(envName) · \(DeployListChrome.stepCountLabel(steps))"
        }
        return "\(envName) · \(reason ?? "unavailable")"
    }
}

struct DeployPlannedStep: Decodable, Hashable, Identifiable {
    var name: String?
    var timeoutMs: Int?
    var command: String?
    var id: String { "\(name ?? "")|\(timeoutMs ?? 0)|\(command ?? "")" }
}

struct DeployRun: Decodable, Hashable, Identifiable {
    var id: String
    var project: String?
    var env: String?
    var ref: String?
    var sha: String?
    var shortSha: String?
    var subject: String?
    var status: String?
    var error: String?
    var currentStep: Int?
    var service: String?
    var actorName: String?
    var actorId: String?
    var steps: [DeployStep]?
    var redeployOf: String?
    var refCheck: String?
    var queuedAt: String?
    var supersededBy: String?
    var canDeploy: Bool?

    var displayTitle: String {
        let trimmed = (subject ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? id : trimmed
    }

    var displayActor: String? {
        let name = (actorName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        let id = (actorId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? nil : id
    }
}

struct DeployStep: Decodable, Hashable, Identifiable {
    var name: String?
    var status: String?
    var error: String?
    var exitCode: Int?
    var logTrunc: Bool?
    var id: String { "\(name ?? "")|\(status ?? "")|\(exitCode ?? 0)" }
}

struct DeployLog: Decodable {
    var log: String?
    var clipped: Bool?
    var name: String?
}

struct ActionsList: Decodable {
    var workflows: [WorkflowRow]?
    var runs: [ActionRun]?
}

struct WorkflowRow: Decodable, Hashable, Identifiable {
    var workflowId: Int?
    var name: String?
    var path: String?
    var dispatchable: Bool?
    var inputs: [DispatchInput]?
    var branches: [String]?
    var locked: Bool?
    var id: String { path ?? name ?? String(workflowId ?? 0) }

    enum CodingKeys: String, CodingKey {
        case workflowId = "id"
        case name, path, dispatchable, inputs, branches, locked
    }
}

struct DispatchInput: Decodable, Hashable, Identifiable {
    var name: String
    var description: String?
    var required: Bool?
    var `default`: String?
    var type: String?
    var options: [String]?
    var id: String { name }
}

struct ActionRun: Decodable, Hashable, Identifiable {
    var id: Int
    var title: String?
    var workflowName: String?
    var status: String?
    var conclusion: String?
    var branch: String?
    var headSha: String?
    var event: String?
    var attempt: Int?
    var url: String?
    var createdAt: String?
}

struct ActionJobStep: Decodable, Hashable, Identifiable {
    var name: String?
    var status: String?
    var conclusion: String?
    var number: Int?
    var id: String { "\(number ?? 0)-\(name ?? "")" }
}

struct ActionJob: Decodable, Hashable, Identifiable {
    var id: Int
    var name: String?
    var status: String?
    var conclusion: String?
    var url: String?
    var steps: [ActionJobStep]?
}

struct ActionRunDetail: Decodable, Hashable {
    var id: Int?
    var title: String?
    var workflowName: String?
    var status: String?
    var conclusion: String?
    var branch: String?
    var headSha: String?
    var event: String?
    var attempt: Int?
    var url: String?
    var jobs: [ActionJob]?
}

struct AccountPage: Decodable, Hashable {
    var actorId: String?
    var displayName: String?
    var role: String?
    var githubLogin: String?
    var aliases: [String]?
    var logins: [AccountLogin]?
}

struct AccountSettings: Decodable, Hashable {
    var available: Bool?
    var cursorKeySet: Bool?
    var cursorKeySavedAt: String?
    var wakeOn: Bool?

    var status: String {
        guard cursorKeySet == true else { return "No key set." }
        let day = (cursorKeySavedAt ?? "").prefix(10)
        return day.isEmpty ? "A key is set." : "A key is set (saved \(day)). It is never shown again."
    }
}

struct AccountLogin: Decodable, Hashable, Identifiable {
    var actorId: String?
    var provider: String?
    var label: String?
    var subject: String?
    var name: String?
    var linkedAt: String?
    var handleUnverified: Bool?
    var canonical: Bool?
    var id: String { actorId ?? subject ?? provider ?? "login" }
}

struct SkillList: Decodable {
    var skills: [SkillRow]?
}

struct SkillRow: Decodable, Hashable, Identifiable {
    var name: String
    var source: String?
    var description: String?
    var id: String { "\(name)|\(source ?? "")" }
}

struct FileList: Decodable {
    var files: [StorageFile]
    var configured: Bool?
    var prefix: String?
    var folderOpenURL: String?
    var total: Int?
    var clipped: Bool?
    var storageBackend: String?
    var storageBucket: String?
    var storagePrefix: String?
    var storageDriveFolderId: String?
    var storageIsolation: String?
    var storageInherited: Bool?
    var storageDisabled: Bool?
    var storageNotConfigured: Bool?

    var sourceLine: String? {
        FilesStorageSource.line(
            backend: storageBackend,
            bucket: storageBucket,
            prefix: storagePrefix,
            driveFolderId: storageDriveFolderId,
            isolation: storageIsolation,
            inherited: storageInherited == true
        )
    }

    var notice: String? {
        if storageDisabled == true { return "Storage disabled for this project" }
        if storageNotConfigured == true || configured == false { return "No file storage linked" }
        return nil
    }
}

enum FilesStorageSource {
    /// Same chrome as web files.tmpl: Drive folder or GCS bucket, prefix, inherited.
    static func line(backend: String?, bucket: String?, prefix: String?, driveFolderId: String?, isolation: String?, inherited: Bool) -> String? {
        let backend = (backend ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if backend == "gdrive", let folder = driveFolderId?.trimmingCharacters(in: .whitespacesAndNewlines), !folder.isEmpty {
            var parts = ["Drive", "folder \(folder)"]
            if let isolation, !isolation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                parts.append("prefix \(isolation)")
            }
            if inherited { parts.append("via global default") }
            return parts.joined(separator: " · ")
        }
        if let bucket, !bucket.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            var parts = ["GCS", "Bucket \(bucket)"]
            if let prefix, !prefix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                parts.append("prefix \(prefix)")
            }
            if inherited { parts.append("via global default") }
            return parts.joined(separator: " · ")
        }
        return nil
    }
}

enum FilesUpload {
    static func body(key: String, content: String, overwrite: Bool) -> [String: Any] {
        ["key": key, "content": content, "encoding": "base64", "overwrite": overwrite]
    }
}

enum FilesRowMeta {
    static func subtitle(file: StorageFile) -> String {
        if file.cannotDownload == true { return "Cannot download" }
        var parts: [String] = []
        if file.isDir == true {
            parts.append("Folder")
        } else if let kind = file.kindLabel, !kind.isEmpty {
            parts.append(kind)
        }
        if let size = file.size, file.isDir != true { parts.append("\(size)") }
        if let updated = file.updated, !updated.isEmpty { parts.append(updated) }
        return parts.joined(separator: " · ")
    }
}

enum DriveFolderOpen {
    /// Drive folder links are https. Anything else is dropped so a bad
    /// listing cannot become an in-app URL open.
    static func url(_ raw: String?) -> URL? {
        guard let raw, !raw.isEmpty, let url = URL(string: raw), url.scheme?.lowercased() == "https" else {
            return nil
        }
        return url
    }
}

struct GrokOriginStatus: Decodable {
    var project: String?
    var state: String?
    var label: String?
    var detail: String?

    var displayLabel: String {
        if let label, !label.isEmpty { return label }
        switch state {
        case "connected": return "connected"
        case "failed": return "not connected"
        default: return "not configured"
        }
    }
}

enum ProjectAgentQuery {
    static func all(_ showAll: Bool) -> [String: String] {
        showAll ? ["all": "1"] : [:]
    }
}

struct StorageFile: Decodable, Hashable, Identifiable {
    var name: String?
    var path: String?
    var key: String?
    var isDir: Bool?
    var size: Int?
    var contentType: String?
    var updated: String?
    var openURL: String?
    var kindLabel: String?
    var nativeGoogle: Bool?
    var downloadable: Bool?
    var cannotDownload: Bool?
    var id: String { key ?? path ?? name ?? UUID().uuidString }
}

struct WorktreeList: Decodable {
    var worktrees: [WorktreeRow]?
    var items: [WorktreeRow]?
    var rows: [WorktreeRow] { worktrees ?? items ?? [] }
}

struct WorktreeRow: Decodable, Hashable, Identifiable {
    var threadId: String
    var project: String?
    var branch: String?
    var idleFor: String?
    var busy: Bool?
    var onDisk: Bool?
    var idlePastTTL: Bool?
    var lastActiveAt: String?
    var hasSession: Bool?
    var id: String { threadId }
    var canPrune: Bool { busy != true }
}

struct ConfigSnapshot: Decodable {
    var model: String?
    var notifyOnDone: String?
    var userMCPEnabled: Bool?
    var userAPIEnabled: Bool?
    var webPublicBaseURL: String?
    var discordGuildID: String?
    var clientId: String?
    var inviteURL: String?
    var inviteError: String?
    var invitePermissions: Int?
    var discordPRLink: String?
    var maxTurns: Int?
    var timeoutMs: Int?
    var maxConcurrentRuns: Int?
    var maxConcurrentRunsUser: Int?
    var summarizeModel: String?
    var reviewModel: String?
    var askModel: String?
    var quickReviewModel: String?
    var worktreeIdleTTLDays: Int?
    var terminalSessionTTLDays: Int?
    var worktreeDir: String?
    var boardStaleDays: Int?
    var boardDigestChannel: String?
    var notifyOnDoneLongMs: Int?
    var autoFixCI: Bool?
    var autoFixCIMax: Int?
    var grokBin: String?
    var claudeBin: String?
    var agyBin: String?
    var projectAgentModel: String?
    var projectAgentRuns: String?
    var autoModel: ConfigAutoModel?
    var quickReviewBackupModels: [String]?
    var reviewBackupModels: [String]?
    var askBackupModels: [String]?
    var summarizeBackupModels: [String]?
    var quotas: [ConfigQuota]?
    var features: WhoAmI.Features?
    var storage: ConfigStorage?
    var projects: [JSONValue]?
    var channels: [JSONValue]?
    var modelRates: [String: ModelRate]?
    var disabledModels: [String]?
    var resumeActiveRuns: Bool?
    var riskyPathGlobs: String?
    var riskyPathUseDefault: Bool?
    var apns: ConfigAPNs?
    var checks: ConfigChecks?
    var githubApp: ConfigGitHubApp?
}

struct ConfigAutoModel: Decodable, Hashable {
    var classifierModel: String?
    var maxUsedPercent: Int?
    var light: [String]?
    var standard: [String]?
    var hard: [String]?
}

struct ConfigQuota: Decodable, Hashable, Identifiable {
    var account: String
    var agent: String?
    var projects: [String]?
    var windows: [ConfigQuotaWindow]?
    var observedAt: String?
    var blocked: Bool?
    var blockedUntil: String?
    var signedOut: Bool?
    var down: Bool?
    var id: String { account }

    var title: String {
        let names = (projects ?? []).filter { !$0.isEmpty }
        let agent = agent ?? ""
        if names.isEmpty { return agent }
        return "\(agent) account of \(names.joined(separator: ", "))"
    }

    var status: String? {
        if signedOut == true { return "not signed in" }
        if blocked == true { return "limit reached" }
        if down == true { return "not reachable" }
        return nil
    }
}

struct ConfigQuotaWindow: Decodable, Hashable {
    var name: String?
    var usedPercent: Double?
    var resetsAt: String?
}

struct ConfigGitHubApp: Decodable, Hashable {
    var appId: String?
    var name: String?
    var url: String?
    var keySet: Bool?
    var mode: String?
    var uses: String?
    var problem: String?
}

struct ConfigChecks: Decodable, Hashable {
    var paused: Bool?
    var maxParallel: Int?
    var cpus: Int?
    var cacheMaxGB: Int?
    var minFreeGB: Int?
    var lowDisk: Bool?
}

struct ConfigAPNs: Decodable, Hashable {
    var enabled: Bool?
    var teamId: String?
    var keyId: String?
    var bundleId: String?
    var sandbox: Bool?
    var keyFileSet: Bool?
}

struct ModelRate: Decodable, Hashable {
    var inputPerMTok: Double?
    var outputPerMTok: Double?
    var cacheReadPerMTok: Double?
    var cacheWritePerMTok: Double?
}

struct ConfigStorage: Decodable {
    var backend: String?
    var bucket: String?
    var prefix: String?
    var folderId: String?
    var credentialsFile: String?

    enum CodingKeys: String, CodingKey {
        case backend, bucket, prefix, folderId, credentialsFile, storageCredentialsFile
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        backend = try c.decodeIfPresent(String.self, forKey: .backend)
        bucket = try c.decodeIfPresent(String.self, forKey: .bucket)
        prefix = try c.decodeIfPresent(String.self, forKey: .prefix)
        folderId = try c.decodeIfPresent(String.self, forKey: .folderId)
        credentialsFile = try c.decodeIfPresent(String.self, forKey: .credentialsFile)
            ?? c.decodeIfPresent(String.self, forKey: .storageCredentialsFile)
    }
}

struct APITokenList: Decodable {
    var tokens: [APITokenRow]?
}

struct APITokenRow: Decodable, Hashable, Identifiable {
    var id: String
    var label: String?
}

struct APITokenMint: Decodable {
    var id: String?
    var secret: String?
    var token: String?
}

struct CherryPickResult: Decodable {
    var ok: Bool?
    var conflict: Bool?
    var jobId: String?
    var files: [String]?
}

struct OKResponse: Decodable {
    var ok: Bool?
    var message: String?
}

enum DiscordInvite {
    /// Same permission bits and scope the web bot page uses.
    static let defaultPermissions = 2_252_109_051_440_128
    static let scope = "bot"

    /// The web hub opens this same Discord authorize URL to invite or re-authorize the bot.
    static func authorizeURL(_ raw: String?) -> URL? {
        guard let raw, let url = URL(string: raw), url.scheme == "https" else { return nil }
        let host = url.host?.lowercased() ?? ""
        guard host == "discord.com" || host == "discordapp.com" else { return nil }
        return url
    }

    /// Prefer the API invite URL. If GET omitted it, build the same link from clientId.
    static func resolve(inviteURL: String?, clientId: String?, permissions: Int?) -> URL? {
        if let url = authorizeURL(inviteURL) { return url }
        return authorizeURL(build(clientId: clientId, permissions: permissions))
    }

    static func build(clientId: String?, permissions: Int?) -> String? {
        let id = (clientId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty, id.allSatisfy(\.isNumber) else { return nil }
        var parts = URLComponents()
        parts.scheme = "https"
        parts.host = "discord.com"
        parts.path = "/oauth2/authorize"
        parts.queryItems = [
            URLQueryItem(name: "client_id", value: id),
            URLQueryItem(name: "permissions", value: String(permissions ?? defaultPermissions)),
            URLQueryItem(name: "scope", value: scope),
        ]
        return parts.string
    }
}

enum AutoMaxUsedRefusal: Error, Equatable {
    case empty
    case notANumber

    var message: String {
        switch self {
        case .empty: "Auto: pass over a plan that is this full (%) can’t be empty."
        case .notANumber: "Auto: pass over a plan that is this full (%) must be a number, 0 or more."
        }
    }
}

enum ConfigFieldSave {
    /// Send a field the web form writes. Omit a blank value that config GET never returned.
    static func put(_ body: inout [String: Any], key: String, value: String, loaded: Bool) {
        let typed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if loaded || !typed.isEmpty {
            body[key] = value
        }
    }

    static func worktrees(idleDays: Int, terminalDays: Int, worktreeDir: String, dirLoaded: Bool) -> [String: Any] {
        var body: [String: Any] = [
            "worktreeIdleTTLDays": idleDays,
            "terminalSessionTTLDays": terminalDays,
        ]
        put(&body, key: "worktreeDir", value: worktreeDir, loaded: dirLoaded)
        return body
    }

    static func board(staleDays: Int, digestChannel: String, channelLoaded: Bool) -> [String: Any] {
        var body: [String: Any] = ["boardStaleDays": staleDays]
        put(&body, key: "boardDigestChannel", value: digestChannel, loaded: channelLoaded)
        return body
    }

    static func notify(mode: String, longMs: String, longLoaded: Bool) -> [String: Any] {
        var body: [String: Any] = ["notifyOnDone": mode]
        let typed = longMs.trimmingCharacters(in: .whitespacesAndNewlines)
        if longLoaded || !typed.isEmpty {
            body["notifyOnDoneLongMs"] = Int(typed) ?? 0
        }
        return body
    }

    static func agent(
        model: String,
        summarizeModel: String,
        reviewModel: String,
        askModel: String,
        quickReviewModel: String,
        grokBin: String,
        grokBinLoaded: Bool,
        claudeBin: String,
        claudeBinLoaded: Bool,
        projectAgentModel: String = "",
        agyBin: String = "",
        agyBinLoaded: Bool = false,
        autoLight: String = "",
        autoStandard: String = "",
        autoHard: String = "",
        autoClassifierModel: String = "",
        autoMaxUsedPercent: String = "",
        quickReviewBackupModels: String = "",
        reviewBackupModels: String = "",
        askBackupModels: String = "",
        summarizeBackupModels: String = ""
    ) -> [String: Any] {
        var body: [String: Any] = [
            "model": model,
            "summarizeModel": summarizeModel,
            "reviewModel": reviewModel,
            "askModel": askModel,
            "quickReviewModel": quickReviewModel,
            "projectAgentModel": projectAgentModel,
            "quickReviewBackupModels": modelList(quickReviewBackupModels),
            "reviewBackupModels": modelList(reviewBackupModels),
            "askBackupModels": modelList(askBackupModels),
            "summarizeBackupModels": modelList(summarizeBackupModels),
        ]
        put(&body, key: "grokBin", value: grokBin, loaded: grokBinLoaded)
        put(&body, key: "claudeBin", value: claudeBin, loaded: claudeBinLoaded)
        put(&body, key: "agyBin", value: agyBin, loaded: agyBinLoaded)
        // The web form hides Auto fields while Auto is off, and then they stay as stored.
        if model == "auto" {
            body["autoLight"] = modelList(autoLight)
            body["autoStandard"] = modelList(autoStandard)
            body["autoHard"] = modelList(autoHard)
            body["autoClassifierModel"] = autoClassifierModel
            if case .success(let n) = autoMaxUsedPercentValue(autoMaxUsedPercent) {
                body["autoMaxUsedPercent"] = n
            }
        }
        return body
    }

    /// Same number rules as the web Agent form: blank is refused, a value below
    /// zero is refused, and a finite number is rounded.
    static func autoMaxUsedPercentValue(_ raw: String) -> Result<Int, AutoMaxUsedRefusal> {
        let typed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if typed.isEmpty { return .failure(.empty) }
        guard let n = Double(typed), n.isFinite, n >= 0 else { return .failure(.notANumber) }
        return .success(Int(n.rounded()))
    }

    static func autoMaxUsedRefusal(_ raw: String) -> String? {
        switch autoMaxUsedPercentValue(raw) {
        case .success: nil
        case .failure(let refusal): refusal.message
        }
    }

    /// One model per line, as the web Agent form sends a models list.
    static func modelList(_ text: String) -> [String] {
        text.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }

    static func storage(
        backend: String,
        bucket: String,
        prefix: String,
        folderId: String,
        credentialsFile: String,
        credentialsLoaded: Bool
    ) -> [String: Any] {
        var body: [String: Any] = [
            "backend": backend,
            "gcsBucket": bucket,
            "prefix": prefix,
            "driveFolderId": folderId,
        ]
        put(&body, key: "credentialsFile", value: credentialsFile, loaded: credentialsLoaded)
        return body
    }

    static func gcp(
        enabled: Bool,
        projectId: String,
        projectNumber: String,
        service: String,
        credentialsFile: String,
        credentialsLoaded: Bool
    ) -> [String: Any] {
        var body: [String: Any] = [
            "enabled": enabled,
            "projectId": projectId,
            "projectNumber": projectNumber,
            "service": service,
        ]
        put(&body, key: "credentialsFile", value: credentialsFile, loaded: credentialsLoaded)
        return body
    }

    /// Post the typed ceiling, or the loaded row's `stepTimeoutMaxMs` when the field is blank.
    /// A blank field must not post `0`, because that clears a stored ceiling.
    static func deployEnv(
        env: String,
        requireCapability: String,
        allowedRefs: [String],
        stepTimeout: String,
        loadedTimeoutMs: Int?
    ) -> [String: Any] {
        var body: [String: Any] = [
            "env": env,
            "requireCapability": requireCapability,
            "allowedRefs": allowedRefs,
        ]
        let typed = stepTimeout.trimmingCharacters(in: .whitespacesAndNewlines)
        if let n = Int(typed), !typed.isEmpty {
            body["stepTimeoutMaxMs"] = n
        } else if let loadedTimeoutMs {
            body["stepTimeoutMaxMs"] = loadedTimeoutMs
        }
        return body
    }

    static func actionsRule(repo: String, workflow: String, branchesText: String, loadedBranches: [String]) -> [String: Any] {
        let typed = branches(from: branchesText)
        return [
            "repo": repo,
            "workflow": workflow,
            "branches": typed.isEmpty ? loadedBranches : typed,
        ]
    }

    static func deployVar(env: String, key: String, value: String, secret: Bool) -> [String: Any] {
        ["env": env, "key": key, "value": value, "secret": secret]
    }

    /// Post loaded team label and capabilities. Omit a blank unloaded field so a save cannot clear them.
    static func team(key: String, label: String, labelLoaded: Bool, capabilities: String, capabilitiesLoaded: Bool) -> [String: Any] {
        var body: [String: Any] = ["key": key]
        put(&body, key: "label", value: label, loaded: labelLoaded)
        put(&body, key: "capabilities", value: capabilities, loaded: capabilitiesLoaded)
        return body
    }

    static func teamRow(_ rows: [JSONValue], key: String) -> JSONValue? {
        let wanted = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !wanted.isEmpty else { return nil }
        return rows.first { ($0["key"]?.string ?? "").caseInsensitiveCompare(wanted) == .orderedSame }
    }

    static func capabilityTemplate(_ rows: [JSONValue], id: String) -> String? {
        let wanted = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !wanted.isEmpty else { return nil }
        return rows.first { ($0["id"]?.string ?? "") == wanted }?["template"]?.string
    }

    static func slaRow(_ rows: [JSONValue], severity: String) -> JSONValue? {
        let wanted = severity.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !wanted.isEmpty else { return nil }
        return rows.first { ($0["severity"]?.string ?? "") == wanted }
    }

    static func branches(from text: String) -> [String] {
        text.split(separator: ",").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
    }

    static func credentialPath(_ item: JSONValue, keys: [String]) -> String? {
        for key in keys {
            if let value = item[key] {
                return value.string ?? ""
            }
        }
        return nil
    }

    static func actionsRules(from item: JSONValue) -> [JSONValue] {
        if let rules = item["actionsRules"]?.array { return rules }
        if let rules = item["dispatchRules"]?.array { return rules }
        if let rules = item["actions"]?["dispatchRules"]?.array { return rules }
        if let rules = item["actions"]?["rules"]?.array { return rules }
        return []
    }

    static func branchText(_ rule: JSONValue) -> String {
        if let list = rule["branches"]?.array {
            return list.compactMap(\.string).joined(separator: ", ")
        }
        return rule["branches"]?.string ?? ""
    }

    static func deployEnvRow(_ rows: [JSONValue], env: String) -> JSONValue? {
        rows.first { ($0["name"]?.string ?? "") == env }
    }

    /// Stored redact flag for the selected env key. `nil` means the key is new, so the form keeps the web default of true.
    static func deployVarSecret(rows: [JSONValue], env: String, key: String) -> Bool? {
        guard let row = deployEnvRow(rows, env: env) else { return nil }
        let wanted = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !wanted.isEmpty else { return nil }
        guard let match = (row["keys"]?.array ?? []).first(where: { ($0["key"]?.string ?? "") == wanted }) else {
            return nil
        }
        return match["secret"]?.bool ?? false
    }

    static func addMember(id: String, template: String) -> [String: Any] {
        var body: [String: Any] = ["id": id]
        let trimmed = template.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { body["template"] = trimmed }
        return body
    }
}

enum ClickUpConfigSave {
    /// Omit `customIdPrefix` until config GET returned it, or the admin typed one.
    /// A blank field that was never loaded must not send an empty string, because that clears the stored prefix.
    /// An empty `apiKey` keeps the stored key. `clearApiKey` is the only way to drop it.
    static func body(
        enabled: Bool,
        workspaceId: String,
        listId: String,
        customIdPrefix: String,
        prefixLoaded: Bool,
        apiKey: String,
        clearApiKey: Bool = false
    ) -> [String: Any] {
        var body: [String: Any] = [
            "enabled": enabled,
            "workspaceId": workspaceId,
            "listId": listId,
        ]
        SecretConfigSave.putSecret(&body, key: "apiKey", value: apiKey)
        if clearApiKey {
            body["clearApiKey"] = true
        }
        let typed = customIdPrefix.trimmingCharacters(in: .whitespacesAndNewlines)
        if prefixLoaded || !typed.isEmpty {
            body["customIdPrefix"] = customIdPrefix
        }
        return body
    }
}

enum SecretConfigSave {
    /// Send a typed secret. Omit a blank field so an empty save keeps the stored value.
    static func putSecret(_ body: inout [String: Any], key: String, value: String) {
        let typed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if !typed.isEmpty {
            body[key] = typed
        }
    }

    static func linear(enabled: Bool, teamKey: String, apiKey: String, clearApiKey: Bool = false) -> [String: Any] {
        var body: [String: Any] = ["enabled": enabled, "teamKey": teamKey]
        putSecret(&body, key: "apiKey", value: apiKey)
        if clearApiKey { body["clearApiKey"] = true }
        return body
    }

    static func figma(enabled: Bool, accountLabel: String, apiKey: String, clearApiKey: Bool = false) -> [String: Any] {
        var body: [String: Any] = ["enabled": enabled, "accountLabel": accountLabel]
        putSecret(&body, key: "apiKey", value: apiKey)
        if clearApiKey { body["clearApiKey"] = true }
        return body
    }

    static func sentry(
        enabled: Bool,
        org: String,
        sentryProject: String,
        baseURL: String,
        authToken: String,
        clearToken: Bool = false
    ) -> [String: Any] {
        var body: [String: Any] = [
            "enabled": enabled,
            "org": org,
            "sentryProject": sentryProject,
            "baseURL": baseURL,
        ]
        putSecret(&body, key: "authToken", value: authToken)
        if clearToken { body["clearToken"] = true }
        return body
    }

    static func deploys(
        enabled: Bool,
        deploysProject: String,
        location: String,
        deployment: String,
        apiToken: String,
        clearToken: Bool = false
    ) -> [String: Any] {
        var body: [String: Any] = [
            "enabled": enabled,
            "deploysProject": deploysProject,
            "location": location,
            "deployment": deployment,
        ]
        putSecret(&body, key: "apiToken", value: apiToken)
        if clearToken { body["clearToken"] = true }
        return body
    }

    static func storageAction(_ action: String) -> [String: Any] {
        ["action": action]
    }

    static func discord(channelId: String, guildId: String) -> [String: Any] {
        ["channelId": channelId, "guildId": guildId]
    }

    static func mappedChannels(_ channels: [JSONValue], project: String) -> [String] {
        channels.compactMap { row in
            guard (row["project"]?.string ?? "") == project else { return nil }
            let id = row["channelId"]?.string ?? ""
            return id.isEmpty ? nil : id
        }
    }
}

enum StartMode {
    static let shipModes = ["fix", "investigate", "explain", "plan", "operate"]
    static let limitedModes = ["investigate", "explain"]

    static func visible(canShip: Bool) -> [String] {
        canShip ? shipModes : limitedModes
    }

    /// Investigators never see the empty project-default choice. Empty default
    /// is Fix & ship on the server, which they cannot start.
    static func initial(canShip: Bool) -> String {
        canShip ? "" : "investigate"
    }

    static func showsProjectDefault(canShip: Bool) -> Bool {
        canShip
    }

    static func label(_ mode: String, defaultMode: String) -> String {
        switch mode {
        case "":
            let shown = defaultMode.isEmpty ? "fix" : defaultMode
            return shown == "fix" ? "Fix & ship (default)" : "Project default (\(shown))"
        case "fix": return "Fix & ship"
        case "investigate": return "Investigate"
        case "explain": return "Explain"
        case "plan": return "Plan"
        case "operate": return "Operate"
        default: return mode
        }
    }
}

enum IssueListFilter {
    static let `default` = "active"
    static let segments = ["active", "open", "fixing", "closed", "all"]
}

enum SessionListFilter {
    static let `default` = "active"
    static let options: [(value: String, label: String)] = [
        ("active", "Active"),
        ("running", "Running"),
        ("all", "All"),
        ("open", "Open"),
        ("in_progress", "In progress"),
        ("blocked", "Blocked"),
        ("needs_review", "Needs review"),
        ("done", "Done"),
        ("abandoned", "Abandoned"),
        ("closed", "Case closed"),
    ]
}

enum SessionListQuery {
    /// Web `/sessions` defaults Owner to Mine when a viewer is signed in.
    static let signedInDefaultMine = true

    static func build(project: String?, state: String, mine: Bool, q: String) -> [String: String] {
        var query: [String: String] = [:]
        if let project, !project.isEmpty { query["project"] = project }
        let trimmedState = state.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedState.isEmpty { query["state"] = trimmedState }
        if mine { query["mine"] = "1" }
        let trimmedQ = q.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedQ.isEmpty { query["q"] = trimmedQ }
        return query
    }
}

enum RepoQuery {
    static func build(owner: String, repo: String) -> [String: String] {
        var query: [String: String] = [:]
        let o = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        let r = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        if !o.isEmpty { query["owner"] = o }
        if !r.isEmpty { query["repo"] = r }
        return query
    }

    static func put(_ body: inout [String: Any], owner: String, repo: String) {
        let o = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        let r = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        if !o.isEmpty { body["owner"] = o }
        if !r.isEmpty { body["repo"] = r }
    }
}

enum DispatchBody {
    static func build(extra: String, model: String, forceNew: Bool, canShip: Bool, threadId: String = "") -> [String: Any] {
        var body: [String: Any] = [:]
        let trimmedExtra = extra.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedExtra.isEmpty { body["extra"] = trimmedExtra }
        let trimmedModel = model.trimmingCharacters(in: .whitespacesAndNewlines)
        if canShip && !trimmedModel.isEmpty { body["model"] = trimmedModel }
        if forceNew {
            body["forceNew"] = true
        } else {
            let picked = threadId.trimmingCharacters(in: .whitespacesAndNewlines)
            if !picked.isEmpty { body["threadId"] = picked }
        }
        return body
    }
}

enum ReusePick {
    static func defaultThreadId(_ sessions: [BoundSession]?) -> String {
        sessions?.first?.sessionId ?? ""
    }

    /// Prefer the server picker list. Fall back to history with terminal and
    /// PR-review units removed, matching the web Address / Fix pickers.
    static func pickerSessions(fixHits: [BoundSession]?, sessions: [BoundSession]?) -> [BoundSession] {
        if let fixHits { return fixHits }
        return (sessions ?? []).filter { hit in
            if (hit.sessionKind ?? "") == "pr_review" { return false }
            let label = (hit.label ?? "").lowercased()
            return label != "done" && label != "abandoned"
        }
    }
}

enum WorkState {
    static func isFixing(_ value: String?) -> Bool {
        (value ?? "").uppercased() == "FIXING"
    }
}

enum CatalogBrowse {
    static func reset(ref: inout String, page: inout Int) {
        ref = ""
        page = 1
    }

    static func reset(ref: inout String, commit: inout String, path: inout String) {
        ref = ""
        commit = ""
        path = ""
    }
}

enum ErrorListFilter {
    static func statuses(for src: String) -> [(id: String, label: String)] {
        switch src.lowercased() {
        case "sentry":
            return [("", "Any"), ("is:unresolved", "Unresolved"), ("is:resolved", "Resolved"), ("is:ignored", "Ignored")]
        case "gcp":
            return [("", "Any")]
        default:
            return [("", "Any"), ("open", "Open"), ("resolved", "Resolved")]
        }
    }

    static func sorts(for src: String) -> [(id: String, label: String)] {
        switch src.lowercased() {
        case "sentry":
            return [("", "Default"), ("date", "Last seen"), ("new", "Newest"), ("freq", "Frequency"), ("user", "Users")]
        case "gcp":
            return [("", "Default"), ("COUNT_DESC", "Count"), ("LAST_SEEN_DESC", "Last seen")]
        default:
            return [("", "Default"), ("last_seen", "Last seen"), ("count", "Count")]
        }
    }

    static func firstSrc(_ sources: [ErrorSource]?, current: String) -> String {
        let trimmed = current.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        return sources?.first?.src ?? ""
    }
}

enum SessionContinue {
    static func visible(canContinue: Bool, closed: Bool) -> Bool {
        canContinue && !closed
    }
}

enum ClosedCaseGate {
    static func isClosed(closed: Bool?, phase: String?) -> Bool {
        if closed == true { return true }
        return (phase ?? "").lowercased() == "closed"
    }

    static func showEscalate(canEscalate: Bool, closed: Bool, shipPhase: Bool) -> Bool {
        canEscalate && !closed && !shipPhase
    }

    static func showAnswer(canDraft: Bool, closed: Bool, shipPhase: Bool) -> Bool {
        canDraft && !closed && !shipPhase
    }

    static func showCustomerUpdate(canDraft: Bool, closed: Bool) -> Bool {
        canDraft && !closed
    }

    static func showClose(canClose: Bool, closed: Bool) -> Bool {
        canClose && !closed
    }

    static func showReopen(canReopen: Bool, closed: Bool) -> Bool {
        canReopen && closed
    }

    static func showLink(canLink: Bool) -> Bool {
        canLink
    }

    /// Web Label and Edit goal stay available on a closed case. History-only
    /// sessions (`stored === false`) hide them at the call site.
    static func showLabelGoal(canControl: Bool, closed _: Bool) -> Bool {
        canControl
    }

    static func showDecisionAnswer(canAnswer: Bool, closed: Bool) -> Bool {
        canAnswer && !closed
    }
}

enum SessionTerminal {
    /// Web session rail hides Claim and Close out when the label is done or abandoned.
    static func isTerminal(_ label: String?) -> Bool {
        switch (label ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "done", "abandoned":
            return true
        default:
            return false
        }
    }
}

enum SessionClaim {
    static func visible(label: String?) -> Bool {
        !SessionTerminal.isTerminal(label)
    }
}

enum SessionStop {
    /// Web Cancel and Abandon require `controls`, which needs `stored !== false`.
    static func visible(canControl: Bool, stored: Bool) -> Bool {
        canControl && stored
    }
}

enum SessionAbandon {
    /// Web session rail hides Abandon on a terminal label and disables it while a run is busy.
    static func visible(label: String?) -> Bool {
        !SessionTerminal.isTerminal(label)
    }

    static func enabled(running: Bool?) -> Bool {
        running != true
    }

    static func enabled(running: Bool?, label: String?) -> Bool {
        visible(label: label) && enabled(running: running)
    }
}

enum TeamReviewPost {
    static func verdictBody(verdict: String, text: String, mirror: Bool?, headSha: String?) -> [String: Any] {
        var body: [String: Any] = ["verdict": verdict, "body": text]
        if let mirror { body["mirror"] = mirror }
        let sha = (headSha ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !sha.isEmpty { body["headSha"] = sha }
        return body
    }

    static func requestBody(reviewerId: String, note: String, headSha: String?) -> [String: Any] {
        var body: [String: Any] = ["reviewerId": reviewerId]
        let trimmed = note.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { body["note"] = trimmed }
        let sha = (headSha ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !sha.isEmpty { body["headSha"] = sha }
        return body
    }
}

enum CaseClosePost {
    static let resolutions = ["answered", "fixed", "duplicate", "wontfix", "escalated_external"]

    static func body(note: String, resolution: String) -> [String: Any] {
        let value = resolutions.contains(resolution) ? resolution : "answered"
        return ["note": note, "resolution": value]
    }
}

enum PRWriteGate {
    /// Web PR rail shows Team review, GitHub review, Close, and Merge only when state is OPEN.
    static func isOpen(_ state: String?) -> Bool {
        (state ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased() == "OPEN"
    }

    /// Web Dispatch shows Deep review whenever `canStart`. Address CI, Address review, and Resolve conflicts stay open-only.
    static func showDeepReview(canStart: Bool) -> Bool {
        canStart
    }

    static func showOpenAgentAction(canStart: Bool, state: String?) -> Bool {
        canStart && isOpen(state)
    }
}

enum UpdateBranchPost {
    static func body(method: String, expectedHead: String?) -> [String: Any] {
        let value = method == "rebase" ? "rebase" : "merge"
        var body: [String: Any] = ["method": value]
        let sha = (expectedHead ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !sha.isEmpty { body["expectedHead"] = sha }
        return body
    }
}

enum DeployRunGate {
    static func terminal(_ status: String?) -> Bool {
        switch (status ?? "").lowercased() {
        case "succeeded", "failed", "cancelled", "interrupted", "blocked":
            return true
        default:
            return false
        }
    }

    static func showCancel(canDeploy: Bool, status: String?) -> Bool {
        canDeploy && !terminal(status)
    }

    /// Web Redeploy also requires the run GET `canDeploy` for that environment.
    static func showRedeploy(canDeploy: Bool, status: String?, runCanDeploy: Bool?) -> Bool {
        canDeploy && terminal(status) && runCanDeploy == true
    }
}

enum CherryPickGate {
    /// Web Continue and the conflict-file editors show only when status is conflict and canPick.
    static func mayEdit(canPick: Bool, status: String?) -> Bool {
        canPick && (status ?? "") == "conflict"
    }

    /// Web Abort shows only when canPick and the job is conflict or failed.
    static func showAbort(canPick: Bool, status: String?) -> Bool {
        let value = status ?? ""
        return canPick && (value == "conflict" || value == "failed")
    }
}

enum CommitRevertGate {
    /// Web commit rail shows Revert only when revertTargets is non-empty.
    /// The GET already omits targets unless the caller is a member with CanShip.
    static func show(canRevert: Bool, targets: [RevertTarget]?) -> Bool {
        canRevert && !(targets ?? []).isEmpty
    }

    static func selected(_ current: String, targets: [RevertTarget]) -> String {
        if targets.contains(where: { $0.branch == current }) { return current }
        return targets.first?.branch ?? ""
    }
}

enum CommitRevertPost {
    static func body(target: String, owner: String, repo: String) -> [String: Any] {
        var body: [String: Any] = [:]
        let trimmed = target.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { body["target"] = trimmed }
        RepoQuery.put(&body, owner: owner, repo: repo)
        return body
    }
}

struct CommitRevertPR: Hashable {
    var owner: String
    var repo: String
    var number: Int
}

enum CommitRevertCopy {
    static func shortSHA(_ sha: String?) -> String {
        let value = (sha ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if value.count <= 8 { return value }
        return String(value.prefix(8))
    }

    /// User API `url` is `/prs/{owner}/{repo}/{n}`, the same page the web revert opens.
    static func pullRequest(_ result: CommitRevertResult, owner: String, repo: String) -> CommitRevertPR? {
        if let raw = result.url {
            switch DeepLink.parse(raw) {
            case .pr(let parsedOwner, let parsedRepo, let number) where number > 0:
                return CommitRevertPR(owner: parsedOwner, repo: parsedRepo, number: number)
            default:
                break
            }
        }
        guard let number = result.number, number > 0 else { return nil }
        let o = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        let r = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !o.isEmpty, !r.isEmpty else { return nil }
        return CommitRevertPR(owner: o, repo: r, number: number)
    }

    /// Same sentences the web revert redirect flashes.
    static func message(_ result: CommitRevertResult) -> String {
        let sha = shortSHA(result.sha)
        let target = (result.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        switch result.status {
        case "pr_opened":
            return "Opened a pull request that reverts \(sha) on \(target)."
        case "pr_exists":
            return "This pull request already reverts \(sha) on \(target)."
        case "noop":
            return "\(target) no longer has this commit's changes. Nothing pushed."
        case "pushed":
            return "Reverted on \(target) (\(shortSHA(result.from)) → \(shortSHA(result.to)))."
        default:
            if let status = result.status, !status.isEmpty { return status }
            return "Revert finished"
        }
    }
}

enum ActionsFilterChoices {
    static func workflows(_ list: ActionsList) -> [String] {
        var seen: [String] = []
        for row in list.workflows ?? [] {
            let value = row.path ?? row.name ?? ""
            if !value.isEmpty && !seen.contains(value) { seen.append(value) }
        }
        return seen
    }

    static func branches(_ list: ActionsList) -> [String] {
        var seen: [String] = []
        for row in list.workflows ?? [] {
            for branch in row.branches ?? [] where !branch.isEmpty && !seen.contains(branch) {
                seen.append(branch)
            }
        }
        for run in list.runs ?? [] {
            if let branch = run.branch, !branch.isEmpty, !seen.contains(branch) {
                seen.append(branch)
            }
        }
        return seen
    }
}

enum ErrorsListQuery {
    static func build(src: String, cursor: String, status: String, sort: String) -> [String: String] {
        var query: [String: String] = [:]
        let trimmedSrc = src.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedSrc.isEmpty { query["src"] = trimmedSrc }
        let trimmedCursor = cursor.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedCursor.isEmpty { query["cursor"] = trimmedCursor }
        let trimmedStatus = status.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedStatus.isEmpty { query["status"] = trimmedStatus }
        let trimmedSort = sort.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedSort.isEmpty { query["sort"] = trimmedSort }
        return query
    }
}

enum ErrorResolveBody {
    static func build(status: String, location: String, name: String) -> [String: Any] {
        var body: [String: Any] = ["status": status]
        ErrorLocator.put(&body, location: location, name: name)
        return body
    }
}

enum ActionsListQuery {
    static func build(owner: String, repo: String, branch: String, workflow: String) -> [String: String] {
        var query = RepoQuery.build(owner: owner, repo: repo)
        let trimmedBranch = branch.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedBranch.isEmpty { query["branch"] = trimmedBranch }
        let trimmedWorkflow = workflow.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedWorkflow.isEmpty { query["workflow"] = trimmedWorkflow }
        return query
    }
}

enum QueuePick {
    /// Remove the chosen queued item. Index 0 is the first item, so a last-item
    /// request must send that item's taskId.
    static func dequeueBody(taskId: String) -> [String: Any] {
        ["taskId": taskId]
    }

    /// Session owners can drop any item. The item author can drop their own
    /// follow-up even when they do not own the session.
    static func canRemove(authorId: String?, actorId: String?, canControl: Bool) -> Bool {
        if canControl { return true }
        guard let actorId, !actorId.isEmpty, let authorId, !authorId.isEmpty else { return false }
        return authorId == actorId
    }
}

enum ErrorLocator {
    static func query(location: String, name: String) -> [String: String] {
        var query: [String: String] = [:]
        let loc = location.trimmingCharacters(in: .whitespacesAndNewlines)
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !loc.isEmpty { query["location"] = loc }
        if !n.isEmpty { query["name"] = n }
        return query
    }

    static func put(_ body: inout [String: Any], location: String, name: String) {
        let loc = location.trimmingCharacters(in: .whitespacesAndNewlines)
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !loc.isEmpty { body["location"] = loc }
        if !n.isEmpty { body["name"] = n }
    }
}

enum CodeQuery {
    static func build(owner: String, repo: String, ref: String, commit: String, path: String, q: String = "") -> [String: String] {
        var query = RepoQuery.build(owner: owner, repo: repo)
        let trimmedRef = ref.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedCommit = commit.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedRef.isEmpty { query["ref"] = trimmedRef }
        if !trimmedCommit.isEmpty { query["commit"] = trimmedCommit }
        query["path"] = path
        let trimmedQ = q.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedQ.isEmpty { query["q"] = trimmedQ }
        return query
    }

    static func fetchBody(owner: String, repo: String, ref: String, commit: String) -> [String: Any] {
        var body: [String: Any] = [:]
        RepoQuery.put(&body, owner: owner, repo: repo)
        let trimmedRef = ref.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedCommit = commit.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedRef.isEmpty { body["ref"] = trimmedRef }
        if !trimmedCommit.isEmpty { body["commit"] = trimmedCommit }
        return body
    }
}

enum CommitsQuery {
    static func build(owner: String, repo: String, ref: String, page: Int) -> [String: String] {
        var query = RepoQuery.build(owner: owner, repo: repo)
        let trimmedRef = ref.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedRef.isEmpty { query["ref"] = trimmedRef }
        if page > 1 { query["page"] = String(page) }
        return query
    }
}

enum ActionsDispatchBody {
    static func build(workflow: String, ref: String, owner: String, repo: String, inputs: [String: String]) -> [String: Any] {
        var body: [String: Any] = ["workflow": workflow, "ref": ref]
        RepoQuery.put(&body, owner: owner, repo: repo)
        let filled = inputs.filter { !$0.key.isEmpty }
        if !filled.isEmpty { body["inputs"] = filled }
        return body
    }
}

struct AttachmentDraft: Hashable, Identifiable {
    var name: String
    var data: Data
    var id: String { name }

    var json: [String: Any] {
        ["name": name, "content": data.base64EncodedString(), "encoding": "base64"]
    }

    static func put(_ body: inout [String: Any], files: [AttachmentDraft]) {
        if !files.isEmpty {
            body["attachments"] = files.map(\.json)
        }
    }
}

enum DeployTriggerBody {
    static func build(service: String, env: String, ref: String, owner: String, repo: String, expectSha: String, gated: Bool) -> [String: Any]? {
        let sha = expectSha.trimmingCharacters(in: .whitespacesAndNewlines)
        if gated && sha.isEmpty { return nil }
        var body: [String: Any] = [
            "service": service,
            "env": env,
            "ref": ref,
        ]
        RepoQuery.put(&body, owner: owner, repo: repo)
        if !sha.isEmpty { body["expectSha"] = sha }
        return body
    }
}

// MARK: Project memory

struct NoteBy: Decodable, Hashable {
    var actorId: String?
    var name: String?
    /// Set when an agent in this session made the change.
    var sessionId: String?

    var label: String {
        if sessionId?.isEmpty == false { return "An agent" }
        if let name, !name.isEmpty { return name }
        return actorId?.isEmpty == false ? actorId ?? "" : "Unknown"
    }
}

struct Note: Decodable, Hashable, Identifiable {
    var name: String
    var description: String?
    var body: String?
    var revision: Int
    var createdAt: String?
    var createdBy: NoteBy?
    var updatedAt: String?
    var updatedBy: NoteBy?
    var deletedAt: String?
    var deletedBy: NoteBy?
    /// The same name can be in the trash more than once.
    var id: String { "\(name)@\(revision)" }
}

struct NoteList: Decodable {
    var notes: [Note]
    var enabled: Bool?
}

// MARK: Project files

struct FolderFile: Decodable, Hashable, Identifiable {
    var path: String
    var size: Int?
    var at: String?
    var noHistory: Bool?
    var id: String { path }
}

struct FolderList: Decodable {
    var files: [FolderFile]
    var truncated: Bool?
    var canWrite: Bool?
}

struct FolderBody: Decodable {
    var name: String
    var size: Int?
    var content: String
    var text: String?
}

struct FolderChange: Decodable, Hashable, Identifiable {
    struct File: Decodable, Hashable, Identifiable {
        var path: String
        var status: String?
        var id: String { path }
    }
    var id: String
    var at: String?
    var kind: String?
    var sessionId: String?
    var shared: Bool?
    var actorId: String?
    var actorName: String?
    var files: [File]

    /// Who made the change, in the web's words.
    var by: String {
        switch kind {
        case "run": return shared == true ? "A session, or one next to it" : "A session"
        case "person": return [actorName, actorId].compactMap { $0 }.first { !$0.isEmpty } ?? "Someone"
        default: return shared == true ? "A session that was running, or outside Grok Work" : "Outside Grok Work"
        }
    }

    func deleted(_ path: String) -> Bool { files.contains { $0.path == path && $0.status == "deleted" } }

    /// One path, or how many files, as the web History board writes it.
    var filesTitle: String {
        files.count == 1 ? files[0].path : "\(files.count) files"
    }
}

struct FolderHistory: Decodable {
    var changes: [FolderChange]
}

struct FolderDiffText: Decodable {
    var diff: String?
    var clipped: Bool?
}

/// Where an upload lands, matching the web Folder field.
enum FolderUpload {
    /// Trim spaces, then leading and trailing slashes. Empty is the top of the folder.
    static func into(_ folder: String) -> String {
        var into = folder.trimmingCharacters(in: .whitespacesAndNewlines)
        while into.hasPrefix("/") { into.removeFirst() }
        while into.hasSuffix("/") { into.removeLast() }
        return into
    }

    static func path(folder: String, name: String) -> String {
        let into = into(folder)
        return into.isEmpty ? name : "\(into)/\(name)"
    }

    static func title(for names: [String]) -> String {
        if names.count == 1 { return "Upload \(names[0])" }
        return "Upload \(names.count) files"
    }

    static func replaceMessage(noHistory: Bool) -> String {
        noHistory
            ? "Sessions see the new file at once. The old one is too large for the history, so it is lost."
            : "Sessions see the new file at once. The old version stays in the history."
    }
}

struct ServerCheck: Decodable, Hashable, Identifiable {
    var name: String
    var dir: String?
    var run: String?
    var status: String?
    var exitCode: Int?
    var error: String?
    var logCut: Bool?
    var seconds: Int?
    var from: String?
    var id: String { name }
}

struct ChecksRun: Decodable, Hashable, Identifiable {
    var id: String
    var project: String?
    var owner: String?
    var repo: String?
    var number: Int?
    var session: String?
    var title: String?
    var branch: String?
    var base: String?
    var sha: String?
    var status: String?
    var note: String?
    var checks: [ServerCheck]
    var queuedAt: String?
    var startedAt: String?
    var seconds: Int?
    var by: String?
    var byName: String?
    var agent: Bool?
    var ship: Bool?
    var baseSha: String?
    var merged: Bool?
    var conflict: Bool?
    var waiting: String?
    var ownFile: Bool?
    var reportError: String?

    var ended: Bool { ChecksStatus.ended(status) }

    var of: String {
        if let session, !session.isEmpty { return "Session" }
        if let number, number > 0 { return "\(repo ?? "")#\(number)" }
        return [repo, branch].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
    }

    var heading: String {
        if let title, !title.isEmpty { return title }
        return of
    }

    var startedBy: String {
        if let by, !by.isEmpty { return byName?.isEmpty == false ? byName ?? by : by }
        if agent == true { return "The agent" }
        if ship == true { return "The push to the main branch" }
        return "A new commit"
    }

    var shortSha: String { String((sha ?? "").prefix(7)) }
}

struct ChecksList: Decodable {
    var project: String?
    var enabled: Bool?
    var waiting: String?
    var runs: [ChecksRun]
    var total: Int?
    var file: String?
}

struct ChecksLog: Decodable {
    var log: String?
    var clipped: Bool?
}

struct ChecksFiles: Decodable {
    var file: String
    var repos: [ChecksFileRepo]
}

struct ChecksFileRepo: Decodable, Hashable, Identifiable {
    var repo: String
    var found: Bool?
    var error: String?
    var checks: [ChecksFileSpec]
    var id: String { repo }
}

struct ChecksFileSpec: Decodable, Hashable, Identifiable {
    var name: String
    var dir: String?
    var paths: [String]?
    var run: String?
    var id: String { name }
}

struct PRServerChecks: Decodable, Hashable {
    var run: ChecksRun?
    var old: Bool?
    var reports: Bool?
    var waiting: String?
}

enum ChecksStatus {
    static func ended(_ status: String?) -> Bool {
        status != "queued" && status != "running"
    }

    static func took(_ seconds: Int?) -> String {
        guard let seconds, seconds > 0 else { return "" }
        let minutes = seconds / 60
        return minutes > 0 ? "\(minutes)m \(seconds % 60)s" : "\(seconds)s"
    }
}

struct SuggestedNoteList: Decodable {
    var project: String?
    var suggestions: [SuggestedNote]
    var running: Bool?
    var unread: Int?
    var error: String?
    var at: String?
}

struct SuggestedNote: Decodable, Hashable, Identifiable {
    var id: String
    var name: String
    var description: String?
    var body: String?
    var sessions: [SuggestedNoteSession]?
}

struct SuggestedNoteSession: Decodable, Hashable, Identifiable {
    var sessionId: String
    var goal: String?
    var id: String { sessionId }
}

struct AgentChatList: Decodable {
    var chats: [AgentChatRow]
}

struct AgentChatRow: Decodable, Hashable, Identifiable {
    var project: String
    var at: String?
    var status: String?
    var text: String?
    var id: String { project }
}
