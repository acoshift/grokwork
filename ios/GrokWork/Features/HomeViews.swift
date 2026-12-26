import SwiftUI

struct HomeView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<ProjectList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                Section("Now running") {
                    if let runs = list.runs, !runs.isEmpty {
                        ForEach(runs) { ActiveRunRow(run: $0) }
                    } else {
                        Text("No active runs").foregroundStyle(.secondary)
                    }
                }
                Section("Projects") {
                    ForEach(list.projects) { project in
                        NavigationLink(value: Route.project(project.name)) {
                            ProjectRow(project: project)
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
                    NavigationLink(value: Route.account) {
                        Label(who.displayName.isEmpty ? who.role : who.displayName, systemImage: "person.crop.circle")
                    }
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
                    LazyVGrid(columns: [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)], spacing: 10) {
                        ForEach(metrics(overview), id: \.title) { MetricTile(title: $0.title, icon: $0.icon, value: $0.value) }
                    }
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                } footer: {
                    if !counts(overview).isEmpty { Text(counts(overview)) }
                }
                if let runs = overview.runs, !runs.isEmpty {
                    Section("Running") {
                        ForEach(runs) { ActiveRunRow(run: $0) }
                    }
                }
                if model.gates?.canStart(project) == true || model.gates?.canProjectAgent() == true {
                    Section {
                        if model.gates?.canStart(project) == true {
                            RouteRow("Start session", "plus.bubble", .start(project))
                        }
                        if model.gates?.canProjectAgent() == true {
                            RouteRow("Agent", "sparkles", .projectAgent(project))
                        }
                    }
                }
                Section("Work") {
                    RouteRow("Today", "sun.max", .projectSection(project, "today"))
                    RouteRow("Sessions", "bubble.left.and.bubble.right", .projectSection(project, "sessions"))
                    RouteRow("Ship", "shippingbox", .ship(project))
                    RouteRow("Cases", "lifepreserver", .cases(project))
                }
                Section("Trackers") {
                    RouteRow("Issues", "smallcircle.filled.circle", .issues(project))
                    if overview.showsLinear {
                        RouteRow("Linear", "line.diagonal", .linear(project))
                    }
                    if overview.showsClickUp {
                        RouteRow("ClickUp", "checklist", .clickup(project))
                    }
                    if overview.showsErrors {
                        RouteRow("Errors", "exclamationmark.triangle", .errors(project))
                    }
                }
                Section("Code") {
                    RouteRow("Commits", "clock.arrow.circlepath", .commits(project))
                    RouteRow("Code", "chevron.left.forwardslash.chevron.right", .code(project))
                    if overview.showsDeploys {
                        RouteRow("Deploys", "paperplane", .deploys(project))
                    }
                    RouteRow("Actions", "play.circle", .actions(project))
                }
                Section("More") {
                    if overview.showsFiles {
                        RouteRow("Files", "folder", .files(project))
                    }
                    RouteRow("Worktrees", "arrow.triangle.branch", .worktrees(project))
                    RouteRow("Spend", "chart.bar", .spend(project))
                    if model.gates?.isAdmin == true {
                        RouteRow("Settings", "gearshape", .configProject(project))
                    }
                }
                if let recent = overview.recent, !recent.isEmpty {
                    Section("Recent sessions") {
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

    private func metrics(_ o: ProjectOverview) -> [(title: String, icon: String, value: Int)] {
        [
            ("Running", "bolt.fill", o.running ?? 0),
            ("Open PRs", "arrow.triangle.pull", o.openPRs ?? 0),
            ("CI failing", "xmark.octagon.fill", o.checksFailing ?? 0),
            ("Cases", "lifepreserver", o.casesOpen ?? 0),
        ]
    }

    /// The other counts, without the zeros.
    private func counts(_ o: ProjectOverview) -> String {
        func line(_ name: String, _ rows: [(Int?, String)]) -> String {
            let shown = rows.compactMap { row in (row.0 ?? 0) > 0 ? "\(row.0 ?? 0) \(row.1)" : nil }
            return shown.isEmpty ? "" : name + shown.joined(separator: ", ")
        }
        return [
            line("", [(o.queued, "queued"), (o.draft, o.draft == 1 ? "draft PR" : "draft PRs")]),
            line("Cases: ", [
                (o.intake, "in intake"), (o.investigate, "being looked into"), (o.engineering, "with engineering"),
                (o.fixing, "fixing"), (o.shipping, "shipping"), (o.answered, "answered"), (o.closed, "closed"),
            ]),
        ].filter { !$0.isEmpty }.joined(separator: "\n")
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

struct MetricTile: View {
    let title: String
    let icon: String
    let value: Int

    var body: some View {
        HStack(alignment: .firstTextBaseline) {
            VStack(alignment: .leading, spacing: 2) {
                Text("\(value)")
                    .font(.title2.weight(.semibold).monospacedDigit())
                    .foregroundStyle(value == 0 ? .secondary : .primary)
                Text(title).font(.footnote).foregroundStyle(.secondary)
            }
            Spacer()
            Image(systemName: icon)
                .foregroundStyle(value > 0 && title == "CI failing" ? Color.red : value > 0 ? Color.accentColor : Color(.tertiaryLabel))
        }
        .padding(14)
        .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 20))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(title), \(value)")
    }
}

struct ActiveRunRow: View {
    let run: ActiveRun

    var body: some View {
        NavigationLink(value: Route.session(run.sessionId)) {
            VStack(alignment: .leading, spacing: 4) {
                Text(run.title).lineLimit(2)
                if run.title != run.activityText {
                    Text(run.activityText).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                }
                MetaRow {
                    if let queue = run.queueLen, queue > 0 {
                        StatusChip(text: "\(queue) queued")
                    } else {
                        StatusChip(text: "live")
                    }
                    if let project = run.project, !project.isEmpty { Text(project) }
                    if let elapsed = run.elapsed, !elapsed.isEmpty { Text(elapsed) }
                    // A project's own list has no goals, so the id tells its runs apart.
                    if run.goal?.isEmpty != false { Text(run.sessionId).font(.caption.monospaced()).lineLimit(1) }
                }
                .font(.caption)
                .foregroundStyle(.secondary)
            }
        }
    }
}

struct ProjectRow: View {
    let project: ProjectList.ProjectName

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(project.name).font(.headline)
                if project.inactive == true { StatusChip(text: "inactive") }
            }
            MetaRow(spacing: 10) {
                count(project.running, "running", .blue)
                count(project.queued, "queued", .orange)
                count(project.openPRs, "open PRs", .secondary)
                count(project.checksFailing, "failing", .red)
                Text("\(project.sessions ?? 0) session\((project.sessions ?? 0) == 1 ? "" : "s")").foregroundStyle(.secondary)
                if let last = project.lastActivity, !last.isEmpty {
                    Text(DisplayDate.text(last)).foregroundStyle(.secondary)
                }
            }
            .font(.footnote)
        }
    }

    @ViewBuilder
    private func count(_ value: Int?, _ label: String, _ color: Color) -> some View {
        if let value, value > 0 { Text("\(value) \(label)").foregroundStyle(color) }
    }
}

struct SessionRowLabel: View {
    let row: SessionRow

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(row.displayTitle).lineLimit(2)
            if let prompt = row.lastPrompt, !prompt.isEmpty, prompt != row.displayTitle {
                Text(prompt)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            MetaRow {
                SessionRowState(row: row)
                ForEach(row.prs ?? []) { pr in
                    StatusChip(text: pr.failing == true ? "#\(pr.number ?? 0) CI failing" : "#\(pr.number ?? 0) \((pr.state ?? "").lowercased())")
                }
                if let project = row.project { Text(project) }
                if let user = row.lastUser, !user.isEmpty { Text(user) }
                if let turns = row.turnCount { Text("\(turns) turn\(turns == 1 ? "" : "s")") }
                if let updated = row.updatedAt, !updated.isEmpty { Text(DisplayDate.text(updated)) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }
}

struct SessionRowState: View {
    let row: SessionRow
    var body: some View {
        if row.running == true { StatusChip(text: "running") }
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
        if row.mode == "case", row.phase != "closed", row.label?.isEmpty == false, let phase = row.phase, !phase.isEmpty {
            StatusChip(text: phase)
        }
        if row.sessionKind == "imported_pr" { StatusChip(text: "imported") }
    }
}
