import SwiftUI

struct ShipView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var boardState = "open"
    @State private var state: LoadState<ShipBoard> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { board in
            List {
                ForEach(board.rows) { row in
                    if let owner = row.ghOwner, let repo = row.ghRepo, let number = row.number {
                        NavigationLink(value: Route.pr(owner, repo, number)) {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(row.displayTitle).lineLimit(2)
                                MetaRow {
                                    Text("#\(number)").font(.caption.monospaced())
                                    if let project = row.project { Text(project) }
                                    if let state = row.state, !state.isEmpty { StatusChip(text: state) }
                                    if row.isDraft == true { StatusChip(text: "draft") }
                                    if row.checksFailing == true {
                                        StatusChip(text: (row.checks?.isEmpty == false) ? (row.checks ?? "failing") : "failing")
                                    } else if let checks = row.checks, !checks.isEmpty {
                                        Text(checks)
                                    }
                                    if let review = row.review, !review.isEmpty, review != "none" { StatusChip(text: review) }
                                    if let label = row.label, !label.isEmpty, label != row.state?.lowercased() { StatusChip(text: label) }
                                    if row.running == true { StatusChip(text: "running") }
                                    if let queue = row.queue, queue > 0 { StatusChip(text: "queue \(queue)") }
                                    if let count = row.sessionCount, count > 1 {
                                        StatusChip(text: "\(count) sessions")
                                    }
                                }
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                MetaRow {
                                    if let owner = row.displayOwner { Text(owner) }
                                    if let created = row.createdAt, !created.isEmpty { Text(DisplayDate.text(created)) }
                                    if let merge = row.mergeState, !merge.isEmpty { Text("Merge: \(StatusStyle.label(merge).lowercased())") }
                                    if let team = row.teamRollup, !team.isEmpty, team != "none" { Text("Team: \(StatusStyle.label(team).lowercased())") }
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
            .overlay {
                if board.rows.isEmpty { ContentUnavailableView("No pull requests", systemImage: "arrow.triangle.pull") }
            }
        }
        .clearsFloatingTabBar()
        .navigationSubtitle([project ?? "", shownStates.first { $0.0 == boardState }?.1 ?? ""].filter { !$0.isEmpty }.joined(separator: " · "))
        .refreshable { await load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: boardState != "open") {
                    Picker("State", selection: $boardState) {
                        ForEach(shownStates, id: \.0) { Text($0.1).tag($0.0) }
                    }
                }
            }
        }
        .navigationTitle("Ship")
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .onChange(of: boardState) { _, _ in Task { await load() } }
    }

    /// Each choice with its count, where the board sends one.
    private var shownStates: [(String, String)] {
        var board: ShipBoard?
        if case .loaded(let value) = state { board = value }
        func name(_ label: String, _ count: Int?) -> String { count.map { "\(label) (\($0))" } ?? label }
        return [
            ("open", name("Open", board?.open)),
            ("draft", name("Draft", board?.draft)),
            ("failing", name("CI failing", board?.checksFailing)),
            ("needs_team_review", "Needs team review"),
            ("team_changes", "Team changes"),
            ("team_approved", "Team approved"),
            ("merged", name("Merged", board?.merged)),
            ("closed", name("Closed", board?.closed)),
            ("all", "All"),
        ]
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
                    Button { Task { await load() } } label: { Label("New commits were pushed. Reload before you review.", systemImage: "arrow.clockwise") }
                }
                Section {
                    Text(pr.title ?? "#\(number)").font(.title3.weight(.semibold))
                    MetaRow {
                        if let state = pr.state, !state.isEmpty { StatusChip(text: state) }
                        if pr.isDraft == true { StatusChip(text: "draft") }
                        if let author = pr.author, !author.isEmpty {
                            Text(author).font(.caption).foregroundStyle(.secondary)
                        }
                        Text("\(pr.headRef ?? "") → \(pr.baseRef ?? "")").font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                    if let checks = pr.checks, !checks.isEmpty { LabeledContent("Checks", value: checks) }
                    if let review = pr.reviewDecision, !review.isEmpty { LabeledContent("Review") { StatusChip(text: review) } }
                    if let mergeable = pr.mergeable, !mergeable.isEmpty { LabeledContent("Mergeable", value: StatusStyle.label(mergeable)) }
                    if let merge = pr.mergeStateStatus, !merge.isEmpty { LabeledContent("Merge state", value: StatusStyle.label(merge)) }
                }
                Section {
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
                                    Button("Cancel request") { Task { await post("review-requests/cancel", ["requestId": req.id]) } }
                                }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        }
                    }
                    // A finished merge needs no line: the state above says Merged.
                    if let job = pr.mergeJob, job.status != "merged" {
                        Text([job.phase ?? job.status, job.error].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ". "))
                            .font(.caption)
                        if let fix = job.fixThreadId, !fix.isEmpty {
                            NavigationLink("Open fix session", value: Route.session(fix))
                        }
                    }
                }
                Section {
                    NavigationLink(value: Route.prDiff(owner, repo, number)) {
                        LabeledContent {
                            if let adds = pr.additions, let dels = pr.deletions {
                                Text("\(Text("+\(adds)").foregroundStyle(.green)) \(Text("−\(dels)").foregroundStyle(.red))").font(.subheadline.monospacedDigit())
                            }
                        } label: {
                            Label(pr.changedFiles.map { "\($0) changed file\($0 == 1 ? "" : "s")" } ?? "Changes", systemImage: "plus.forwardslash.minus")
                        }
                    }
                    if let project = pr.project, model.gates?.canStart(project) == true {
                        RouteRow("Ask about this PR", "questionmark.bubble", .prAsk(project, owner, repo, number))
                    }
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
                                if let at = review.at, !at.isEmpty { Text(DisplayDate.text(at)) }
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
                                        Text(DisplayDate.text(at)).font(.caption).foregroundStyle(.secondary)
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
        .navigationSubtitle("\(owner)/\(repo)")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .toolbar {
            if case .loaded(let pr) = state, let github = pr.githubUrl, let link = URL(string: github) {
                ToolbarItem(placement: .topBarTrailing) { ShareLink(item: link) }
                ToolbarItem(placement: .topBarTrailing) {
                    Link(destination: link) { Label("Open on GitHub", systemImage: "safari") }
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 30) { await load(silent: true) }
    }

    @ViewBuilder
    private func actions(pr: PRDetail, project: String) -> some View {
        if model.gates?.canGitHubWrite(project) == true {
            Section("GitHub") {
                TextField("Comment", text: $comment, axis: .vertical)
                Button { Task { await post("comments", ["body": comment]) } } label: { Label("Comment", systemImage: "text.bubble") }
                if PRWriteGate.isOpen(pr.state) {
                    ConfirmButton(title: "Close PR", message: "Close this pull request?", icon: "xmark.circle") {
                        Task { await post("close") }
                    }
                }
                Picker("Update method", selection: $updateMethod) {
                    Text("Merge base into branch").tag("merge")
                    Text("Rebase onto base").tag("rebase")
                }
                Button { Task { await post("update-branch", UpdateBranchPost.body(method: updateMethod, expectedHead: seenHead)) } } label: { Label("Update branch", systemImage: "arrow.triangle.2.circlepath") }
            }
            if PRWriteGate.isOpen(pr.state) {
                Section("GitHub review") {
                    TextField("GitHub review body", text: $reviewBody, axis: .vertical)
                    ConfirmButton(title: "Approve on GitHub", message: "This files a real GitHub approval as the host gh user.", role: nil, icon: "checkmark.seal") {
                        Task { await post("github-reviews", ["verdict": "approve", "body": reviewBody]) }
                    }
                    Button {
                        Task { await post("github-reviews", ["verdict": "request-changes", "body": reviewBody]) }
                    } label: {
                        Label("Request changes on GitHub", systemImage: "exclamationmark.bubble")
                    }
                    Button {
                        Task { await post("github-reviews", ["verdict": "comment", "body": reviewBody]) }
                    } label: {
                        Label("Comment on GitHub", systemImage: "text.bubble")
                    }
                }
            }
        }
        if model.gates?.canTeamReview() == true, PRWriteGate.isOpen(pr.state) {
            Section("Team review actions") {
                TextField("Team review message", text: $reviewBody, axis: .vertical)
                Button { Task { await post("reviews", teamReviewBody("approve")) } } label: { Label("Team approve", systemImage: "hand.thumbsup") }
                Button { Task { await post("reviews", teamReviewBody("changes_requested")) } } label: { Label("Team request changes", systemImage: "exclamationmark.bubble") }
                Button { Task { await post("reviews", teamReviewBody("commented")) } } label: { Label("Comment only", systemImage: "text.bubble") }
                if model.gates?.canMirrorTeamReview() == true {
                    Toggle("Mirror to GitHub as a PR comment", isOn: $mirrorReview)
                }
            }
            Section("Request a team review") {
                TextField("Reviewer id", text: $reviewerId)
                TextField("Note (optional)", text: $reviewNote)
                Button { Task { await post("review-requests", TeamReviewPost.requestBody(reviewerId: reviewerId, note: reviewNote, headSha: seenHead)) } } label: { Label("Request review", systemImage: "person.badge.plus") }
            }
        }
        if model.gates?.canStart(project) == true {
            Section("Start a session") {
                DispatchFields(project: project, kind: .review, extra: $extra, modelName: $modelName, forceNew: $forceNew, canShip: model.gates?.canShip(project) == true)
                ReusePicker(sessions: ReusePick.pickerSessions(fixHits: pr.fixHits, sessions: pr.sessions), threadId: $threadId, forceNew: $forceNew)
                Button { Task { await start("address-ci") } } label: { Label("Address CI", systemImage: "wrench.and.screwdriver") }
                Button { Task { await start("address-review") } } label: { Label("Address review", systemImage: "bubble.left.and.exclamationmark.bubble.right") }
                Button { Task { await start("agent-review") } } label: { Label("Review in new session", systemImage: "eye") }
                Button { Task { await start("resolve-conflicts") } } label: { Label("Resolve conflicts", systemImage: "arrow.triangle.merge") }
            }
        }
        if model.gates?.canMerge(project) == true, PRWriteGate.isOpen(pr.state) {
            Section("Merge") {
                Picker("Method", selection: $mergeMethod) {
                    Text("Default").tag("")
                    Text("Merge commit").tag("merge")
                    Text("Squash").tag("squash")
                    Text("Rebase").tag("rebase")
                }
                ConfirmButton(title: "Merge", message: "grokwork waits for checks, fixes failures or conflicts, then merges. It runs in the background.", role: nil, icon: "arrow.triangle.merge") {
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
