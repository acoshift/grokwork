import SwiftUI

struct HomeView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<ProjectList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                Section("Now running") {
                    if let runs = list.runs, !runs.isEmpty {
                        ForEach(runs) { run in
                            NavigationLink(value: Route.session(run.sessionId)) {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(run.sessionId).font(.headline.monospaced())
                                    HStack {
                                        if let project = run.project, !project.isEmpty { Text(project) }
                                        if let elapsed = run.elapsed, !elapsed.isEmpty { Text(elapsed) }
                                        if let queue = run.queueLen, queue > 0 {
                                            StatusChip(text: "\(queue) queued")
                                        } else {
                                            StatusChip(text: "live")
                                        }
                                    }
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                }
                            }
                        }
                    } else {
                        Text("No active runs").foregroundStyle(.secondary)
                    }
                }
                Section("Projects") {
                    ForEach(list.projects) { project in
                        NavigationLink(value: Route.project(project.name)) {
                            VStack(alignment: .leading, spacing: 4) {
                                HStack {
                                    Text(project.name).font(.headline)
                                    if project.inactive == true { StatusChip(text: "inactive") }
                                }
                                Text("running \(project.running ?? 0) · queued \(project.queued ?? 0) · open PRs \(project.openPRs ?? 0) · CI failing \(project.checksFailing ?? 0)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                Text("\(project.sessions ?? 0) session\((project.sessions ?? 0) == 1 ? "" : "s") · \((project.lastActivity?.isEmpty == false) ? (project.lastActivity ?? "no activity yet") : "no activity yet")")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            }
            .overlay {
                if list.projects.isEmpty {
                    ContentUnavailableView("No projects", systemImage: "folder")
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Projects")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let who = model.who {
                    Text(who.displayName.isEmpty ? who.role : who.displayName)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            let list: ProjectList = try await model.get(UserAPI.path("projects"))
            state = .loaded(list)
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
                Section {
                    LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 8) {
                        metric("Running", overview.running)
                        metric("Queued", overview.queued)
                        metric("Open PRs", overview.openPRs)
                        metric("Failing", overview.checksFailing)
                        metric("Cases", overview.casesOpen)
                        metric("Intake", overview.intake)
                        metric("Looking into it", overview.investigate)
                        metric("With engineering", overview.engineering)
                        metric("Draft", overview.draft)
                        metric("Closed", overview.closed)
                        metric("Answered", overview.answered)
                        metric("Fixing", overview.fixing)
                        metric("Shipping", overview.shipping)
                    }
                    .listRowBackground(Color.clear)
                }
                if let runs = overview.runs, !runs.isEmpty {
                    Section("Running") {
                        ForEach(runs) { run in
                            NavigationLink(value: Route.session(run.sessionId)) {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(run.sessionId).font(.headline.monospaced())
                                    HStack {
                                        if let elapsed = run.elapsed, !elapsed.isEmpty { Text(elapsed) }
                                        if let activity = run.activity, !activity.isEmpty { Text(activity) }
                                        if let queue = run.queueLen, queue > 0 {
                                            StatusChip(text: "\(queue) queued")
                                        } else {
                                            StatusChip(text: "live")
                                        }
                                    }
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
                Section("Workspace") {
                    if model.gates?.canStart(project) == true {
                        NavigationLink("Start session", value: Route.start(project))
                    }
                    if model.gates?.canProjectAgent() == true {
                        NavigationLink("Agent", value: Route.projectAgent(project))
                    }
                    NavigationLink("Today", value: Route.projectSection(project, "today"))
                    NavigationLink("Sessions", value: Route.projectSection(project, "sessions"))
                    NavigationLink("Ship", value: Route.ship(project))
                    NavigationLink("Cases", value: Route.cases(project))
                    NavigationLink("Issues", value: Route.issues(project))
                    NavigationLink("Linear", value: Route.linear(project))
                    NavigationLink("ClickUp", value: Route.clickup(project))
                    NavigationLink("Errors", value: Route.errors(project))
                    NavigationLink("Commits", value: Route.commits(project))
                    NavigationLink("Code", value: Route.code(project))
                    NavigationLink("Deploys", value: Route.deploys(project))
                    NavigationLink("Actions", value: Route.actions(project))
                    NavigationLink("Files", value: Route.files(project))
                    NavigationLink("Worktrees", value: Route.worktrees(project))
                    NavigationLink("Spend", value: Route.spend(project))
                    if model.gates?.isAdmin == true {
                        NavigationLink("Settings", value: Route.configProject(project))
                    }
                }
                if let recent = overview.recent, !recent.isEmpty {
                    Section("Recent") {
                        Text("\(overview.recentShown ?? recent.count) shown")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        ForEach(recent) { row in
                            NavigationLink(value: Route.session(row.sessionId)) {
                                SessionRowLabel(row: row)
                            }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project)
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func metric(_ title: String, _ value: Int?) -> some View {
        OpaqueCard {
            VStack(alignment: .leading) {
                Text(title).font(.caption).foregroundStyle(.secondary)
                Text("\(value ?? 0)").font(.title2.weight(.semibold))
            }
        }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            let overview: ProjectOverview = try await model.get(UserAPI.path("projects", project))
            state = .loaded(overview)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct ProjectSectionView: View {
    let project: String
    let section: String

    var body: some View {
        switch section {
        case "today": TodayView(project: project)
        case "sessions": SessionsView(project: project)
        default: Text(section)
        }
    }
}

struct SessionRowLabel: View {
    let row: SessionRow
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(row.displayTitle)
                .font(.body)
                .lineLimit(2)
            HStack {
                Text(row.sessionId).font(.caption.monospaced())
                if let project = row.project { Text(project) }
                SessionRowState(row: row)
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            HStack {
                if let turns = row.turnCount { Text("\(turns) turns") }
                if let user = row.lastUser, !user.isEmpty { Text(user) }
                if let updated = row.updatedAt, !updated.isEmpty { Text(updated) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            if let prompt = row.lastPrompt, !prompt.isEmpty {
                Text(prompt)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            if let prs = row.prs, !prs.isEmpty {
                HStack {
                    ForEach(prs) { pr in
                        StatusChip(text: pr.failing == true ? "#\(pr.number ?? 0) CI failing" : "#\(pr.number ?? 0) \(pr.state ?? "")")
                    }
                }
            }
        }
    }
}

struct SessionRowState: View {
    let row: SessionRow
    var body: some View {
        HStack {
            if row.mode == "case", row.phase == "closed" {
                StatusChip(text: "closed")
                if let resolution = row.resolution, !resolution.isEmpty {
                    StatusChip(text: resolution)
                }
            } else if let label = row.label, !label.isEmpty {
                StatusChip(text: label)
            } else if let phase = row.phase, !phase.isEmpty {
                StatusChip(text: phase)
            }
            if row.mode == "case", row.phase != "closed", let phase = row.phase, !phase.isEmpty {
                StatusChip(text: phase)
            }
            if row.running == true { StatusChip(text: "running") }
            if row.sessionKind == "imported_pr" { StatusChip(text: "imported") }
        }
    }
}
