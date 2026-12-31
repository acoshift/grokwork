import SwiftUI

struct ShipView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var boardState: String
    @State private var state: LoadState<ShipBoard> = .idle

    init(project: String?, show: String = "open") {
        self.project = project
        _boardState = State(initialValue: show)
    }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { board in
            List {
                ForEach(board.rows) { row in
                    if let owner = row.ghOwner, let repo = row.ghRepo, let number = row.number {
                        NavigationLink(value: Route.pr(owner, repo, number)) {
                            RecordRow(
                                title: row.displayTitle,
                                states: [
                                    row.mergeJob != nil ? "merging" : nil,
                                    row.running == true ? "running" : nil,
                                    row.checksFailing == true ? "CI failing" : nil,
                                    row.isDraft == true ? "draft" : row.state,
                                    row.review == "none" ? nil : row.review,
                                    (row.queue ?? 0) > 0 ? "\(row.queue ?? 0) queued" : nil,
                                ],
                                facts: [
                                    "#\(number)",
                                    project == nil ? row.project : nil,
                                    row.displayOwner,
                                    row.createdAt.map { DisplayDate.text($0) },
                                    row.teamRollup.flatMap { $0.isEmpty || $0 == "none" ? nil : "Team: \(StatusStyle.label($0).lowercased())" },
                                    row.fromCase == true ? "from a case" : nil,
                                    row.imported == true ? "imported" : nil,
                                    (row.sessionCount ?? 0) > 1 ? "\(row.sessionCount ?? 0) sessions" : nil,
                                ]
                            )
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
        .navigationTitle("Pull requests")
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
            ("ready", name("Ready to merge", board?.ready)),
            ("draft", name("Draft", board?.draft)),
            ("failing", name("CI failing", board?.checksFailing)),
            ("needs_team_review", "Needs team review"),
            ("team_changes", "Team changes"),
            ("team_approved", "Team approved"),
            ("old", name("Old", board?.old)),
            ("merged", name("Merged", board?.merged)),
            ("closed", name("Closed", board?.closed)),
            ("all", "All"),
        ]
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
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
    @State private var sheet: PRAction?
    @State private var confirmingClose = false
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { pr in
            List {
                if pr.headSha != seenHead {
                    Button { Task { await load() } } label: { Label("New commits were pushed. Reload before you review.", systemImage: "arrow.clockwise") }
                }
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(pr.title ?? "#\(number)").font(.title3.weight(.semibold))
                        Text(FactLine.text(states: [pr.isDraft == true ? "draft" : pr.state], facts: [pr.author])).font(.footnote).foregroundStyle(.secondary)
                        Text("\(pr.headRef ?? "") → \(pr.baseRef ?? "")").font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                    mergeJob(pr)
                }
                if PRWriteGate.isOpen(pr.state) {
                    Section("Ready to merge?") {
                        ForEach(PRReadiness.rows(pr)) { ReadinessRow(row: $0) }
                    }
                }
                quickReview(pr)
                if let checks = pr.serverChecks, let project = pr.project {
                    PRServerChecksSection(
                        checks: checks,
                        project: project,
                        owner: owner,
                        repo: repo,
                        number: number,
                        open: PRWriteGate.isOpen(pr.state)
                    ) { await load(silent: true) }
                }
                Section {
                    NavigationLink(value: Route.prDiff(owner, repo, number)) {
                        LabeledContent {
                            if let adds = pr.additions, let dels = pr.deletions {
                                Text("\(Text("+\(adds)").foregroundStyle(StatusStyle.ink("done"))) \(Text("−\(dels)").foregroundStyle(StatusStyle.ink("failed")))").font(.subheadline.monospacedDigit())
                            }
                        } label: {
                            Label(pr.changedFiles.map { "\($0) changed file\($0 == 1 ? "" : "s")" } ?? "Changes", systemImage: "plus.forwardslash.minus")
                        }
                    }
                    if let project = pr.project, model.gates?.canStart(project) == true {
                        RouteRow("Ask about this PR", "questionmark.bubble", .prAsk(project, owner, repo, number))
                    }
                }
                if let body = pr.body, !body.isEmpty {
                    Section {
                        GitHubBodyView(project: pr.project ?? "", text: body)
                    } header: {
                        Text("Description")
                    } footer: {
                        if pr.truncated == true { Text("The rest is on GitHub.") }
                    }
                }
                teamReviews(pr)
                comments(pr)
                BoundSessionsSection(sessions: pr.sessions, showKind: true)
            }
            .safeAreaBar(edge: .bottom, spacing: 0) { bar(pr) }
            .sheet(item: $sheet) { action in sheetView(action, pr: pr) }
            .confirmationDialog("Close this pull request?", isPresented: $confirmingClose, titleVisibility: .visible) {
                Button("Close pull request", role: .destructive) { Task { await perform("close") } }
            }
        }
        .navigationTitle("#\(number)")
        .navigationSubtitle("\(owner)/\(repo)")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .toolbar {
            if case .loaded(let pr) = state {
                ToolbarItem(placement: .topBarTrailing) { menu(pr) }
            }
        }
        .task { await load() }
        .autoRefresh(every: 30) { await load(silent: true) }
    }

    // MARK: Content

    @ViewBuilder
    private func mergeJob(_ pr: PRDetail) -> some View {
        // A finished merge needs no line: the state above says Merged.
        if let job = pr.mergeJob, job.status != "merged" {
            let text = [job.phase ?? job.status, job.error].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ". ")
            if !text.isEmpty {
                Label(text, systemImage: job.error?.isEmpty == false ? "exclamationmark.triangle" : "arrow.triangle.merge")
                    .font(.subheadline)
                    .foregroundStyle(job.error?.isEmpty == false ? Color.red : Color.primary)
            }
            if let fix = job.fixThreadId, !fix.isEmpty {
                RouteRow("Open the fix session", "wrench.and.screwdriver", .session(fix))
            }
            if job.isActive, job.status != "merging", let project = pr.project, model.gates?.canMerge(project) == true {
                Button("Stop merging", systemImage: "xmark") { Task { await perform("merge/cancel") } }
            }
        }
    }

    @ViewBuilder
    private func quickReview(_ pr: PRDetail) -> some View {
        let canRun = pr.quickReview?.canRun == true && pr.project.map { model.gates?.canStart($0) == true } ?? false
        if let review = pr.quickReview, review.running == true || review.headSha != nil || review.error != nil || canRun {
            Section {
                if let error = review.error, review.running != true {
                    Label("The last one failed. \(error)", systemImage: "exclamationmark.triangle").font(.subheadline)
                }
                if let summary = review.summary {
                    let count = review.findings?.count ?? 0
                    RecordRow(
                        title: summary,
                        states: [count == 0 ? "no findings" : "\(count) finding\(count == 1 ? "" : "s")", review.old == true ? "older commit" : nil],
                        facts: [review.at.map { DisplayDate.text($0) }]
                    )
                }
                if review.deep == true {
                    Label("Consider a deep review", systemImage: "eye.trianglebadge.exclamationmark").font(.subheadline)
                }
                ForEach(Array((review.findings ?? []).enumerated()), id: \.offset) { _, finding in
                    RecordRow(
                        title: finding.title ?? "",
                        detail: finding.detail,
                        states: [finding.severity],
                        facts: [finding.file.flatMap { $0.isEmpty ? nil : (finding.line ?? 0) > 0 ? "\($0):\(finding.line ?? 0)" : $0 }]
                    )
                }
                ForEach(Array((review.check ?? []).enumerated()), id: \.offset) { _, text in
                    Label(text, systemImage: "checkmark.circle").font(.subheadline)
                }
                if review.running != true, review.findings?.isEmpty == false {
                    if let session = review.fixSession, !session.isEmpty {
                        RouteRow("Open the fix session", "wrench.and.screwdriver", .session(session))
                    } else if review.old != true, PRWriteGate.isOpen(pr.state), let project = pr.project, model.gates?.canStart(project) == true {
                        Button("Fix findings", systemImage: "wrench.and.screwdriver") { Task { await fixFindings() } }
                    }
                }
                if review.running == true {
                    Label("A small model is reading the changes", systemImage: "hourglass").foregroundStyle(.secondary)
                } else if canRun {
                    Button(review.headSha == nil ? "Run quick review" : "Run again", systemImage: "arrow.clockwise") { Task { await perform("quick-review") } }
                }
            } header: {
                Text("Quick review")
            } footer: {
                if let by = review.model { Text("By \(by), from the changed lines only. It can be wrong, and it does not block the merge.") }
            }
        }
    }

    @ViewBuilder
    private func teamReviews(_ pr: PRDetail) -> some View {
        let reviews = pr.teamReviews ?? [], pending = pr.pendingReviewRequests ?? []
        if !reviews.isEmpty || !pending.isEmpty {
            Section {
                ForEach(pending) { request in
                    RecordRow(
                        title: request.reviewerLabel,
                        detail: request.note,
                        states: ["pending"],
                        facts: [request.fromLabel.isEmpty ? nil : "asked by \(request.fromLabel)"]
                    )
                    .swipeActions {
                        if model.gates?.canTeamReview() == true {
                            Button("Cancel request", role: .destructive) { Task { await perform("review-requests/cancel", ["requestId": request.id]) } }
                        }
                    }
                    .contextMenu {
                        if model.gates?.canTeamReview() == true {
                            Button("Cancel request", systemImage: "xmark", role: .destructive) { Task { await perform("review-requests/cancel", ["requestId": request.id]) } }
                        }
                    }
                }
                ForEach(reviews) { review in
                    VStack(alignment: .leading, spacing: 4) {
                        RecordRow(
                            title: review.displayReviewer,
                            detail: review.body,
                            states: [review.verdict, review.freshness(currentHead: pr.headSha) == "fresh" ? nil : "on an older commit"],
                            facts: [review.at.map { DisplayDate.text($0) }, review.headShort]
                        )
                        if let url = review.ghCommentUrl, let link = URL(string: url) {
                            Link("Comment on GitHub", destination: link).font(.footnote).padding(.leading, 34)
                        }
                    }
                }
            } header: {
                Text("Team review")
            } footer: {
                Text("Team reviews stay in Grok Work. They are not GitHub approvals.")
            }
        }
    }

    @ViewBuilder
    private func comments(_ pr: PRDetail) -> some View {
        let comments = pr.comments ?? [], omitted = pr.commentsOmitted ?? 0
        if !comments.isEmpty || omitted > 0 {
            Section {
                ForEach(comments) { c in
                    VStack(alignment: .leading, spacing: 6) {
                        HStack {
                            Text(FactLine.text(facts: [c.author, c.createdAt.map { DisplayDate.text($0) }])).font(.footnote).foregroundStyle(.secondary)
                            Spacer()
                            if let url = c.url, let link = URL(string: url) {
                                Link(destination: link) { Image(systemName: "arrow.up.right.square") }
                                    .font(.footnote)
                                    .accessibilityLabel("Open comment on GitHub")
                            }
                        }
                        GitHubBodyView(project: pr.project ?? "", text: c.body ?? "")
                    }
                }
            } header: {
                Text("Comments")
            } footer: {
                if omitted > 0 { Text("\(omitted) older comments are on GitHub.") }
            }
        }
    }

    // MARK: Actions

    @ViewBuilder
    private func bar(_ pr: PRDetail) -> some View {
        if let project = pr.project {
            let open = PRWriteGate.isOpen(pr.state)
            let github = model.gates?.canGitHubWrite(project) == true
            let team = model.gates?.canTeamReview() == true
            let start = model.gates?.canStart(project) == true
            let merge = model.gates?.canMerge(project) == true
            if (open && (github || team || merge)) || PRWriteGate.showDeepReview(canStart: start) {
                ActionBar {
                    if open, github || team {
                        Menu {
                            if team {
                                Section("Stays in Grok Work") {
                                    Button("Team review", systemImage: "person.2") { sheet = .teamReview }
                                    Button("Ask someone to review", systemImage: "person.badge.plus") { sheet = .requestReview }
                                }
                            }
                            if github {
                                Section("Counts on GitHub") {
                                    Button("GitHub review", systemImage: "checkmark.seal") { sheet = .githubReview }
                                }
                            }
                        } label: {
                            BarLabel(title: "Review", icon: "checkmark.seal")
                        }
                        .menuOrder(.fixed)
                        .buttonStyle(.glass)
                    }
                    if PRWriteGate.showDeepReview(canStart: start) {
                        Menu {
                            if PRWriteGate.showOpenAgentAction(canStart: start, state: pr.state) {
                                Button("Fix failing checks", systemImage: "wrench.and.screwdriver") { sheet = .addressCI }
                                Button("Address review comments", systemImage: "bubble.left.and.exclamationmark.bubble.right") { sheet = .addressReview }
                                Button("Resolve conflicts", systemImage: "arrow.triangle.merge") { sheet = .resolveConflicts }
                            }
                            Button("Deep review by an agent", systemImage: "eye") { sheet = .agentReview }
                        } label: {
                            BarLabel(title: "Agent", icon: "sparkles")
                        }
                        .menuOrder(.fixed)
                        .buttonStyle(.glass)
                    }
                    if open, merge {
                        BarButton(title: "Merge", icon: "arrow.triangle.merge", main: true) { sheet = .merge }
                            .disabled(pr.mergeJob?.isActive == true)
                    }
                }
            }
        }
    }

    private func menu(_ pr: PRDetail) -> some View {
        Menu {
            if let github = pr.githubUrl, let link = URL(string: github) {
                Section {
                    Link(destination: link) { Label("Open on GitHub", systemImage: "safari") }
                    ShareLink(item: link)
                }
            }
            if let project = pr.project, model.gates?.canGitHubWrite(project) == true {
                Section {
                    Button("Comment", systemImage: "text.bubble") { sheet = .comment }
                    if PRWriteGate.isOpen(pr.state) {
                        Button("Update branch", systemImage: "arrow.triangle.2.circlepath") { sheet = .updateBranch }
                    }
                }
                if PRWriteGate.isOpen(pr.state) {
                    Section { Button("Close pull request", systemImage: "xmark.circle", role: .destructive) { confirmingClose = true } }
                }
            }
        } label: {
            Label("Pull request actions", systemImage: "ellipsis")
        }
        .menuOrder(.fixed)
    }

    @ViewBuilder
    private func sheetView(_ action: PRAction, pr: PRDetail) -> some View {
        let project = pr.project ?? ""
        let reusable = ReusePick.pickerSessions(fixHits: pr.fixHits, sessions: pr.sessions)
        switch action {
        case .comment:
            PRCommentSheet { try await post("comments", ["body": $0]) }
        case .teamReview:
            TeamReviewSheet(canMirror: pr.project.map { model.gates?.canGitHubWrite($0) == true } ?? false) { verdict, text, mirror in
                try await post("reviews", TeamReviewPost.verdictBody(verdict: verdict, text: text, mirror: mirror, headSha: seenHead))
            }
        case .githubReview:
            GitHubReviewSheet { try await post("github-reviews", ["verdict": $0, "body": $1]) }
        case .requestReview:
            RequestReviewSheet(reviewers: pr.reviewers) { id, note in
                try await post("review-requests", TeamReviewPost.requestBody(reviewerId: id, note: note, headSha: seenHead))
            }
        case .updateBranch:
            UpdateBranchSheet { try await post("update-branch", UpdateBranchPost.body(method: $0, expectedHead: seenHead)) }
        case .merge:
            MergeSheet(blockers: PRReadiness.blockers(pr), preferred: pr.mergeMethod ?? "") {
                try await post("merge", $0.isEmpty ? [:] : ["method": $0])
            }
        case .addressCI:
            DispatchSheet("Fix failing checks", project: project, kind: .review, sessions: reusable) { try await start("address-ci", $0) }
        case .addressReview:
            DispatchSheet("Address review", project: project, kind: .review, sessions: reusable) { try await start("address-review", $0) }
        case .resolveConflicts:
            DispatchSheet("Resolve conflicts", project: project, kind: .review, sessions: reusable) { try await start("resolve-conflicts", $0) }
        case .agentReview:
            DispatchSheet("Deep review", project: project, kind: .review, note: "The agent reads the changes in a new session and posts its findings as one comment on GitHub.") { try await start("agent-review", $0) }
        }
    }

    // MARK: Requests

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let pr: PRDetail = try await model.get(UserAPI.path("prs", owner, repo, String(number)))
            if !silent { seenHead = pr.headSha }
            state = .loaded(pr)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func path(_ suffix: String) -> String {
        UserAPI.path("prs", owner, repo, String(number)) + "/" + suffix
    }

    private func post(_ suffix: String, _ body: [String: Any] = [:]) async throws {
        _ = try await model.post(path(suffix), body: body) as JSONValue
        error = nil
        // Silent, so a commit that arrived meanwhile still asks for a reload.
        await load(silent: true)
    }

    private func perform(_ suffix: String, _ body: [String: Any] = [:]) async {
        do {
            try await post(suffix, body)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func fixFindings() async {
        do {
            let result = try await start("fix-findings", [:])
            error = nil
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func start(_ suffix: String, _ body: [String: Any]) async throws -> StartResult {
        try await model.post(path(suffix), body: body)
    }
}

enum PRAction: String, Identifiable {
    case comment, teamReview, githubReview, requestReview, updateBranch, merge
    case addressCI, addressReview, resolveConflicts, agentReview
    var id: String { rawValue }
}

extension MergeJob {
    var isActive: Bool {
        !["", "merged", "failed", "cancelled"].contains(status ?? "")
    }
}

/// What stands between a pull request and its merge, in words.
enum PRReadiness {
    struct Row: Identifiable, Equatable {
        var name: String
        var text: String
        var tone: StatusStyle.Tone
        var id: String { name }
    }

    static func rows(_ pr: PRDetail) -> [Row] {
        var out: [Row] = []
        let checks = (pr.checks ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !checks.isEmpty {
            let tone: StatusStyle.Tone = checks.contains("✗") || checks.lowercased().contains("fail") ? .bad
                : checks.contains("✓") && !checks.lowercased().contains("pending") ? .good : .warning
            out.append(Row(name: "Checks", text: words(checks), tone: tone))
        }
        switch (pr.reviewDecision ?? "").uppercased() {
        case "APPROVED": out.append(Row(name: "GitHub review", text: "Approved", tone: .good))
        case "CHANGES_REQUESTED": out.append(Row(name: "GitHub review", text: "Changes requested", tone: .bad))
        case "REVIEW_REQUIRED": out.append(Row(name: "GitHub review", text: "Required", tone: .warning))
        default: break
        }
        switch (pr.mergeable ?? "").uppercased() {
        case "MERGEABLE": out.append(Row(name: "Conflicts", text: "None", tone: .good))
        case "CONFLICTING": out.append(Row(name: "Conflicts", text: "Needs a resolution", tone: .bad))
        default: break
        }
        if (pr.mergeStateStatus ?? "").uppercased() == "BEHIND" {
            out.append(Row(name: "Branch", text: "Behind \(pr.baseRef ?? "the base")", tone: .warning))
        }
        if let team = pr.teamRollup, !team.isEmpty, team != "none" {
            out.append(Row(name: "Team review", text: StatusStyle.label(team), tone: StatusStyle.tone(team)))
        }
        if pr.isDraft == true { out.append(Row(name: "Draft", text: "Not ready for review", tone: .warning)) }
        return out.isEmpty ? [Row(name: "Status", text: "GitHub has not reported any yet", tone: .neutral)] : out
    }

    static func blockers(_ pr: PRDetail) -> [Row] { rows(pr).filter { $0.tone == .bad } }

    /// "✓ 4 · ✗ 1" is what the host sends.
    private static func words(_ checks: String) -> String {
        checks.split(separator: "·").map { part in
            let text = part.trimmingCharacters(in: .whitespaces)
            if text.hasPrefix("✓") { return text.dropFirst().trimmingCharacters(in: .whitespaces) + " passed" }
            if text.hasPrefix("✗") { return text.dropFirst().trimmingCharacters(in: .whitespaces) + " failed" }
            return text
        }
        .filter { !$0.isEmpty }
        .joined(separator: ", ")
    }
}

struct ReadinessRow: View {
    let row: PRReadiness.Row

    var body: some View {
        LabeledContent {
            Text(row.text).multilineTextAlignment(.trailing)
        } label: {
            Label {
                Text(row.name)
            } icon: {
                Image(systemName: icon).foregroundStyle(color)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var icon: String {
        switch row.tone {
        case .good: "checkmark.circle.fill"
        case .bad: "xmark.circle.fill"
        case .warning, .active: "clock.fill"
        case .merged, .neutral: "circle"
        }
    }

    private var color: Color {
        switch row.tone {
        case .good: .green
        case .bad: .red
        case .warning, .active: .orange
        case .merged, .neutral: .secondary
        }
    }
}

// MARK: Sheets

private struct PRCommentSheet: View {
    let send: (String) async throws -> Void
    @State private var text = ""

    var body: some View {
        FormSheet(title: "Comment", confirm: "Post", note: "Posted on GitHub.", disabled: text.isBlank) {
            try await send(text)
        } fields: {
            TextField("Comment", text: $text, axis: .vertical).lineLimit(4...14)
        }
    }
}

private struct TeamReviewSheet: View {
    let canMirror: Bool
    let send: (String, String, Bool?) async throws -> Void
    @State private var verdict = "approve"
    @State private var text = ""
    @State private var mirror = true

    var body: some View {
        FormSheet(title: "Team review", confirm: "Submit", note: "For your team in Grok Work. This is not a GitHub approval and does not count for branch protection.") {
            try await send(verdict, text, canMirror ? mirror : nil)
        } fields: {
            Picker("Verdict", selection: $verdict) {
                Text("Approve").tag("approve")
                Text("Request changes").tag("changes_requested")
                Text("Comment only").tag("commented")
            }
            TextField("Message", text: $text, axis: .vertical).lineLimit(4...12)
            if canMirror { Toggle("Also post it as a PR comment", isOn: $mirror) }
        }
    }
}

private struct GitHubReviewSheet: View {
    let send: (String, String) async throws -> Void
    @State private var verdict = "comment"
    @State private var text = ""

    var body: some View {
        FormSheet(
            title: "GitHub review", confirm: verdict == "approve" ? "Approve" : "Submit",
            note: verdict == "approve"
                ? "This files a real GitHub approval as the host’s GitHub user. It can be the last thing a merge waits for."
                : "This files a real GitHub review as the host’s GitHub user. It needs a message.",
            // GitHub refuses the other two without one.
            disabled: verdict != "approve" && text.isBlank
        ) {
            try await send(verdict, text)
        } fields: {
            Picker("Verdict", selection: $verdict) {
                Text("Comment").tag("comment")
                Text("Request changes").tag("request-changes")
                Text("Approve").tag("approve")
            }
            TextField("Message", text: $text, axis: .vertical).lineLimit(4...12)
        }
    }
}

private struct RequestReviewSheet: View {
    /// An older host does not send who may be asked, so the id is typed.
    let reviewers: [Reviewer]?
    let send: (String, String) async throws -> Void
    @State private var reviewer = ""
    @State private var note = ""

    var body: some View {
        FormSheet(title: "Ask for a review", confirm: "Ask", disabled: reviewer.isBlank) {
            try await send(reviewer, note)
        } fields: {
            if let reviewers {
                Picker("Reviewer", selection: $reviewer) {
                    Text("Choose").tag("")
                    ForEach(reviewers) { Text($0.label).tag($0.id) }
                }
            } else {
                TextField("Reviewer id", text: $reviewer).textInputAutocapitalization(.never).autocorrectionDisabled()
            }
            TextField("Note (optional)", text: $note, axis: .vertical).lineLimit(2...6)
        }
    }
}

private struct UpdateBranchSheet: View {
    let send: (String) async throws -> Void
    @State private var method = "merge"

    var body: some View {
        FormSheet(title: "Update branch", confirm: "Update", note: method == "rebase" ? "Rebasing rewrites the commits on the branch." : "Adds a merge commit from the base branch.") {
            try await send(method)
        } fields: {
            Picker("Method", selection: $method) {
                Text("Merge the base in").tag("merge")
                Text("Rebase onto the base").tag("rebase")
            }
        }
    }
}

private struct MergeSheet: View {
    let blockers: [PRReadiness.Row]
    let send: (String) async throws -> Void
    @State private var method: String

    init(blockers: [PRReadiness.Row], preferred: String, send: @escaping (String) async throws -> Void) {
        self.blockers = blockers
        self.send = send
        _method = State(initialValue: ["merge", "squash", "rebase"].contains(preferred) ? preferred : "")
    }

    var body: some View {
        FormSheet(title: "Merge", confirm: "Merge", note: "It runs in the background. Grok Work waits for checks, starts a fix session for failures or conflicts, and then merges.") {
            try await send(method)
        } fields: {
            ForEach(blockers) { ReadinessRow(row: $0) }
            Picker("Method", selection: $method) {
                Text("Default").tag("")
                Text("Merge commit").tag("merge")
                Text("Squash").tag("squash")
                Text("Rebase").tag("rebase")
            }
        }
    }
}

extension String {
    var isBlank: Bool { trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
}
