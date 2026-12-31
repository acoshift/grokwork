import SwiftUI

struct IssuesView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var filter = IssueListFilter.default
    @State private var owner = ""
    @State private var repo = ""
    @State private var repos: [GitHubRepoRef] = []
    @State private var selected: Set<Int> = []
    @State private var extra = ""
    @State private var modelName = ""
    @State private var state: LoadState<IssueList> = .idle
    @State private var error: String?
    @State private var editMode = EditMode.inactive
    @State private var fixing = false
    @State private var creating = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(selection: $selected) {
                ForEach(list.issues, id: \.number) { issue in
                    NavigationLink(value: Route.issue(project, issue.number, owner, repo)) {
                        RecordRow(
                            title: issue.title ?? "#\(issue.number)",
                            states: [WorkState.isFixing(issue.workState) ? "fixing" : issue.state],
                            facts: [
                                "#\(issue.number)",
                                issue.linkedPRs.flatMap { $0.isEmpty ? nil : "\($0.count) PR\($0.count == 1 ? "" : "s")" },
                                issue.author,
                                (issue.updatedAt ?? issue.createdAt).map { DisplayDate.text($0) },
                            ]
                        )
                    }
                }
            }
            .overlay {
                if list.issues.isEmpty { ContentUnavailableView("No issues", systemImage: "smallcircle.filled.circle") }
            }
        }
        .environment(\.editMode, $editMode)
        .clearsFloatingTabBar()
        .navigationTitle("Issues")
        .navigationSubtitle([StatusStyle.label(filter), repos.count > 1 ? repo : ""].filter { !$0.isEmpty }.joined(separator: " · "))
        .toolbar(editMode.isEditing ? .hidden : .automatic, for: .tabBar)
        .toolbar {
            if editMode.isEditing {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Done") { stopSelecting() }.fontWeight(.semibold)
                }
                ToolbarItemGroup(placement: .bottomBar) {
                    Text(selected.isEmpty ? "Select issues" : "\(selected.count) selected")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 8)
                    Spacer()
                    Button("Fix") { fixing = true }
                        .disabled(selected.isEmpty)
                        .accessibilityLabel("Fix selected issues")
                }
            } else {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    if model.gates?.canStartFixMode(project) == true {
                        Button("Select") { withAnimation { editMode = .active } }
                    }
                    FilterMenu(active: filter != IssueListFilter.default) {
                        Picker("State", selection: $filter) {
                            ForEach(["active", "open", "fixing", "closed", "all"], id: \.self) {
                                Text(StatusStyle.label($0)).tag($0)
                            }
                        }
                        CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo).pickerStyle(.menu)
                    }
                    if model.gates?.canGitHubWrite(project) == true {
                        Button("New issue", systemImage: "plus") { creating = true }
                    }
                }
            }
        }
        .sheet(isPresented: $creating) {
            NewIssueView(project: project, owner: owner, repo: repo) { await load() }
        }
        .sheet(isPresented: $fixing) {
            NavigationStack {
                Form {
                    Section {
                        TextField("Extra instructions", text: $extra, axis: .vertical).lineLimit(3...10)
                        if model.gates?.canShip(project) == true {
                            ModelPicker(project: project, selection: $modelName)
                        }
                    } footer: {
                        Text("Starts a new session for each issue.")
                    }
                    if let error { Text(error).foregroundStyle(.red) }
                }
                .navigationTitle(selected.count == 1 ? "Fix 1 issue" : "Fix \(selected.count) issues")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Cancel") { fixing = false } }
                    ToolbarItem(placement: .confirmationAction) { Button("Start") { Task { await bulkFix() } } }
                }
            }
            .presentationDetents([.medium, .large])
        }
        .refreshable { await load() }
        .task { await loadCatalog(); await load() }
        .onChange(of: filter) { _, _ in Task { await load() } }
        .onChange(of: repo) { _, _ in Task { await load() } }
    }

    private func loadCatalog() async {
        if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)) {
            repos = overview.githubRepos ?? []
            if owner.isEmpty, let first = repos.first {
                owner = first.owner
                repo = first.repo
            }
        }
    }

    private func load() async {
        state.begin()
        do {
            var query = ["state": filter]
            for (key, value) in RepoQuery.build(owner: owner, repo: repo) { query[key] = value }
            let list: IssueList = try await model.get(UserAPI.path("projects", project, "issues"), query: query)
            if owner.isEmpty { owner = list.owner ?? owner }
            if repo.isEmpty { repo = list.repo ?? repo }
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func stopSelecting() {
        withAnimation { editMode = .inactive }
        selected = []
    }

    private func bulkFix() async {
        do {
            var body = DispatchBody.build(extra: extra, model: modelName, forceNew: true, canShip: model.gates?.canShip(project) == true)
            body["numbers"] = Array(selected).sorted()
            RepoQuery.put(&body, owner: owner, repo: repo)
            _ = try await model.post(UserAPI.path("projects", project, "issues", "fix"), body: body) as JSONValue
            error = nil
            fixing = false
            stopSelecting()
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct NewIssueView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let owner: String
    let repo: String
    let created: () async -> Void
    @State private var title = ""
    @State private var bodyText = ""
    @State private var kind = "bug"

    var body: some View {
        FormSheet(title: "New issue", confirm: "Create", note: repo.isEmpty ? "" : "Created in \(owner)/\(repo) on GitHub.", disabled: title.isBlank) {
            var body: [String: Any] = ["title": title, "body": bodyText, "kind": kind]
            RepoQuery.put(&body, owner: owner, repo: repo)
            _ = try await model.post(UserAPI.path("projects", project, "issues"), body: body) as JSONValue
            await created()
        } fields: {
            TextField("Title", text: $title, axis: .vertical)
            Picker("Kind", selection: $kind) {
                Text("Bug").tag("bug")
                Text("Feature").tag("feature")
            }
            TextField("Description", text: $bodyText, axis: .vertical).lineLimit(6...16)
        }
    }
}

/// The part every ticket screen has at its top.
struct RecordHeader: View {
    let title: String
    var states: [String?] = []
    var facts: [String?] = []

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.title3.weight(.semibold))
            let line = FactLine.text(states: states, facts: facts)
            if !line.characters.isEmpty { Text(line).font(.footnote).foregroundStyle(.secondary) }
        }
        .accessibilityElement(children: .combine)
    }
}

