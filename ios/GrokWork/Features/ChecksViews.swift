import SwiftUI

/// Check runs of a project that this server ran.
struct ChecksBoardView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ChecksList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                if list.enabled != true {
                    Text("Checks of pull requests are turned off for this project.")
                        .foregroundStyle(.secondary)
                } else if let waiting = list.waiting, !waiting.isEmpty {
                    Text(waiting).foregroundStyle(.secondary)
                }
                ForEach(list.runs) { run in
                    NavigationLink(value: Route.checkRun(project, run.id)) {
                        RecordRow(
                            title: run.heading,
                            states: [run.status],
                            facts: [
                                run.of,
                                run.session?.isEmpty == false ? nil : run.shortSha,
                                run.checks.filter { $0.status == "failed" }.map(\.name).joined(separator: ", ").nilIfEmpty,
                                ChecksStatus.took(run.seconds).nilIfEmpty,
                                run.queuedAt.map { DisplayDate.text($0) },
                            ]
                        )
                    }
                }
            }
            .overlay {
                if list.runs.isEmpty {
                    ContentUnavailableView(
                        "Nothing was checked yet",
                        systemImage: "checkmark.circle",
                        description: Text("A pull request needs a .grokwork/checks.yaml in its commit.")
                    )
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Checks")
        .navigationSubtitle(project)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                NavigationLink(value: Route.checksFile(project)) {
                    Label("Checks file", systemImage: "doc.text")
                }
            }
            if model.gates?.isAdmin == true {
                ToolbarItem(placement: .topBarTrailing) {
                    NavigationLink(value: Route.configProject(project)) {
                        Label("Settings", systemImage: "gearshape")
                    }
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 8) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let list: ChecksList = try await model.get(UserAPI.path("projects", project, "checks"))
            state = .loaded(list)
        } catch {
            if !silent, !DiffFileLoad.isCancellation(error) { state = .failed(error.localizedDescription) }
        }
    }
}

