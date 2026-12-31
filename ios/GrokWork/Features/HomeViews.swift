import SwiftUI

/// What needs the person now, then what is running, then the shared boards.
struct HomeView: View {
    @Environment(AppModel.self) private var model
    @Environment(Router.self) private var router
    @State private var state: LoadState<Content> = .idle

    struct Content {
        var today: TodayBoard
        var runs: [ActiveRun]
        var projects: [ProjectList.ProjectName]
        var chats: [AgentChatRow]
    }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { content in
            List {
                WaitingSection(board: content.today)
                ReadySection(board: content.today, project: nil)
                ConflictsSection(board: content.today, project: nil)
                if model.gates?.canProjectAgent() == true, !content.projects.isEmpty {
                    AgentChatsSection(projects: content.projects, chats: content.chats, runs: content.runs)
                }
                if !content.runs.isEmpty {
                    Section("Running now") {
                        ForEach(content.runs) { ActiveRunRow(run: $0) }
                    }
                }
                let mine = recent(content)
                if !mine.isEmpty {
                    Section {
                        ForEach(mine.prefix(5)) { SessionLink(row: $0) }
                    } header: {
                        HStack {
                            Text("Your sessions")
                            Spacer()
                            Button("See all") { router.tab = .sessions }.font(.subheadline)
                        }
                    }
                }
                Section("All projects") {
                    TileGrid {
                        RouteTile("Pull requests", "arrow.triangle.pull", .ship(nil))
                        RouteTile("Cases", "lifepreserver", .cases(nil))
                        RouteTile("Reviews", "checkmark.seal", .reviews)
                        RouteTile("Deploys", "paperplane", .deploys(nil))
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Home")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                NavigationLink(value: Route.account) { Label("Account", systemImage: "person.crop.circle") }
            }
            ToolbarItem(placement: .topBarTrailing) { NewSessionButton(project: nil) }
        }
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .refreshable { await load() }
    }

    /// A session that already waits or runs above is not listed a second time.
    private func recent(_ content: Content) -> [SessionRow] {
        let shown = Set((content.today.waiting ?? []).compactMap(\.sessionId) + content.runs.map(\.sessionId))
        return (content.today.sessions ?? []).filter { !shown.contains($0.sessionId) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            async let projects: ProjectList? = try? model.get(UserAPI.path("projects"))
            async let chats: AgentChatList? = model.gates?.canProjectAgent() == true
                ? try? model.get(UserAPI.path("agent-chats"))
                : nil
            let today: TodayBoard = try await model.get(UserAPI.path("today"))
            let list = await projects
            let chatList = await chats
            state = .loaded(Content(today: today, runs: list?.runs ?? [], projects: list?.projects ?? [], chats: chatList?.chats ?? []))
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

/// The person's chats with each project's agent, latest conversation first.
struct AgentChatsSection: View {
    @Environment(AppModel.self) private var model
    let projects: [ProjectList.ProjectName]
    let chats: [AgentChatRow]
    let runs: [ActiveRun]

    var body: some View {
        Section("Agents") {
            ForEach(rows) { row in
                HStack(alignment: .center, spacing: 8) {
                    NavigationLink(value: Route.projectAgent(row.project.name)) {
                        VStack(alignment: .leading, spacing: 3) {
                            HStack {
                                Text(row.project.name).font(.headline)
                                Spacer(minLength: 8)
                                if row.busy == nil, let at = row.chat?.at, !at.isEmpty {
                                    Text(DisplayDate.text(at)).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            if let busy = row.busy {
                                Label(busy.activity?.isEmpty == false ? busy.activity ?? "Working" : "Working", systemImage: "ellipsis")
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(2)
                            } else {
                                Text(said(row.chat)).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                            }
                            let line = FactLine.text(
                                states: [row.running > 0 ? "\(row.running) running" : nil, (row.project.checksFailing ?? 0) > 0 ? "\(row.project.checksFailing ?? 0) failing" : nil],
                                facts: [(row.project.openPRs ?? 0) > 0 ? "\(row.project.openPRs ?? 0) open PR" : nil]
                            )
                            if !line.characters.isEmpty { Text(line).font(.footnote).foregroundStyle(.secondary) }
                        }
                    }
                    // Not a second link: a list row follows all of its links on one tap.
                    Button { model.pendingRoute = .project(row.project.name) } label: {
                        Image(systemName: "square.grid.2x2")
                            .frame(width: 44, height: 44)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("Open the project \(row.project.name)")
                }
            }
        }
    }

    private var rows: [AgentChatHomeRow] {
        projects
            .filter { $0.inactive != true }
            .map { project in
                AgentChatHomeRow(
                    project: project,
                    chat: chats.first { $0.project == project.name },
                    busy: runs.first { $0.project == project.name && $0.sessionKind == "project_agent" },
                    running: runs.filter { $0.project == project.name && $0.sessionKind != "project_agent" }.count
                )
            }
            .sorted { ($0.chat?.at ?? "") > ($1.chat?.at ?? "") }
    }

    private func said(_ chat: AgentChatRow?) -> String {
        guard let chat, let at = chat.at, !at.isEmpty else { return "No messages yet" }
        let text = MarkdownPreview.plain(chat.text)
        if !text.isEmpty { return text }
        if chat.status == "cancelled" { return "Stopped." }
        if chat.status == "error" { return "The last turn failed." }
        return ""
    }
}

private struct AgentChatHomeRow: Identifiable {
    var project: ProjectList.ProjectName
    var chat: AgentChatRow?
    var busy: ActiveRun?
    var running: Int
    var id: String { project.name }
}

struct NewSessionButton: View {
    @Environment(AppModel.self) private var model
    @Environment(Router.self) private var router
    let project: String?

    private var allowed: Bool {
        guard let gates = model.gates else { return false }
        if let project { return gates.canStart(project) }
        return (model.who?.projects ?? []).contains(where: gates.canStart)
    }

    var body: some View {
        if allowed {
            Button { router.composing = SessionDraft(project: project) } label: {
                Label("New session", systemImage: "square.and.pencil")
            }
        }
    }
}

struct WaitingSection: View {
    let board: TodayBoard
    var showsProject = true

    var body: some View {
        Section {
            if (board.waiting ?? []).isEmpty {
                Label("Nothing is waiting on you", systemImage: "checkmark.circle").foregroundStyle(.secondary)
            }
            ForEach(board.waiting ?? []) { item in
                if let route = item.route {
                    NavigationLink(value: route) { row(item) }
                } else {
                    row(item)
                }
            }
        } header: {
            Text("Waiting on you")
        } footer: {
            if let shown = board.waitingShown, let matched = board.waitingMatched, shown < matched {
                Text("Showing \(shown) of \(matched)")
            }
        }
    }

    private func row(_ item: TodayItem) -> some View {
        RecordRow(
            title: item.displayTitle,
            detail: item.decisionText,
            states: (item.reasons ?? []).map(WaitingReason.label),
            facts: [
                item.caseKey,
                (item.prNumber ?? 0) > 0 && !item.displayTitle.hasSuffix("#\(item.prNumber ?? 0)") ? "#\(item.prNumber ?? 0)" : nil,
                showsProject ? item.project : nil,
                item.updatedAt.map { DisplayDate.text($0) },
            ]
        )
    }
}

/// Pull requests that only need a person to merge them, whoever started them.
struct ReadySection: View {
    let board: TodayBoard
    let project: String?

    var body: some View {
        let rows = board.ready ?? [], old = board.oldPrs ?? 0
        if !rows.isEmpty || old > 0 {
            Section {
                ForEach(rows) { row in
                    if let owner = row.ghOwner, let repo = row.ghRepo, let number = row.number {
                        NavigationLink(value: Route.pr(owner, repo, number)) {
                            RecordRow(
                                title: row.displayTitle,
                                detail: row.mergeJob?.phase ?? row.quickReview?.summary,
                                states: [row.mergeJob != nil ? "merging" : nil, row.quickReview?.label, row.quickReview?.deep == true ? "deep review suggested" : nil],
                                facts: ["\(repo)#\(number)", project == nil && row.project != repo ? row.project : nil, row.displayOwner, row.createdAt.map { DisplayDate.text($0) }]
                            )
                        }
                    }
                }
                if old > 0 {
                    RouteRow("\(old) old pull request\(old == 1 ? "" : "s")", "clock.arrow.circlepath", .oldPulls(project))
                }
            } header: {
                Text("Ready to merge")
            } footer: {
                if let matched = board.readyMatched, rows.count < matched {
                    Text("Showing \(rows.count) of \(matched)")
                }
            }
        }
    }
}

/// Pull requests that conflict with their base branch. Resolve is on their page.
struct ConflictsSection: View {
    let board: TodayBoard
    let project: String?

    var body: some View {
        let rows = board.conflicts ?? []
        if !rows.isEmpty {
            Section {
                ForEach(rows) { row in
                    if let owner = row.ghOwner, let repo = row.ghRepo, let number = row.number {
                        NavigationLink(value: Route.pr(owner, repo, number)) {
                            RecordRow(
                                title: row.displayTitle,
                                states: [row.running == true ? "running" : nil],
                                facts: ["\(repo)#\(number)", project == nil && row.project != repo ? row.project : nil, row.displayOwner, row.createdAt.map { DisplayDate.text($0) }]
                            )
                        }
                    }
                }
            } header: {
                Text("Conflicts")
            } footer: {
                if let matched = board.conflictsMatched, rows.count < matched {
                    Text("Showing \(rows.count) of \(matched)")
                }
            }
        }
    }
}

enum WaitingReason {
    static func label(_ raw: String) -> String {
        switch raw {
        case "sla": return "SLA breached"
        case "decision": return "Needs your decision"
        case "ci": return "CI failing"
        case "review": return "Needs your review"
        default: return raw
        }
    }
}

struct ProjectsView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<ProjectsContent> = .idle

    struct ProjectsContent {
        var list: ProjectList
        var chats: [AgentChatRow]
    }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { content in
            let list = content.list
            let active = list.projects.filter { $0.inactive != true }
            let inactive = list.projects.filter { $0.inactive == true }
            List {
                if model.gates?.canProjectAgent() == true, !active.isEmpty {
                    AgentChatsSection(projects: active, chats: content.chats, runs: list.runs ?? [])
                } else {
                    ForEach(active) { link($0) }
                }
                if !inactive.isEmpty {
                    Section("Inactive") { ForEach(inactive) { link($0) } }
                }
            }
            .overlay {
                if list.projects.isEmpty {
                    ContentUnavailableView("No projects", systemImage: "square.grid.2x2", description: Text("Ask an admin to add you to a project."))
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Projects")
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func link(_ project: ProjectList.ProjectName) -> some View {
        NavigationLink(value: Route.project(project.name)) { ProjectRow(project: project) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            async let chats: AgentChatList? = model.gates?.canProjectAgent() == true
                ? try? model.get(UserAPI.path("agent-chats"))
                : nil
            let list: ProjectList = try await model.get(UserAPI.path("projects"))
            let chatList = await chats
            state = .loaded(ProjectsContent(list: list, chats: chatList?.chats ?? []))
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct ProjectHomeView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ProjectOverview> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { overview in
            List {
                if model.gates?.canProjectAgent() == true {
                    Section {
                        NavigationLink(value: Route.projectAgent(project)) {
                            Label {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("Ask the project agent")
                                    Text("It starts and follows sessions for you").font(.subheadline).foregroundStyle(.secondary)
                                }
                            } icon: {
                                Image(systemName: "sparkles")
                            }
                        }
                    }
                }
                Section {
                    TileGrid {
                        RouteTile("Sessions", "bubble.left.and.bubble.right", .sessions(project), note: note(overview.running, "running"), tone: "running")
                        RouteTile("Pull requests", "arrow.triangle.pull", .ship(project), note: pulls(overview), tone: (overview.checksFailing ?? 0) > 0 ? "failing" : "")
                        RouteTile("Cases", "lifepreserver", .cases(project), note: note(overview.casesOpen, "open"))
                        RouteTile("Issues", "smallcircle.filled.circle", .issues(project))
                    }
                }
                let runs = overview.namedRuns
                if !runs.isEmpty {
                    Section("Running now") {
                        ForEach(runs) { ActiveRunRow(run: $0, showsProject: false) }
                    }
                }
                let recent = (overview.recent ?? []).filter { row in !runs.contains { $0.sessionId == row.sessionId } }
                if !recent.isEmpty {
                    Section("Recent sessions") {
                        ForEach(recent.prefix(5)) { SessionLink(row: $0, showsProject: false) }
                    }
                }
                Section("Work") {
                    RouteRow("Waiting on you", "person.crop.circle.badge.exclamationmark", .today(project))
                    if overview.showsLinear { RouteRow("Linear", "line.diagonal", .linear(project)) }
                    if overview.showsClickUp { RouteRow("ClickUp", "checklist", .clickup(project)) }
                    if overview.showsErrors { RouteRow("Errors", "exclamationmark.triangle", .errors(project)) }
                }
                Section("Code") {
                    RouteRow("Browse code", "chevron.left.forwardslash.chevron.right", .code(project))
                    RouteRow("Commits", "clock.arrow.circlepath", .commits(project))
                    if overview.showsChecks { RouteRow("Checks", "checkmark.circle", .checks(project)) }
                    if overview.showsDeploys { RouteRow("Deploys", "paperplane", .deploys(project)) }
                    RouteRow("Actions", "play.circle", .actions(project))
                    RouteRow("Worktrees", "arrow.triangle.branch", .worktrees(project))
                }
                Section("Automation") {
                    RouteRow("Schedules", "clock", .schedules(project))
                }
                Section("Knowledge") {
                    RouteRow("Memory", "brain", .memory(project))
                    if overview.folderEnabled == true { RouteRow("Project files", "doc.on.doc", .folder(project)) }
                    if overview.showsFiles { RouteRow("Storage", "externaldrive", .files(project)) }
                }
                Section {
                    RouteRow("Spend", "chart.bar", .spend(project))
                    if model.gates?.isAdmin == true { RouteRow("Settings", "gearshape", .configProject(project)) }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project)
        .toolbar { ToolbarItem(placement: .topBarTrailing) { NewSessionButton(project: project) } }
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func note(_ count: Int?, _ word: String) -> String {
        (count ?? 0) > 0 ? "\(count ?? 0) \(word)" : ""
    }

    /// Failing checks say more than how many are open, and a tile has room for one.
    private func pulls(_ o: ProjectOverview) -> String {
        (o.checksFailing ?? 0) > 0 ? note(o.checksFailing, "failing") : note(o.openPRs, "open")
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let overview: ProjectOverview = try await model.get(UserAPI.path("projects", project))
            state = .loaded(overview)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

// MARK: Tiles

/// Large targets for the places people go most.
struct TileGrid<Content: View>: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    @ViewBuilder var content: Content

    var body: some View {
        LazyVGrid(columns: columns, spacing: 10) { content }
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)
    }

    private var columns: [GridItem] {
        typeSize.isAccessibilitySize ? [GridItem(.flexible())] : [GridItem(.adaptive(minimum: 150), spacing: 10)]
    }
}

/// A button and not a link: a list row holds several, and a link in a row
/// would take the taps of its neighbors.
struct RouteTile: View {
    @Environment(Router.self) private var router
    let title: String
    let icon: String
    let route: Route
    var note: String
    var tone: String

    init(_ title: String, _ icon: String, _ route: Route, note: String = "", tone: String = "") {
        self.title = title
        self.icon = icon
        self.route = route
        self.note = note
        self.tone = tone
    }

    var body: some View {
        Button { router.open(route) } label: {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Image(systemName: icon).font(.title3).foregroundStyle(.tint).frame(height: 26)
                    Spacer()
                    if !note.isEmpty {
                        Text(note)
                            .font(.footnote.weight(.medium))
                            .foregroundStyle(tone.isEmpty ? Color.secondary : StatusStyle.ink(tone))
                    }
                }
                Text(title).font(.subheadline.weight(.medium)).foregroundStyle(Color.primary)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 20))
            .contentShape(.rect(cornerRadius: 20))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isButton)
        .accessibilityLabel(note.isEmpty ? title : "\(title), \(note)")
    }
}

// MARK: Rows

struct ActiveRunRow: View {
    let run: ActiveRun
    var showsProject = true

    var body: some View {
        NavigationLink(value: run.route) {
            RecordRow(
                title: run.title,
                detail: run.title == run.activityText ? nil : run.activityText,
                states: ["running", (run.queueLen ?? 0) > 0 ? "\(run.queueLen ?? 0) queued" : nil],
                // Without a goal, the id tells two runs apart.
                facts: [showsProject ? run.project : nil, run.elapsed, run.goal?.isEmpty != false ? run.sessionId : nil]
            )
        }
    }
}

struct ProjectRow: View {
    let project: ProjectList.ProjectName

    var body: some View {
        let line = FactLine.text(
            states: [count(project.running, "running"), count(project.queued, "queued"), count(project.checksFailing, "failing")],
            facts: [count(project.openPRs, "open PRs"), project.lastActivity.map { DisplayDate.text($0) }]
        )
        VStack(alignment: .leading, spacing: 3) {
            Text(project.name).font(.headline)
            if !line.characters.isEmpty { Text(line).font(.footnote).foregroundStyle(.secondary) }
        }
        .padding(.vertical, 2)
    }

    private func count(_ value: Int?, _ label: String) -> String? {
        guard let value, value > 0 else { return nil }
        return "\(value) \(value == 1 && label == "open PRs" ? "open PR" : label)"
    }
}

struct SessionLink: View {
    let row: SessionRow
    var showsProject = true

    var body: some View {
        NavigationLink(value: Route.session(row.sessionId)) {
            RecordRow(title: row.displayTitle, states: row.states, facts: [
                row.caseKey, showsProject ? row.project : nil, row.lastUser ?? row.ownerName, row.updatedAt.map { DisplayDate.text($0) },
            ])
        }
    }
}

extension SessionRow {
    /// The states worth a row's space, the most urgent first.
    var states: [String?] {
        let failing = (prs ?? []).filter { $0.failing == true }.map { "#\($0.number ?? 0) CI failing" }
        let pulls = (prs ?? []).filter { $0.failing != true }.map { "#\($0.number ?? 0) \(($0.state ?? "").lowercased())" }
        let closedCase = mode == "case" && phase == "closed"
        return [running == true ? "running" : nil] + failing
            + [closedCase ? "closed" : label, closedCase ? resolution : phase, sessionKind == "imported_pr" ? "imported" : nil]
            + pulls
    }
}

extension TodayItem {
    /// A pull request to review opens as one. Everything else is a session.
    var route: Route? {
        if let sessionId, !sessionId.isEmpty { return .session(sessionId) }
        if let prUrl, let url = URL(string: prUrl) {
            // GitHub writes /owner/repo/pull/7.
            let parts = url.path.split(separator: "/").map(String.init)
            if parts.count == 4, parts[2] == "pull", let number = Int(parts[3]) { return .pr(parts[0], parts[1], number) }
        }
        if let caseKey, !caseKey.isEmpty { return .caseKey(caseKey) }
        return url.flatMap { Route(DeepLink.parse($0)) }
    }
}