enum IssueAction: Hashable, Identifiable {
    case fix, implement, plan, comment, close
    case item(String)
    var id: Self { self }
}

struct IssueDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let number: Int
    let owner: String
    let repo: String
    @State private var state: LoadState<IssueRow> = .idle
    @State private var sheet: IssueAction?

    private var canStart: Bool { model.gates?.canStart(project) == true }
    private var canStartFix: Bool { model.gates?.canStartFixMode(project) == true }
    private var canWrite: Bool { model.gates?.canGitHubWrite(project) == true }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { issue in
            List {
                Section {
                    RecordHeader(
                        title: issue.title ?? "#\(number)",
                        states: [WorkState.isFixing(issue.workState) ? "fixing" : issue.state],
                        facts: [issue.author] + (issue.labels ?? [])
                    )
                    if let body = issue.body, !body.isEmpty { GitHubBodyView(project: project, text: body) }
                } footer: {
                    if issue.truncated == true { Text("The rest is on GitHub.") }
                }
                if let items = issue.tasklist, !items.isEmpty {
                    Section(issue.breakdownHeading) {
                        ForEach(items) { taskRow($0, open: (issue.state ?? "").uppercased() != "CLOSED") }
                    }
                }
                if let linked = issue.linkedPRs, !linked.isEmpty {
                    Section("Pull requests") {
                        ForEach(linked) { pr in
                            let row = RecordRow(
                                title: pr.title ?? "Pull request",
                                states: [pr.isDraft == true ? "draft" : pr.state],
                                facts: ["#\(pr.number)", [pr.owner, pr.repo].compactMap { $0 }.joined(separator: "/")]
                            )
                            if let owner = pr.owner, let repo = pr.repo, !owner.isEmpty, !repo.isEmpty {
                                NavigationLink(value: Route.pr(owner, repo, pr.number)) { row }
                            } else {
                                row
                            }
                        }
                    }
                }
                BoundSessionsSection(sessions: issue.sessions)
                if let comments = issue.comments, !comments.isEmpty {
                    Section("Comments") {
                        ForEach(comments) { c in
                            VStack(alignment: .leading, spacing: 6) {
                                Text(FactLine.text(facts: [c.author, c.createdAt.map { DisplayDate.text($0) }])).font(.footnote).foregroundStyle(.secondary)
                                GitHubBodyView(project: project, text: c.body ?? "")
                            }
                        }
                    }
                }
            }
            .safeAreaBar(edge: .bottom, spacing: 0) {
                if canWrite || (canStart && issue.plan != true) || canStartFix {
                    ActionBar {
                        if canWrite { BarButton(title: "Comment", icon: "text.bubble") { sheet = .comment } }
                        if canStart, issue.plan != true {
                            BarButton(title: "Plan", icon: "list.bullet.clipboard") { sheet = .plan }
                        }
                        if canStartFix {
                            if issue.plan == true {
                                BarButton(title: "Implement", icon: "hammer", main: true) { sheet = .implement }
                            } else {
                                BarButton(title: "Fix", icon: "wrench.and.screwdriver", main: true) { sheet = .fix }
                            }
                        }
                    }
                }
            }
            .sheet(item: $sheet) { sheetView($0, issue: issue) }
            .toolbar { ToolbarItem(placement: .topBarTrailing) { menu(issue) } }
        }
        .navigationTitle("#\(number)")
        .navigationSubtitle([owner, repo].filter { !$0.isEmpty }.joined(separator: "/"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func taskRow(_ row: TasklistItem, open: Bool) -> some View {
        HStack {
            Label(row.text ?? row.rawLine ?? "", systemImage: row.checked == true ? "checkmark.circle.fill" : "circle")
            Spacer(minLength: 8)
            if let sessionId = row.sessionId, !sessionId.isEmpty {
                Button("Session") { model.pendingRoute = .session(sessionId) }
            } else if canStartFix, open, row.checked != true {
                Button("Start") { sheet = .item(row.rawLine ?? row.text ?? "") }
            }
        }
        .buttonStyle(.bordered)
        .buttonBorderShape(.capsule)
        .controlSize(.small)
    }

    private func menu(_ issue: IssueRow) -> some View {
        Menu {
            if let url = issue.url, let link = URL(string: url) {
                Section {
                    Link(destination: link) { Label("Open on GitHub", systemImage: "safari") }
                    ShareLink(item: link)
                }
            }
            if canStart, issue.plan == true {
                Button("Plan again", systemImage: "list.bullet.clipboard") { sheet = .plan }
            }
            if canWrite, (issue.state ?? "").lowercased() != "closed" {
                Section { Button("Close issue", systemImage: "checkmark.circle", role: .destructive) { sheet = .close } }
            }
        } label: {
            Label("Issue actions", systemImage: "ellipsis")
        }
        .menuOrder(.fixed)
    }

    @ViewBuilder
    private func sheetView(_ action: IssueAction, issue: IssueRow) -> some View {
        let reusable = ReusePick.pickerSessions(fixHits: issue.fixHits, sessions: issue.sessions)
        switch action {
        case .fix: DispatchSheet("Fix this issue", project: project, sessions: reusable) { try await start("fix", $0) }
        case .implement: DispatchSheet("Implement the plan", project: project, sessions: reusable) { try await start("implement", $0) }
        case .plan: DispatchSheet("Plan this issue", project: project, sessions: reusable) { try await start("plan", $0) }
        case .item(let line): StartItemSheet(project: project, item: line) { try await start("items/start", $0) }
        case .comment: IssueCommentSheet(closing: false) { try await post("comments", $0) }
        case .close: IssueCommentSheet(closing: true) { try await post("close", $0) }
        }
    }

    private func path(_ suffix: String) -> String {
        UserAPI.path("projects", project, "issues", String(number)) + "/" + suffix
    }

    private func load() async {
        state.begin()
        do {
            let issue: IssueRow = try await model.get(UserAPI.path("projects", project, "issues", String(number)), query: RepoQuery.build(owner: owner, repo: repo))
            state = .loaded(issue)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func post(_ suffix: String, _ text: String) async throws {
        var body: [String: Any] = ["body": text]
        RepoQuery.put(&body, owner: owner, repo: repo)
        _ = try await model.post(path(suffix), body: body) as OKResponse
        await load()
    }

    private func start(_ suffix: String, _ fields: [String: Any]) async throws -> StartResult {
        var body = fields
        RepoQuery.put(&body, owner: owner, repo: repo)
        return try await model.post(path(suffix), body: body)
    }
}

/// One line of the issue's task list, in a session of its own.
private struct StartItemSheet: View {
    @Environment(AppModel.self) private var model
    let project: String
    let item: String
    let start: ([String: Any]) async throws -> StartResult
    @State private var modelName = ""

    var body: some View {
        FormSheet(title: "Start this item", confirm: "Start") {
            var body: [String: Any] = ["item": item]
            if model.gates?.canShip(project) == true && !modelName.isEmpty { body["model"] = modelName }
            let result = try await start(body)
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } fields: {
            Text(item)
            if model.gates?.canShip(project) == true { ModelPicker(project: project, selection: $modelName) }
        }
    }
}

private struct IssueCommentSheet: View {
    let closing: Bool
    let send: (String) async throws -> Void
    @State private var text = ""

    var body: some View {
        FormSheet(
            title: closing ? "Close issue" : "Comment", confirm: closing ? "Close" : "Post",
            note: closing ? "The comment is posted on GitHub, and then the issue is closed." : "Posted on GitHub.",
            destructive: closing, disabled: text.isBlank
        ) {
            try await send(text)
        } fields: {
            TextField(closing ? "Why is it closed?" : "Comment", text: $text, axis: .vertical).lineLimit(4...14)
        }
    }
}

struct LinearView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<LinearList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                if let team = list.team, !team.isEmpty {
                    Text("Team \(team)").font(.caption).foregroundStyle(.secondary)
                }
                ForEach(list.issues) { issue in
                NavigationLink(value: Route.linearIssue(project, issue.identifier)) {
                    RecordRow(title: issue.title ?? issue.identifier, states: [WorkState.isFixing(issue.workState) ? "fixing" : nil], facts: [issue.identifier, issue.state])
                }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Linear")
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "linear")))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct LinearDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let identifier: String
    @State private var state: LoadState<LinearIssue> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { issue in
            TicketPage(
                project: project, title: issue.title ?? identifier,
                states: [WorkState.isFixing(issue.workState) ? "fixing" : nil], facts: [issue.state, issue.teamKey],
                text: issue.description ?? "", url: issue.url, site: "Linear", sessions: issue.sessions, fixHits: issue.fixHits
            ) {
                try await model.post(UserAPI.path("projects", project, "linear", identifier, "fix"), body: $0)
            }
        }
        .navigationTitle(identifier)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "linear", identifier)))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