struct ChecksRunView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let runId: String
    @State private var state: LoadState<ChecksRun> = .idle
    @State private var picked: String?
    @State private var log: ChecksLog?
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { run in
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    RecordRow(
                        title: run.heading,
                        states: [run.status],
                        facts: [run.of, run.session?.isEmpty == false ? nil : run.shortSha, run.queuedAt.map { DisplayDate.text($0) }]
                    )
                    if let waiting = run.waiting, !waiting.isEmpty { Text(waiting).foregroundStyle(.secondary) }
                    if let note = run.note, !note.isEmpty {
                        Text(note).foregroundStyle(run.status == "failed" ? Color.red : Color.secondary)
                    }
                    if let session = run.session, !session.isEmpty {
                        RouteRow("Session", "bubble.left.and.bubble.right", .session(session))
                    } else if let owner = run.owner, let repo = run.repo, let number = run.number, number > 0 {
                        RouteRow("Pull request", "arrow.triangle.pull", .pr(owner, repo, number))
                    }
                    if !run.ended, model.gates?.canStart(project) == true {
                        ConfirmButton(title: "Stop", message: "Stop this check run?", icon: "stop.circle") {
                            Task { await stop() }
                        }
                    }
                }
                if !run.checks.isEmpty {
                    Section("Checks") {
                        ForEach(run.checks) { check in
                            Button {
                                picked = check.name
                                Task { await loadLog(check) }
                            } label: {
                                RecordRow(
                                    title: check.name,
                                    states: [check.status],
                                    facts: [
                                        (check.exitCode ?? 0) != 0 ? "exit \(check.exitCode ?? 0)" : nil,
                                        ChecksStatus.took(check.seconds).nilIfEmpty,
                                    ]
                                )
                            }
                            .foregroundStyle(.primary)
                        }
                    }
                    if let check = selected(run) {
                        Section(check.name) {
                            if let err = check.error, !err.isEmpty { Text(err).foregroundStyle(.red) }
                            if let from = check.from, !from.isEmpty {
                                NavigationLink(value: Route.checkRun(project, from)) {
                                    Text("It passed on the same files before, so it did not run again.")
                                }
                            }
                            if check.status == "skipped" {
                                Text("The change touches none of this check’s paths.").foregroundStyle(.secondary)
                            } else {
                                if check.logCut == true {
                                    Text("It printed more than is kept, so the middle of its log is missing.")
                                        .font(.footnote)
                                        .foregroundStyle(.secondary)
                                }
                                if let log {
                                    Text(log.log?.isEmpty == false ? log.log ?? "" : "No log yet.")
                                        .font(.caption.monospaced())
                                        .textSelection(.enabled)
                                    if log.clipped == true {
                                        Text("Showing the tail only").font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                            if let command = check.run, !command.isEmpty {
                                Text(command).font(.caption.monospaced()).textSelection(.enabled)
                            }
                        }
                    }
                }
                Section("Details") {
                    if let branch = run.branch, !branch.isEmpty { LabeledContent("Branch", value: branch) }
                    if let base = run.base, !base.isEmpty { LabeledContent("Into", value: base) }
                    if run.session?.isEmpty != false, let sha = run.sha, !sha.isEmpty {
                        LabeledContent("Commit") { Text(sha).font(.footnote.monospaced()).textSelection(.enabled) }
                    }
                    LabeledContent("Started by", value: run.startedBy)
                    if let baseSha = run.baseSha, !baseSha.isEmpty, let base = run.base, !base.isEmpty {
                        LabeledContent("Checked with", value: run.conflict == true
                            ? "The branch alone, because it conflicts"
                            : "\(base) at \(String(baseSha.prefix(7)))\(run.merged == true ? ", merged" : "")")
                    }
                    if let queued = run.queuedAt { LabeledContent("Queued", value: DisplayDate.text(queued)) }
                    if let started = run.startedAt, !started.isEmpty { LabeledContent("Started", value: DisplayDate.text(started)) }
                    let took = ChecksStatus.took(run.seconds)
                    if !took.isEmpty { LabeledContent("Took", value: took) }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Check run")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .autoRefresh(every: 5) {
            if case .loaded(let run) = state, !run.ended { await load(silent: true) }
        }
        .refreshable { await load() }
    }

    private func selected(_ run: ChecksRun) -> ServerCheck? {
        if let picked, let check = run.checks.first(where: { $0.name == picked }) { return check }
        for status in ["failed", "running", "passed"] {
            if let check = run.checks.first(where: { $0.status == status }) { return check }
        }
        return run.checks.first
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let run: ChecksRun = try await model.get(UserAPI.path("projects", project, "checks", runId))
            state = .loaded(run)
            if let check = selected(run), check.status != "skipped" {
                await loadLog(check)
            }
        } catch {
            if !silent, !DiffFileLoad.isCancellation(error) { state = .failed(error.localizedDescription) }
        }
    }

    private func loadLog(_ check: ServerCheck) async {
        guard check.status != "skipped" else { log = nil; return }
        do {
            log = try await model.get(UserAPI.path("projects", project, "checks", runId, "log"), query: ["check": check.name])
        } catch {
            if !DiffFileLoad.isCancellation(error) { self.error = error.localizedDescription }
        }
    }

    private func stop() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "checks", runId, "stop")) as JSONValue
            error = nil
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

