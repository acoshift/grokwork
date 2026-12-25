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

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(selection: $selected) {
                ForEach(list.issues, id: \.number) { issue in
                    NavigationLink(value: Route.issue(project, issue.number, owner, repo)) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(issue.title ?? "")
                            MetaRow {
                                Text("#\(issue.number)").font(.caption.monospaced())
                                if WorkState.isFixing(issue.workState) {
                                    StatusChip(text: "FIXING")
                                } else if let state = issue.state {
                                    StatusChip(text: state)
                                }
                                if let prs = issue.linkedPRs, !prs.isEmpty {
                                    StatusChip(text: "PR \(prs.count)")
                                }
                                if let author = issue.author, !author.isEmpty { Text(author) }
                                if let date = issue.updatedAt ?? issue.createdAt, !date.isEmpty {
                                    Text(DisplayDate.text(date))
                                }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        }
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
                    if model.gates?.canStart(project) == true {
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
                        NavigationLink(value: Route.newIssue(project, owner, repo)) { Label("New issue", systemImage: "plus") }
                    }
                }
            }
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
        state = .loading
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
    @State private var title = ""
    @State private var bodyText = ""
    @State private var kind = "bug"
    @State private var error: String?

    var body: some View {
        Form {
            Section {
                TextField("Title", text: $title)
                TextField("Description", text: $bodyText, axis: .vertical).lineLimit(6...16)
            }
            Picker("Kind", selection: $kind) {
                Text("Bug").tag("bug")
                Text("Feature").tag("feature")
            }
            if let error { Text(error).foregroundStyle(.red) }
        }
        .clearsFloatingTabBar()
        .navigationTitle("New issue")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Create") { Task { await create() } }
                    .disabled(title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    private func create() async {
        do {
            var body: [String: Any] = ["title": title, "body": bodyText, "kind": kind]
            RepoQuery.put(&body, owner: owner, repo: repo)
            _ = try await model.post(UserAPI.path("projects", project, "issues"), body: body) as JSONValue
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct IssueDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let number: Int
    let owner: String
    let repo: String
    @State private var state: LoadState<IssueRow> = .idle
    @State private var comment = ""
    @State private var modelName = ""
    @State private var extra = ""
    @State private var forceNew = false
    @State private var item = ""
    @State private var threadId = ""
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { issue in
            List {
                Section {
                    Text(issue.title ?? "").font(.title3.weight(.semibold))
                    MetaRow {
                        if WorkState.isFixing(issue.workState) {
                            StatusChip(text: "FIXING")
                        } else if let state = issue.state, !state.isEmpty {
                            StatusChip(text: state)
                        }
                        if let author = issue.author, !author.isEmpty {
                            Text(author).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    if let labels = issue.labels, !labels.isEmpty {
                        Text(labels.joined(separator: " · ")).font(.caption).foregroundStyle(.secondary)
                    }
                    if issue.truncated == true {
                        Text("body truncated").font(.caption).foregroundStyle(.secondary)
                    }
                    GitHubBodyView(project: project, text: issue.body ?? "")
                }
                if let linked = issue.linkedPRs, !linked.isEmpty {
                    Section("Related PRs") {
                        ForEach(linked) { pr in
                            if let owner = pr.owner, let repo = pr.repo, !owner.isEmpty, !repo.isEmpty {
                                NavigationLink(value: Route.pr(owner, repo, pr.number)) {
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(pr.title ?? "Pull request")
                                        MetaRow {
                                            Text("#\(pr.number)").font(.caption.monospaced())
                                            if let state = pr.state, !state.isEmpty { StatusChip(text: state) }
                                            if pr.isDraft == true { StatusChip(text: "draft") }
                                            Text("\(owner)/\(repo)")
                                        }
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                    }
                                }
                            } else {
                                Text("#\(pr.number) \(pr.title ?? "")")
                            }
                        }
                    }
                }
                if model.gates?.canGitHubWrite(project) == true {
                    Section("GitHub") {
                        TextField("Comment", text: $comment, axis: .vertical)
                        Button { Task { await postComment() } } label: { Label("Comment", systemImage: "text.bubble") }
                        ConfirmButton(title: "Close issue", message: "Post this comment and close the issue?", icon: "checkmark.circle") {
                            Task { await close() }
                        }
                    }
                }
                if let sessions = issue.sessions, !sessions.isEmpty {
                    Section("Sessions") {
                        ForEach(sessions) { hit in
                            NavigationLink(value: Route.session(hit.sessionId)) {
                                BoundSessionTableRow(hit: hit)
                            }
                        }
                    }
                }
                if let items = issue.tasklist, !items.isEmpty {
                    Section(issue.breakdownHeading) {
                        ForEach(items) { row in
                            VStack(alignment: .leading) {
                                Button {
                                    item = row.rawLine ?? row.text ?? ""
                                } label: {
                                    Label(row.text ?? row.rawLine ?? "", systemImage: row.checked == true ? "checkmark.circle.fill" : "circle")
                                }
                                .tint(.primary)
                                if let sessionId = row.sessionId {
                                    NavigationLink("Session", value: Route.session(sessionId))
                                }
                            }
                        }
                    }
                }
                if model.gates?.canStart(project) == true {
                    Section("Start") {
                        DispatchFields(project: project, extra: $extra, modelName: $modelName, forceNew: $forceNew, canShip: model.gates?.canShip(project) == true)
                        ReusePicker(sessions: ReusePick.pickerSessions(fixHits: issue.fixHits, sessions: issue.sessions), threadId: $threadId, forceNew: $forceNew)
                        if issue.plan == true {
                            Button { Task { await start("implement") } } label: { Label("Implement", systemImage: "hammer") }
                        } else {
                            Button { Task { await start("fix") } } label: { Label("Fix", systemImage: "wrench.and.screwdriver") }
                        }
                        Button { Task { await start("plan") } } label: { Label("Plan", systemImage: "list.bullet.clipboard") }
                        TextField("Plan item", text: $item)
                        Button { Task { await startItem() } } label: { Label("Start item", systemImage: "play") }
                    }
                }
                if let comments = issue.comments {
                    Section("Comments") {
                        ForEach(comments) { c in
                            VStack(alignment: .leading) {
                                Text(c.author ?? "").font(.caption)
                                GitHubBodyView(project: project, text: c.body ?? "")
                            }
                        }
                    }
                }
                if let error { Text(error).foregroundStyle(.red) }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("#\(number)")
        .navigationSubtitle([owner, repo].filter { !$0.isEmpty }.joined(separator: "/"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .toolbar {
            if case .loaded(let issue) = state, let url = issue.url, let link = URL(string: url) {
                ToolbarItem(placement: .topBarTrailing) {
                    Link(destination: link) { Label("Open on GitHub", systemImage: "safari") }
                }
            }
        }
        .task { await load() }
    }

    private func repoQuery() -> [String: String] {
        RepoQuery.build(owner: owner, repo: repo)
    }

    private func load() async {
        state = .loading
        do {
            let issue: IssueRow = try await model.get(UserAPI.path("projects", project, "issues", String(number)), query: repoQuery())
            if threadId.isEmpty { threadId = ReusePick.defaultThreadId(ReusePick.pickerSessions(fixHits: issue.fixHits, sessions: issue.sessions)) }
            state = .loaded(issue)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func postComment() async {
        var body: [String: Any] = ["body": comment]
        RepoQuery.put(&body, owner: owner, repo: repo)
        _ = try? await model.post(UserAPI.path("projects", project, "issues", String(number), "comments"), body: body) as OKResponse
        comment = ""
        await load()
    }

    private func close() async {
        var body: [String: Any] = ["body": comment]
        RepoQuery.put(&body, owner: owner, repo: repo)
        _ = try? await model.post(UserAPI.path("projects", project, "issues", String(number), "close"), body: body) as OKResponse
        comment = ""
        await load()
    }

    private func start(_ kind: String) async {
        do {
            var body = DispatchBody.build(extra: extra, model: modelName, forceNew: forceNew, canShip: model.gates?.canShip(project) == true, threadId: threadId)
            RepoQuery.put(&body, owner: owner, repo: repo)
            let result: StartResult = try await model.post(UserAPI.path("projects", project, "issues", String(number), kind), body: body)
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func startItem() async {
        do {
            var body: [String: Any] = ["item": item]
            RepoQuery.put(&body, owner: owner, repo: repo)
            if model.gates?.canShip(project) == true && !modelName.isEmpty { body["model"] = modelName }
            let result: StartResult = try await model.post(
                UserAPI.path("projects", project, "issues", String(number), "items", "start"),
                body: body
            )
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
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
                    VStack(alignment: .leading) {
                        Text("\(issue.identifier) \(issue.title ?? "")")
                        HStack {
                            Text(issue.state ?? "").font(.caption).foregroundStyle(.secondary)
                            if WorkState.isFixing(issue.workState) { StatusChip(text: "FIXING") }
                        }
                    }
                }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Linear")
        .task { await load() }
    }

    private func load() async {
        state = .loading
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
    @State private var modelName = ""
    @State private var extra = ""
    @State private var forceNew = false
    @State private var threadId = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { issue in
            List {
                Text(issue.title ?? identifier).font(.title3)
                HStack {
                    if WorkState.isFixing(issue.workState) {
                        StatusChip(text: "FIXING")
                    } else if let state = issue.state, !state.isEmpty {
                        StatusChip(text: state)
                    }
                    if let team = issue.teamKey, !team.isEmpty {
                        Text("team \(team)").font(.caption).foregroundStyle(.secondary)
                    }
                }
                if let url = issue.url, let link = URL(string: url) {
                    Link("Linear", destination: link)
                }
                MarkdownText(issue.description ?? "")
                if let sessions = issue.sessions, !sessions.isEmpty {
                    Section("Sessions") { ForEach(sessions) { hit in
                        NavigationLink(value: Route.session(hit.sessionId)) {
                            BoundSessionTableRow(hit: hit)
                        }
                    } }
                }
                if model.gates?.canStart(project) == true {
                    Section("Start") {
                    DispatchFields(project: project, extra: $extra, modelName: $modelName, forceNew: $forceNew, canShip: model.gates?.canShip(project) == true)
                    ReusePicker(sessions: ReusePick.pickerSessions(fixHits: issue.fixHits, sessions: issue.sessions), threadId: $threadId, forceNew: $forceNew)
                    Button { Task { await fix() } } label: { Label("Fix", systemImage: "wrench.and.screwdriver") }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(identifier)
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let issue: LinearIssue = try await model.get(UserAPI.path("projects", project, "linear", identifier))
            if threadId.isEmpty { threadId = ReusePick.defaultThreadId(ReusePick.pickerSessions(fixHits: issue.fixHits, sessions: issue.sessions)) }
            state = .loaded(issue)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func fix() async {
        let body = DispatchBody.build(extra: extra, model: modelName, forceNew: forceNew, canShip: model.gates?.canShip(project) == true, threadId: threadId)
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "linear", identifier, "fix"), body: body) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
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
                    VStack(alignment: .leading) {
                        Text(task.displayTitle)
                        HStack {
                            Text(task.displayId).font(.caption.monospaced()).foregroundStyle(.secondary)
                            if WorkState.isFixing(task.workState) {
                                StatusChip(text: "FIXING")
                            } else if let status = task.status, !status.isEmpty {
                                Text(status).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("ClickUp")
        .task { await load() }
    }

    private func load() async {
        state = .loading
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
    @State private var modelName = ""
    @State private var extra = ""
    @State private var forceNew = false
    @State private var threadId = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { task in
            List {
                Text(task.displayTitle).font(.title3)
                Text(task.displayId).font(.caption.monospaced())
                if task.displayId != task.id {
                    Text(task.id).font(.caption.monospaced()).foregroundStyle(.secondary)
                }
                Text(task.status ?? "")
                if WorkState.isFixing(task.workState) { StatusChip(text: "FIXING") }
                if let url = task.url, let link = URL(string: url) {
                    Link("ClickUp", destination: link)
                }
                MarkdownText(task.description ?? "")
                if let sessions = task.sessions, !sessions.isEmpty {
                    Section("Sessions") { ForEach(sessions) { hit in
                        NavigationLink(value: Route.session(hit.sessionId)) {
                            BoundSessionTableRow(hit: hit)
                        }
                    } }
                }
                if model.gates?.canStart(project) == true {
                    Section("Start") {
                    DispatchFields(project: project, extra: $extra, modelName: $modelName, forceNew: $forceNew, canShip: model.gates?.canShip(project) == true)
                    ReusePicker(sessions: ReusePick.pickerSessions(fixHits: task.fixHits, sessions: task.sessions), threadId: $threadId, forceNew: $forceNew)
                    Button { Task { await fix() } } label: { Label("Fix", systemImage: "wrench.and.screwdriver") }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(taskId)
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let task: ClickUpTask = try await model.get(UserAPI.path("projects", project, "clickup", taskId))
            if threadId.isEmpty { threadId = ReusePick.defaultThreadId(ReusePick.pickerSessions(fixHits: task.fixHits, sessions: task.sessions)) }
            state = .loaded(task)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func fix() async {
        let body = DispatchBody.build(extra: extra, model: modelName, forceNew: forceNew, canShip: model.gates?.canShip(project) == true, threadId: threadId)
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "clickup", taskId, "fix"), body: body) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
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
                            VStack(alignment: .leading, spacing: 4) {
                                Text(row.displayTitle)
                                MetaRow {
                                    if let status = row.status { StatusChip(text: status) }
                                    if let count = row.count { Text("\(count)×").font(.caption) }
                                    if let last = row.lastSeen { Text(last).font(.caption).foregroundStyle(.secondary) }
                                }
                                let whereText = [row.location, row.resource]
                                    .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                                    .filter { !$0.isEmpty }
                                    .joined(separator: " / ")
                                if !whereText.isEmpty {
                                    Text(whereText)
                                        .font(.caption.monospaced())
                                        .foregroundStyle(.secondary)
                                }
                            }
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
        state = .loading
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
    @State private var modelName = ""
    @State private var extra = ""
    @State private var forceNew = false
    @State private var threadId = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { error in
            List {
                Text(error.displayTitle).font(.title3)
                HStack {
                    if let status = error.status { StatusChip(text: status) }
                    if let count = error.count { Text("\(count)×").font(.caption) }
                }
                if let last = error.lastSeen, !last.isEmpty {
                    Text("Last seen \(last)").font(.caption).foregroundStyle(.secondary)
                }
                if let culprit = error.culprit, !culprit.isEmpty {
                    Text(culprit).font(.caption.monospaced())
                }
                if let loc = error.location, !loc.isEmpty {
                    Text(error.resource?.isEmpty == false ? "\(loc) / \(error.resource ?? "")" : loc)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else if let resource = error.resource, !resource.isEmpty {
                    Text(resource).font(.caption).foregroundStyle(.secondary)
                }
                if let url = error.url, let link = URL(string: url) {
                    Link("Console", destination: link)
                }
                if let sample = error.sample, !sample.isEmpty {
                    Section("Sample stack") {
                        Text(sample).font(.footnote.monospaced()).textSelection(.enabled)
                    }
                }
                if let recent = error.recent, !recent.isEmpty {
                    Section("Recent events") {
                        ForEach(recent) { event in
                            VStack(alignment: .leading) {
                                Text(event.timestamp ?? "").font(.caption.monospaced())
                                Text(event.culprit ?? "").font(.caption)
                                Text(event.extra ?? event.message ?? "").font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if let sessions = error.sessions, !sessions.isEmpty {
                    Section("Sessions") {
                        ForEach(sessions) { hit in
                            NavigationLink(value: Route.session(hit.sessionId)) {
                                VStack(alignment: .leading) {
                                    Text(hit.sessionId).font(.caption.monospaced())
                                    if let goal = hit.goal, !goal.isEmpty {
                                        Text(goal).font(.caption).foregroundStyle(.secondary)
                                    }
                                    if let label = hit.label, !label.isEmpty {
                                        Text(label).font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                }
                if model.gates?.canStart(project) == true {
                    DispatchFields(project: project, extra: $extra, modelName: $modelName, forceNew: $forceNew, canShip: model.gates?.canShip(project) == true)
                    ReusePicker(sessions: error.sessions ?? [], threadId: $threadId, forceNew: $forceNew)
                    Button { Task { await start("investigate") } } label: { Label("Investigate", systemImage: "magnifyingglass") }
                    if model.gates?.canStartFixMode(project) == true {
                        Button { Task { await start("fix") } } label: { Label("Fix", systemImage: "wrench.and.screwdriver") }
                        if error.isResolved {
                            Button { Task { await resolve(status: "open") } } label: { Label("Reopen", systemImage: "arrow.uturn.backward") }
                        } else {
                            Button { Task { await resolve(status: "resolved") } } label: { Label("Resolve", systemImage: "checkmark.circle") }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Error")
        .task { await load() }
    }

    private func locatorQuery() -> [String: String] {
        ErrorLocator.query(location: location, name: name)
    }

    private func load() async {
        state = .loading
        do {
            let error: ErrorRow = try await model.get(UserAPI.path("projects", project, "errors", src, errorId), query: locatorQuery())
            if threadId.isEmpty { threadId = ReusePick.defaultThreadId(error.sessions) }
            state = .loaded(error)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func start(_ kind: String) async {
        var body = DispatchBody.build(extra: extra, model: modelName, forceNew: forceNew, canShip: model.gates?.canShip(project) == true, threadId: threadId)
        ErrorLocator.put(&body, location: location, name: name)
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "errors", src, errorId, kind), body: body) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        }
    }

    private func resolve(status: String) async {
        let body = ErrorResolveBody.build(status: status, location: location, name: name)
        _ = try? await model.post(UserAPI.path("projects", project, "errors", src, errorId, "resolve"), body: body) as OKResponse
        await load()
    }
}