/// A ticket from Linear or ClickUp. Both have the same screen.
struct TicketPage: View {
    @Environment(AppModel.self) private var model
    let project: String
    let title: String
    let states: [String?]
    let facts: [String?]
    let text: String
    let url: String?
    let site: String
    let sessions: [BoundSession]?
    let fixHits: [BoundSession]?
    let fix: ([String: Any]) async throws -> StartResult
    @State private var fixing = false

    var body: some View {
        List {
            Section {
                RecordHeader(title: title, states: states, facts: facts)
                if !text.isBlank { MarkdownText(text) }
            }
            BoundSessionsSection(sessions: sessions)
        }
        .safeAreaBar(edge: .bottom, spacing: 0) {
            if model.gates?.canStartFixMode(project) == true {
                ActionBar { BarButton(title: "Fix", icon: "wrench.and.screwdriver", main: true) { fixing = true } }
            }
        }
        .toolbar {
            if let url, let link = URL(string: url) {
                ToolbarItem(placement: .topBarTrailing) { Link(destination: link) { Label("Open in \(site)", systemImage: "safari") } }
            }
        }
        .sheet(isPresented: $fixing) {
            DispatchSheet("Fix this ticket", project: project, sessions: ReusePick.pickerSessions(fixHits: fixHits, sessions: sessions), start: fix)
        }
    }
}