/// The checks file on the main branch of each repository.
struct ChecksFileView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ChecksFiles> = .idle
    @State private var writing: String?
    @State private var modelName = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { files in
            List {
                ForEach(files.repos) { repo in
                    Section {
                        if let error = repo.error, !error.isEmpty {
                            RecordRow(title: "The file cannot be used", detail: error, states: ["failed"])
                        } else if repo.checks.isEmpty {
                            Text("This repository has no \(files.file) yet, so nothing is checked.")
                                .foregroundStyle(.secondary)
                        } else {
                            ForEach(repo.checks) { check in
                                RecordRow(
                                    title: check.name,
                                    detail: check.run?.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "\n", with: " · "),
                                    facts: [check.paths?.isEmpty == false ? "when \(check.paths?.joined(separator: ", ") ?? "") changes" : "always"]
                                )
                            }
                        }
                        if model.gates?.canStartFixMode(project) == true {
                            Button(repo.found == true ? "Improve…" : "Write it…") {
                                modelName = ""
                                writing = repo.repo
                            }
                        }
                    } header: {
                        Text(files.repos.count > 1 ? "Checks in \(repo.repo)" : "Checks")
                    } footer: {
                        Text("From \(files.file) on the main branch. Pull requests and sessions run the file that they have themselves.")
                    }
                }
                if files.repos.isEmpty {
                    Text("The project has no repository yet.").foregroundStyle(.secondary)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Checks file")
        .navigationSubtitle(project)
        .sheet(item: Binding(
            get: { writing.map { ChecksWriteDraft(repo: $0) } },
            set: { writing = $0?.repo }
        )) { draft in
            FormSheet(
                title: "Write the checks",
                confirm: "Start session",
                note: "An agent reads the repository’s workflows, writes the checks file, and tries each check. You review the change before it merges."
            ) {
                var body: [String: Any] = ["repo": draft.repo]
                if !modelName.isEmpty { body["model"] = modelName }
                let result: StartResult = try await model.post(UserAPI.path("projects", project, "checks-file"), body: body)
                await model.focusSession(result.sessionId, startedOrContinued: true)
                model.pendingLink = .session(result.sessionId)
            } fields: {
                if model.gates?.canShip(project) == true {
                    ModelPicker(project: project, selection: $modelName)
                }
            }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "checks-file")))
        } catch {
            if !DiffFileLoad.isCancellation(error) { state = .failed(error.localizedDescription) }
        }
    }
}

private struct ChecksWriteDraft: Identifiable {
    var repo: String
    var id: String { repo }
}

/// Checks of one pull request that run on this server.
struct PRServerChecksSection: View {
    @Environment(AppModel.self) private var model
    let checks: PRServerChecks
    let project: String
    let owner: String
    let repo: String
    let number: Int
    let open: Bool
    let reload: () async -> Void
    @State private var error: String?

    var body: some View {
        let run = checks.run
        let busy = run.map { !$0.ended } ?? false
        let canRun = open && model.gates?.canStart(project) == true
        Section {
            if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            if let waiting = checks.waiting, !waiting.isEmpty, busy || run == nil {
                Text(waiting).foregroundStyle(.secondary)
            }
            if let run {
                if let note = run.note, !note.isEmpty { Text(note).foregroundStyle(.secondary) }
                if checks.reports == true, let report = run.reportError, !report.isEmpty {
                    RecordRow(title: "GitHub was not told", detail: report, states: ["failed"])
                }
                if run.ownFile == true {
                    Text("This pull request changes its own checks. Read .grokwork/checks.yaml in it before you trust them.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                if run.conflict == true, let base = run.base {
                    Text("It conflicts with \(base), so only the branch itself was checked.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                ForEach(run.checks) { check in
                    NavigationLink(value: Route.checkRun(project, run.id)) {
                        RecordRow(
                            title: check.name,
                            states: [check.status],
                            facts: [
                                ChecksStatus.took(check.seconds).nilIfEmpty,
                                check.from?.isEmpty == false ? "from an earlier run" : nil,
                                check.error,
                            ]
                        )
                    }
                }
                NavigationLink(value: Route.checkRun(project, run.id)) {
                    RecordRow(
                        title: run.shortSha,
                        states: [checks.old == true ? "Older commit" : run.status],
                        facts: [run.queuedAt.map { DisplayDate.text($0) }]
                    )
                }
            } else {
                Text("Nothing was checked yet. A new commit is found within two minutes.")
                    .foregroundStyle(.secondary)
            }
            if canRun, let run, busy {
                Button("Stop") { Task { await stop(run.id) } }
            } else if canRun {
                Button(run == nil ? "Run" : "Run again") { Task { await start() } }
            }
        } header: {
            Text("Checks on this server")
        } footer: {
            Text(checks.reports == true
                 ? "GitHub shows these results as grokwork."
                 : "On trial: GitHub does not see these results, and they block nothing.")
        }
    }

    private func start() async {
        do {
            _ = try await model.post(UserAPI.path("prs", owner, repo, String(number), "checks")) as JSONValue
            error = nil
            await reload()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func stop(_ id: String) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "checks", id, "stop")) as JSONValue
            error = nil
            await reload()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private extension String {
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
