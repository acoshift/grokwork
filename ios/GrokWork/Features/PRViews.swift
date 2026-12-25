import SwiftUI

struct ShipView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var boardState = "open"
    @State private var state: LoadState<ShipBoard> = .idle

    var body: some View {
        VStack {
            Picker("State", selection: $boardState) {
                Text("Open").tag("open")
                Text("Draft").tag("draft")
                Text("Merged").tag("merged")
                Text("Closed").tag("closed")
                Text("Failing").tag("failing")
                Text("Team changes").tag("team_changes")
                Text("Needs team review").tag("needs_team_review")
                Text("Team approved").tag("team_approved")
                Text("All").tag("all")
            }
            .pickerStyle(.menu)
            .padding(.horizontal)
            LoadBox(state: state, retry: { Task { await load() } }) { board in
                List {
                    Section {
                        Text("open \(board.open ?? 0) · draft \(board.draft ?? 0) · CI failing \(board.checksFailing ?? 0) · changes requested \(board.changesRequested ?? 0) · approved \(board.approved ?? 0) · merged \(board.merged ?? 0) · closed \(board.closed ?? 0)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Text("\(board.rows.count) shown · \(board.total ?? board.rows.count) tracked")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    ForEach(board.rows) { row in
                        if let owner = row.ghOwner, let repo = row.ghRepo, let number = row.number {
                            NavigationLink(value: Route.pr(owner, repo, number)) {
                                VStack(alignment: .leading) {
                                    Text("#\(number) \(row.displayTitle)")
                                    HStack {
                                        if let project = row.project { Text(project) }
                                        if let state = row.state, !state.isEmpty { StatusChip(text: state) }
                                        if row.isDraft == true { StatusChip(text: "draft") }
                                        if row.checksFailing == true {
                                            StatusChip(text: (row.checks?.isEmpty == false) ? (row.checks ?? "failing") : "failing")
                                        } else if let checks = row.checks, !checks.isEmpty {
                                            Text(checks)
                                        }
                                        if let review = row.review { StatusChip(text: review) }
                                        if let label = row.label, !label.isEmpty { StatusChip(text: label) }
                                        if row.labelManual == true {
                                            Text("manual").font(.caption).foregroundStyle(.secondary)
                                        }
                                        if row.running == true { StatusChip(text: "running") }
                                        if let queue = row.queue, queue > 0 { StatusChip(text: "queue \(queue)") }
                                        if let count = row.sessionCount, count > 1 {
                                            StatusChip(text: "\(count) sessions")
                                        }
                                    }
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    HStack {
                                        if let owner = row.displayOwner { Text(owner) }
                                        if let created = row.createdAt, !created.isEmpty { Text(created) }
                                        if let merge = row.mergeState, !merge.isEmpty { Text(merge) }
                                        if let team = row.teamRollup, !team.isEmpty { Text(team) }
                                        if let summary = row.teamReviewSummary, !summary.isEmpty, summary != "—" {
                                            Text(summary)
                                        }
                                        if row.fromCase == true {
                                            StatusChip(text: (row.casePhase?.isEmpty == false) ? "from case · \(row.casePhase ?? "")" : "from case")
                                        }
                                        if let title = row.caseTitle, !title.isEmpty {
                                            Text(title)
                                        }
                                        if row.imported == true { StatusChip(text: "imported") }
                                    }
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project.map { "\($0) Ship" } ?? "Ship")
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .onChange(of: boardState) { _, _ in Task { await load() } }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            var query = ["state": boardState]
            if let project { query["project"] = project }
            let board: ShipBoard = try await model.get(UserAPI.path("ship"), query: query)
            if silent && query["state"] != boardState { return }
            state = .loaded(board)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct PRDetailView: View {
    @Environment(AppModel.self) private var model
    let owner: String
    let repo: String
    let number: Int
    /// The commit the person opened. A silent refresh may show a newer one, and
    /// a verdict must not land on a commit they have not looked at.
    @State private var seenHead: String?
    @State private var state: LoadState<PRDetail> = .idle
    @State private var comment = ""
    @State private var reviewBody = ""
    @State private var reviewerId = ""
    @State private var reviewNote = ""
    @State private var mirrorReview = true
    @State private var extra = ""
    @State private var modelName = ""
    @State private var forceNew = false
    @State private var threadId = ""
    @State private var mergeMethod = ""
    @State private var updateMethod = "merge"
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { pr in
            List {
                if pr.headSha != seenHead {
                    Button("New commits were pushed. Reload before you review.") { Task { await load() } }
                }
                Section {
                    Text(pr.title ?? "#\(number)").font(.title3)
                    Text("\(pr.state ?? "") · \(pr.headRef ?? "") → \(pr.baseRef ?? "")")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    HStack {
                        if pr.isDraft == true { StatusChip(text: "draft") }
                        if let author = pr.author, !author.isEmpty {
                            Text(author).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    if let adds = pr.additions, let dels = pr.deletions {
                        Text("+\(adds) −\(dels) · \(pr.changedFiles ?? 0) files")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    if let github = pr.githubUrl, let link = URL(string: github) {
                        Link("GitHub", destination: link)
                    }
                    if let checks = pr.checks { Text("Checks \(checks)").font(.caption) }
                    if let review = pr.reviewDecision { Text("Review \(review)").font(.caption) }
                    if let mergeable = pr.mergeable, !mergeable.isEmpty { Text("Mergeable \(mergeable)").font(.caption) }
                    if let merge = pr.mergeStateStatus { Text("Merge state \(merge)").font(.caption) }
                    if let body = pr.body {
                        GitHubBodyView(project: pr.project ?? "", text: body)
                    }
                    if pr.truncated == true {
                        Text("Body truncated.").font(.caption).foregroundStyle(.secondary)
                    }
                    if let pending = pr.pendingReviewRequests, !pending.isEmpty {
                        ForEach(pending) { req in
                            VStack(alignment: .leading) {
                                Text("Reviewer \(req.reviewerLabel)")
                                if !req.fromLabel.isEmpty {
                                    Text("From \(req.fromLabel)")
                                }
                                if let note = req.note, !note.isEmpty {
                                    Text("Note \(note)")
                                }
                                if model.gates?.canTeamReview() == true {
                                    Button("Cancel") { Task { await post("review-requests/cancel", ["requestId": req.id]) } }
                                }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        }
                    }
                    if let job = pr.mergeJob {
                        Text("Merge \(job.status ?? "") \(job.phase ?? "") \(job.error ?? "")")
                            .font(.caption)
                        if let fix = job.fixThreadId, !fix.isEmpty {
                            NavigationLink("Open fix session", value: Route.session(fix))
                        }
                    }
                }
                Section {
                    NavigationLink("Diff", value: Route.prDiff(owner, repo, number))
                }
                if let project = pr.project {
                    actions(pr: pr, project: project)
                }
                Section("Team review") {
                    Text("Grokwork-local verdict. This is not a GitHub approval.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    if let rollup = pr.teamRollup { Text(rollup) }
                    ForEach(pr.teamReviews ?? []) { review in
                        VStack(alignment: .leading, spacing: 4) {
                            Text("\(review.displayReviewer) · \(review.verdict ?? "")")
                            HStack {
                                if let at = review.at, !at.isEmpty { Text(at) }
                                if !review.headShort.isEmpty { Text(review.headShort).font(.caption.monospaced()) }
                                StatusChip(text: review.freshness(currentHead: pr.headSha))
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            if let note = review.body, !note.isEmpty {
                                Text(note).font(.caption)
                            }
                            if let gh = review.ghCommentUrl, let link = URL(string: gh) {
                                Link("GH ↗", destination: link).font(.caption)
                            }
                        }
                    }
                }
                if let comments = pr.comments {
                    Section("Comments") {
                        if let omitted = pr.commentsOmitted, omitted > 0 {
                            Text("\(omitted) older comments omitted")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        ForEach(comments) { c in
                            VStack(alignment: .leading) {
                                HStack {
                                    Text(c.author ?? "").font(.caption)
                                    if let at = c.createdAt, !at.isEmpty {
                                        Text(at).font(.caption).foregroundStyle(.secondary)
                                    }
                                    if let url = c.url, let link = URL(string: url) {
                                        Link("GitHub", destination: link).font(.caption)
                                    }
                                }
                                GitHubBodyView(project: pr.project ?? "", text: c.body ?? "")
                            }
                        }
                    }
                } else if let omitted = pr.commentsOmitted, omitted > 0 {
                    Text("\(omitted) older comments omitted")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                if let sessions = pr.sessions, !sessions.isEmpty {
                    Section("Sessions") {
                        ForEach(sessions) { hit in
                            NavigationLink(value: Route.session(hit.sessionId)) {
                                BoundSessionTableRow(hit: hit, showKind: true)
                            }
                        }
                    }
                }
                if let error { Text(error).foregroundStyle(.red) }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("#\(number)")
        .task { await load() }
        .autoRefresh(every: 30) { await load(silent: true) }
    }

    @ViewBuilder
    private func actions(pr: PRDetail, project: String) -> some View {
        if model.gates?.canGitHubWrite(project) == true {
            Section("GitHub") {
                TextField("Comment", text: $comment, axis: .vertical)
                Button("Comment") { Task { await post("comments", ["body": comment]) } }
                if PRWriteGate.isOpen(pr.state) {
                    ConfirmButton(title: "Close PR", message: "Close this pull request?") {
                        Task { await post("close") }
                    }
                }
                Picker("Update method", selection: $updateMethod) {
                    Text("Merge base into branch").tag("merge")
                    Text("Rebase onto base").tag("rebase")
                }
                Button("Update branch") { Task { await post("update-branch", UpdateBranchPost.body(method: updateMethod, expectedHead: seenHead)) } }
                if PRWriteGate.isOpen(pr.state) {
                    TextField("GitHub review body", text: $reviewBody, axis: .vertical)
                    ConfirmButton(title: "Approve on GitHub", message: "This files a real GitHub approval as the host gh user.", role: nil) {
                        Task { await post("github-reviews", ["verdict": "approve", "body": reviewBody]) }
                    }
                    Button("Request changes on GitHub") {
                        Task { await post("github-reviews", ["verdict": "request-changes", "body": reviewBody]) }
                    }
                    Button("Comment review on GitHub") {
                        Task { await post("github-reviews", ["verdict": "comment", "body": reviewBody]) }
                    }
                }
            }
        }
        if model.gates?.canTeamReview() == true, PRWriteGate.isOpen(pr.state) {
            Section("Team review actions") {
                TextField("Team review message", text: $reviewBody, axis: .vertical)
                Button("Team approve") { Task { await post("reviews", teamReviewBody("approve")) } }
                Button("Team request changes") { Task { await post("reviews", teamReviewBody("changes_requested")) } }
                Button("Comment only") { Task { await post("reviews", teamReviewBody("commented")) } }
                if model.gates?.canMirrorTeamReview() == true {
                    Toggle("Mirror to GitHub as a PR comment", isOn: $mirrorReview)
                }
                TextField("Reviewer id", text: $reviewerId)
                TextField("Note (optional)", text: $reviewNote)
                Button("Request review") { Task { await post("review-requests", TeamReviewPost.requestBody(reviewerId: reviewerId, note: reviewNote, headSha: seenHead)) } }
            }
        }
        if model.gates?.canStart(project) == true {
            Section("Sessions") {
                DispatchFields(project: project, kind: .review, extra: $extra, modelName: $modelName, forceNew: $forceNew, canShip: model.gates?.canShip(project) == true)
                ReusePicker(sessions: ReusePick.pickerSessions(fixHits: pr.fixHits, sessions: pr.sessions), threadId: $threadId, forceNew: $forceNew)
                Button("Address CI") { Task { await start("address-ci") } }
                Button("Address review") { Task { await start("address-review") } }
                Button("Review in new session") { Task { await start("agent-review") } }
                Button("Resolve conflicts") { Task { await start("resolve-conflicts") } }
                NavigationLink("Ask about this PR", value: Route.prAsk(project, owner, repo, number))
            }
        }
        if model.gates?.canMerge(project) == true, PRWriteGate.isOpen(pr.state) {
            Section("Merge") {
                TextField("Method (optional)", text: $mergeMethod)
                ConfirmButton(title: "Merge", message: "Start the same background merge job as the web button?", role: nil) {
                    Task { await post("merge", mergeMethod.isEmpty ? [:] : ["method": mergeMethod]) }
                }
            }
        }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            let pr: PRDetail = try await model.get(UserAPI.path("prs", owner, repo, String(number)))
            if threadId.isEmpty { threadId = ReusePick.defaultThreadId(ReusePick.pickerSessions(fixHits: pr.fixHits, sessions: pr.sessions)) }
            if !silent { seenHead = pr.headSha }
            state = .loaded(pr)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func teamReviewBody(_ verdict: String) -> [String: Any] {
        let mirror: Bool? = model.gates?.canMirrorTeamReview() == true ? mirrorReview : nil
        return TeamReviewPost.verdictBody(verdict: verdict, text: reviewBody, mirror: mirror, headSha: seenHead)
    }

    private func post(_ suffix: String, _ body: [String: Any] = [:]) async {
        if ["close", "reviews", "github-reviews", "merge", "review-requests"].contains(suffix),
           case .loaded(let pr) = state, !PRWriteGate.isOpen(pr.state) {
            return
        }
        do {
            let parts = suffix.split(separator: "/").map(String.init)
            var pathParts = ["prs", owner, repo, String(number)]
            pathParts.append(contentsOf: parts)
            _ = try await model.post(UserAPI.path(pathParts.joined(separator: "/")), body: body) as JSONValue
            comment = ""
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func start(_ suffix: String) async {
        do {
            let project = {
                if case .loaded(let pr) = state { return pr.project ?? "" }
                return ""
            }()
            let body = DispatchBody.build(extra: extra, model: modelName, forceNew: forceNew, canShip: model.gates?.canShip(project) == true, threadId: threadId)
            let result: StartResult = try await model.post(UserAPI.path("prs", owner, repo, String(number), suffix), body: body)
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
        }
    }
}