struct ClickUpView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ClickUpList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                if let listId = list.listId, !listId.isEmpty {
                    Text("List \(listId)").font(.caption.monospaced()).foregroundStyle(.secondary)
                }
                ForEach(list.items) { task in
                NavigationLink(value: Route.clickupTask(project, task.id)) {
                    RecordRow(title: task.displayTitle, states: [WorkState.isFixing(task.workState) ? "fixing" : nil], facts: [task.displayId, task.status])
                }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("ClickUp")
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "clickup")))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct ClickUpDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let taskId: String
    @State private var state: LoadState<ClickUpTask> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { task in
            TicketPage(
                project: project, title: task.displayTitle,
                states: [WorkState.isFixing(task.workState) ? "fixing" : nil], facts: [task.status, task.displayId],
                text: task.description ?? "", url: task.url, site: "ClickUp", sessions: task.sessions, fixHits: task.fixHits
            ) {
                try await model.post(UserAPI.path("projects", project, "clickup", taskId, "fix"), body: $0)
            }
        }
        .navigationTitle(taskId)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "clickup", taskId)))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct ErrorsView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var src = ""
    @State private var status = ""
    @State private var sort = ""
    @State private var cursor = ""
    @State private var sources: [ErrorSource] = []
    @State private var state: LoadState<ErrorList> = .idle

    var body: some View {
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                List {
                    ForEach(list.items) { row in
                        NavigationLink(value: Route.error(project, row.src ?? row.provider ?? src, row.errorId, row.location ?? "", row.locatorName)) {
                            RecordRow(
                                title: row.displayTitle,
                                detail: FactLine.kept([row.location, row.resource]).joined(separator: " / "),
                                states: [row.status],
                                facts: [row.count.map { "\($0)×" }, row.lastSeen.map { DisplayDate.text($0) }]
                            )
                        }
                    }
                    if let next = list.nextCursor, !next.isEmpty {
                        Button("Next page") {
                            cursor = next
                            Task { await load() }
                        }
                    }
                }
                .overlay {
                    if list.items.isEmpty { ContentUnavailableView("No errors", systemImage: "checkmark.circle") }
                }
            }
        .clearsFloatingTabBar()
        .navigationTitle("Errors")
        .navigationSubtitle(sources.first { $0.src == src }?.label ?? src)
        .refreshable { cursor = ""; await load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: !status.isEmpty || !sort.isEmpty) {
                    if sources.count > 1 {
                        Picker("Source", selection: $src) {
                            ForEach(sources) { Text($0.label ?? $0.src).tag($0.src) }
                        }
                    }
                    Picker("Status", selection: $status) {
                        ForEach(ErrorListFilter.statuses(for: src), id: \.id) { Text($0.label).tag($0.id) }
                    }
                    .pickerStyle(.menu)
                    Picker("Sort", selection: $sort) {
                        ForEach(ErrorListFilter.sorts(for: src), id: \.id) { Text($0.label).tag($0.id) }
                    }
                    .pickerStyle(.menu)
                }
            }
        }
        .task { await loadSources(); await load() }
        .onChange(of: src) { _, _ in
            status = ""
            sort = ""
            cursor = ""
            Task { await load() }
        }
        .onChange(of: status) { _, _ in cursor = ""; Task { await load() } }
        .onChange(of: sort) { _, _ in cursor = ""; Task { await load() } }
    }

    private func loadSources() async {
        if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)) {
            sources = overview.errorSources ?? []
            src = ErrorListFilter.firstSrc(sources, current: src)
        }
    }

    private func load() async {
        state.begin()
        do {
            let list: ErrorList = try await model.get(UserAPI.path("projects", project, "errors"), query: ErrorsListQuery.build(src: src, cursor: cursor, status: status, sort: sort))
            if let listed = list.sources, !listed.isEmpty { sources = listed }
            if src.isEmpty { src = ErrorListFilter.firstSrc(sources, current: list.src ?? "") }
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct ErrorDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let src: String
    let errorId: String
    let location: String
    let name: String
    @State private var state: LoadState<ErrorRow> = .idle
    @State private var action: Action?
    @State private var failure: String?

    private enum Action: String, Identifiable {
        case investigate, fix
        var id: String { rawValue }
    }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { error in
            List {
                if let failure { Label(failure, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    RecordHeader(
                        title: error.displayTitle, states: [error.status],
                        facts: [error.count.map { "\($0)×" }, error.lastSeen.flatMap { $0.isEmpty ? nil : "last seen \(DisplayDate.text($0))" }]
                    )
                    if let culprit = error.culprit, !culprit.isEmpty { Text(culprit).font(.footnote.monospaced()).textSelection(.enabled) }
                    let place = FactLine.kept([error.location, error.resource]).joined(separator: " / ")
                    if !place.isEmpty { Text(place).font(.footnote).foregroundStyle(.secondary) }
                }
                if let watch = error.watch {
                    Section {
                        Text(watch.text).textSelection(.enabled)
                        if let deploy = watch.deploy {
                            RecordRow(
                                title: "First seen after a deploy", facts: [deploy.env, deploy.shortSha] + (deploy.prs ?? []).map { "\($0.owner)/\($0.repo)#\($0.number)" }
                            )
                        }
                    } header: {
                        Text("Cause")
                    } footer: {
                        if watch.cause?.isEmpty == false { Text("Found by an investigation that nobody checked. It can be wrong.") }
                    }
                }
                if let sample = error.sample, !sample.isEmpty {
                    Section("Sample stack") {
                        ScrollView(.horizontal) {
                            Text(sample).font(.footnote.monospaced()).textSelection(.enabled).fixedSize(horizontal: true, vertical: false)
                        }
                    }
                }
                if let recent = error.recent, !recent.isEmpty {
                    Section("Recent events") {
                        ForEach(recent) { event in
                            RecordRow(title: event.extra ?? event.message ?? event.culprit ?? "Event", facts: [event.timestamp.map { DisplayDate.text($0) }, event.culprit])
                        }
                    }
                }
                BoundSessionsSection(sessions: error.sessions)
            }
            .safeAreaBar(edge: .bottom, spacing: 0) {
                if model.gates?.canStart(project) == true {
                    ActionBar {
                        BarButton(title: "Investigate", icon: "magnifyingglass") { action = .investigate }
                        if model.gates?.canStartFixMode(project) == true {
                            BarButton(title: "Fix", icon: "wrench.and.screwdriver", main: true) { action = .fix }
                        }
                    }
                }
            }
            .sheet(item: $action) { kind in
                DispatchSheet(kind == .fix ? "Fix this error" : "Investigate this error", project: project, sessions: error.sessions ?? []) { fields in
                    var body = fields
                    ErrorLocator.put(&body, location: location, name: name)
                    return try await model.post(UserAPI.path("projects", project, "errors", src, errorId, kind.rawValue), body: body)
                }
            }
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        if let url = error.url, let link = URL(string: url) {
                            Link(destination: link) { Label("Open in its console", systemImage: "safari") }
                        }
                        if model.gates?.canStartFixMode(project) == true {
                            if error.isResolved {
                                Button("Reopen", systemImage: "arrow.uturn.backward") { Task { await resolve(status: "open") } }
                            } else {
                                Button("Mark resolved", systemImage: "checkmark.circle") { Task { await resolve(status: "resolved") } }
                            }
                        }
                    } label: {
                        Label("Error actions", systemImage: "ellipsis")
                    }
                }
            }
        }
        .navigationTitle("Error")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "errors", src, errorId), query: ErrorLocator.query(location: location, name: name)))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func resolve(status: String) async {
        do {
            let body = ErrorResolveBody.build(status: status, location: location, name: name)
            _ = try await model.post(UserAPI.path("projects", project, "errors", src, errorId, "resolve"), body: body) as OKResponse
            failure = nil
        } catch {
            failure = error.localizedDescription
        }
        await load()
    }
}
