import SwiftUI

struct DeploysView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var projectState: LoadState<DeployList> = .idle
    @State private var globalState: LoadState<DeployBoard> = .idle
    @State private var env = ""
    @State private var ref = ""
    @State private var expectSha = ""
    @State private var service = ""
    @State private var owner = ""
    @State private var repo = ""
    @State private var environments: [String] = []
    @State private var gated: [String: Bool] = [:]
    @State private var repos: [GitHubRepoRef] = []
    @State private var rows: [DeployPipelineRow] = []
    @State private var shownSha = ""
    @State private var pipelineError: String?
    @State private var notConfigured = false
    @State private var deployEnabled: Bool?
    @State private var manifestPath = ""
    @State private var requirements = ""
    @State private var modelName = ""
    @State private var message: String?
    @State private var plannedCell: DeployPipelineCell?
    @State private var plannedService = ""

    var body: some View {
        VStack(spacing: 0) {
            List {
                if let project {
                    Section {
                        if repos.count > 1 || !manifestPath.isEmpty {
                            VStack(alignment: .leading, spacing: 2) {
                                CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo)
                                if !manifestPath.isEmpty {
                                    Text(manifestPath)
                                        .font(.caption.monospaced())
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                        }
                        if let pipelineError, !pipelineError.isEmpty {
                            Text(pipelineError).font(.caption).foregroundStyle(.red)
                        }
                        if notConfigured {
                            Text(DeployListChrome.noPipelineHeading).font(.headline)
                        }
                        ForEach(rows) { row in
                            VStack(alignment: .leading, spacing: 4) {
                                HStack(alignment: .firstTextBaseline, spacing: 8) {
                                    Text(row.service).font(.headline)
                                    if let dir = row.dir, !dir.isEmpty {
                                        Text(dir).font(.caption.monospaced()).foregroundStyle(.secondary)
                                    }
                                }
                                HStack {
                                    ForEach(row.cells ?? [], id: \.env) { cell in
                                        VStack(alignment: .leading, spacing: 2) {
                                            Button {
                                                service = row.service
                                                env = cell.env ?? env
                                                if !shownSha.isEmpty { expectSha = shownSha }
                                            } label: {
                                                Text(cell.cellLabel)
                                                    .font(.caption)
                                            }
                                            .disabled(cell.deployable != true)
                                            if cell.deployable == true, let planned = cell.planned, !planned.isEmpty {
                                                Button("Planned steps") {
                                                    plannedService = row.service
                                                    plannedCell = cell
                                                }
                                                .font(.caption)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        if model.gates?.canDeploy() == true, deployEnabled == false {
                            Text(DeployListChrome.deploysOffNotice).font(.caption).foregroundStyle(.secondary)
                        }
                        if DeployListChrome.showTrigger(canDeploy: model.gates?.canDeploy() == true, deployEnabled: deployEnabled, notConfigured: notConfigured) {
                            if environments.isEmpty {
                                TextField("Environment", text: $env)
                            } else {
                                Picker("Environment", selection: $env) {
                                    ForEach(environments, id: \.self) { Text($0).tag($0) }
                                }
                            }
                            TextField("Service", text: $service)
                                .textInputAutocapitalization(.never)
                            TextField("Ref", text: $ref)
                            TextField(selectedGated ? "expectSha (required)" : "expectSha", text: $expectSha)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            ConfirmButton(title: "Trigger deploy", message: deployConfirm, role: nil) {
                                Task { await trigger(project) }
                            }
                            .disabled((selectedGated && expectSha.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) || service.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        }
                        if let message { Text(message).font(.caption) }
                    }
                    switch projectState {
                    case .idle, .loading:
                        ProgressView()
                    case .failed(let message):
                        Text(message).foregroundStyle(.red)
                        Button("Retry") { Task { await load() } }
                    case .loaded(let list):
                        Section(DeployListChrome.recentRunsHeading) {
                            ForEach(list.runs) { run in
                                NavigationLink(value: Route.deploy(project, run.id)) {
                                    VStack(alignment: .leading) {
                                        Text("\(run.env ?? "") \(run.status ?? "")")
                                        Text(run.displayTitle).font(.caption).foregroundStyle(.secondary)
                                        HStack {
                                            if let when = run.queuedAt, !when.isEmpty { Text(when) }
                                            if let service = run.service, !service.isEmpty { Text(service) }
                                            if let sha = run.shortSha, !sha.isEmpty { Text(sha).font(.caption.monospaced()) }
                                            if let actor = run.displayActor { Text(actor) }
                                            if let superseded = run.supersededBy, !superseded.isEmpty {
                                                StatusChip(text: "superseded")
                                            }
                                        }
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                    if model.gates?.canGenerateDeploy(project) == true {
                        Section {
                            TextField("Requirements", text: $requirements, axis: .vertical)
                            ModelPicker(project: project, selection: $modelName)
                            Button("Generate pipeline") { Task { await generate(project) } }
                        }
                    }
                } else {
                    switch globalState {
                    case .idle, .loading:
                        ProgressView()
                    case .failed(let message):
                        Text(message).foregroundStyle(.red)
                        Button("Retry") { Task { await load() } }
                    case .loaded(let board):
                        Section {
                            Text("Lanes \(board.lanes.count)")
                            Text(DeployBoardChrome.lanesHint(projects: board.projects))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            Text("Live \(board.live ?? 0)")
                            Text("Needs attention \(board.attention ?? 0)")
                        }
                        ForEach(board.lanes) { lane in
                            if !lane.openRunId.isEmpty {
                                NavigationLink(value: Route.deploy(lane.project, lane.openRunId)) {
                                    deployLaneRow(lane)
                                }
                            } else {
                                deployLaneRow(lane)
                            }
                        }
                        if board.truncated == true {
                            Text(DeployBoardChrome.truncatedNotice(scanLimit: board.scanLimit))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .listSectionSpacing(.compact)
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            Color.clear
                .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                .accessibilityHidden(true)
        }
        .navigationTitle(project.map { "\($0) Deploys" } ?? "Deploys")
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .onChange(of: repo) { _, _ in Task { await load() } }
        .refreshable { await load() }
        .sheet(isPresented: Binding(
            get: { plannedCell != nil },
            set: { if !$0 { plannedCell = nil } }
        )) {
            NavigationStack {
                List {
                    ForEach(plannedCell?.planned ?? []) { step in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(step.name ?? "").font(.headline)
                                if !DeployListChrome.timeoutLabel(step.timeoutMs).isEmpty {
                                    Text(DeployListChrome.timeoutLabel(step.timeoutMs)).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            if let command = step.command, !command.isEmpty {
                                Text(command).font(.caption.monospaced()).textSelection(.enabled)
                            }
                        }
                    }
                }
                .navigationTitle("\(plannedService) → \(plannedCell?.env ?? "")")
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Done") { plannedCell = nil }
                    }
                }
            }
        }
    }

    private func load(silent: Bool = false) async {
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            if let project {
                if !silent { projectState = .loading }
                let asked = RepoQuery.build(owner: owner, repo: repo)
                let list: DeployList = try await model.get(UserAPI.path("projects", project, "deploys"), query: asked)
                if silent {
                    // Only what is shown. The trigger form keeps the commit the
                    // person was reading, so a gated deploy still names it.
                    if asked == RepoQuery.build(owner: owner, repo: repo) { projectState = .loaded(list) }
                    return
                }
                environments = list.environments ?? []
                repos = list.repos ?? []
                rows = list.rows ?? []
                shownSha = list.sha ?? ""
                pipelineError = list.pipelineError
                notConfigured = list.notConfigured == true
                deployEnabled = list.deployEnabled
                manifestPath = list.manifestPath ?? DeployListChrome.defaultManifestPath
                if owner.isEmpty { owner = list.owner ?? owner }
                if repo.isEmpty { repo = list.repo ?? repo }
                if ref.isEmpty { ref = list.ref ?? ref }
                if expectSha.isEmpty { expectSha = shownSha }
                if service.isEmpty { service = rows.first?.service ?? "" }
                gated = list.gated ?? [:]
                if env.isEmpty { env = environments.first ?? "" }
                projectState = .loaded(list)
            } else {
                if !silent { globalState = .loading }
                globalState = .loaded(try await model.get(UserAPI.path("deploys")))
            }
        } catch {
            if silent { return }
            if project != nil {
                projectState = .failed(error.localizedDescription)
            } else {
                globalState = .failed(error.localizedDescription)
            }
        }
    }

    private func deployLaneRow(_ lane: DeployLane) -> some View {
        VStack(alignment: .leading) {
            Text("\(lane.project) · \(lane.service ?? "") · \(lane.env ?? "")")
            if let repo = lane.repo, !repo.isEmpty {
                Text(repo).font(.caption.monospaced()).foregroundStyle(.secondary)
            }
            if let subject = lane.subject, !subject.isEmpty {
                Text(subject).font(.caption).foregroundStyle(.secondary)
            }
            if !lane.displaySHA.isEmpty {
                Text(lane.displaySHA)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            HStack {
                Text(lane.liveLabel).lineLimit(1)
                if let status = lane.latestStatus, !status.isEmpty { Text(status).lineLimit(1) }
                Spacer(minLength: 8)
                if let actor = lane.actor, !actor.isEmpty { Text(actor).lineLimit(1) }
                if let age = lane.age, !age.isEmpty { Text(age).lineLimit(1) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }

    private var selectedGated: Bool { gated[env] == true }

    private var deployConfirm: String {
        let sha = expectSha.trimmingCharacters(in: .whitespacesAndNewlines)
        if selectedGated {
            return "Deploy \(ref.isEmpty ? "the selected ref" : ref) to \(env) at \(sha.isEmpty ? "the shown commit" : sha)? This environment is gated and requires expectSha. If the branch has moved, the deploy is refused."
        }
        if sha.isEmpty {
            return "Trigger a deploy of \(ref.isEmpty ? "the selected ref" : ref) to \(env.isEmpty ? "this environment" : env)?"
        }
        return "Deploy \(ref.isEmpty ? "the selected ref" : ref) to \(env.isEmpty ? "this environment" : env) at \(sha)?"
    }

    private func trigger(_ project: String) async {
        do {
            guard let body = DeployTriggerBody.build(
                service: service, env: env, ref: ref, owner: owner, repo: repo,
                expectSha: expectSha, gated: selectedGated
            ) else {
                message = "A gated environment requires expectSha."
                return
            }
            _ = try await model.post(UserAPI.path("projects", project, "deploys"), body: body) as JSONValue
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func generate(_ project: String) async {
        var body: [String: Any] = [:]
        let trimmed = requirements.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { body["requirements"] = trimmed }
        if !modelName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { body["model"] = modelName }
        RepoQuery.put(&body, owner: owner, repo: repo)
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "deploys", "generate"), body: body) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        }
    }
}

struct DeployDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let runId: String
    @State private var run: DeployRun?
    @State private var log: DeployLog?
    @State private var fullLog = false
    @State private var error: String?

    var body: some View {
        List {
            if let run {
                Text(run.displayTitle).font(.title3)
                Text("\(run.service ?? "") → \(run.env ?? "") · \(run.status ?? "")")
                if let runError = run.error, !runError.isEmpty {
                    Text(runError).font(.caption).foregroundStyle(.red)
                }
                if let ref = run.ref, !ref.isEmpty {
                    Text("ref \(ref)").font(.caption.monospaced())
                }
                if let actor = run.displayActor {
                    Text("by \(actor)").font(.caption)
                }
                Text(run.sha ?? "").font(.caption.monospaced())
                if let redeploy = run.redeployOf, !redeploy.isEmpty {
                    Text("redeploy").font(.caption)
                }
                if run.refCheck == "waived_redeploy" {
                    Text("ref check waived").font(.caption).foregroundStyle(.secondary)
                }
                if let steps = run.steps, !steps.isEmpty {
                    Section("Steps") {
                        ForEach(steps) { step in
                            VStack(alignment: .leading) {
                                Text("\(step.name ?? "") · \(step.status ?? "")")
                                if let exit = step.exitCode {
                                    Text("exit \(exit)").font(.caption.monospaced()).foregroundStyle(.secondary)
                                }
                                if let err = step.error, !err.isEmpty {
                                    Text(err).font(.caption).foregroundStyle(.secondary)
                                }
                                if step.logTrunc == true {
                                    Text("truncated").font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
                Button("Full log") { Task { await loadFullLog() } }
                if DeployRunGate.showCancel(canDeploy: model.gates?.canDeploy() == true, status: run.status) {
                    ConfirmButton(title: "Cancel deploy", message: "Cancel this deploy run?") {
                        Task { await cancel() }
                    }
                }
                if DeployRunGate.showRedeploy(canDeploy: model.gates?.canDeploy() == true, status: run.status) {
                    ConfirmButton(title: "Redeploy", message: "Redeploy this run's pinned SHA?", role: nil) {
                        Task { await redeploy() }
                    }
                }
            }
            if let log {
                Section("Log") {
                    Text(log.log ?? "")
                        .font(.caption.monospaced())
                        .textSelection(.enabled)
                    if log.clipped == true {
                        Text(DeployListChrome.clippedTailNotice).font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
            if let error { Text(error).foregroundStyle(.red) }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Deploy")
        .task { await load() }
        .autoRefresh(every: 3) {
            // A finished run does not change, and a full log stays on screen.
            if DeployRunState.isActive(run?.status) { await load(silent: true) }
        }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        do {
            run = try await model.get(UserAPI.path("projects", project, "deploys", runId))
            log = try await model.get(UserAPI.path("projects", project, "deploys", runId, "log"), query: fullLog ? ["full": "1"] : [:])
        } catch {
            if silent { return }
            self.error = error.localizedDescription
        }
    }

    private func loadFullLog() async {
        fullLog = true
        do {
            log = try await model.get(UserAPI.path("projects", project, "deploys", runId, "log"), query: ["full": "1"])
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func cancel() async {
        _ = try? await model.post(UserAPI.path("projects", project, "deploys", runId, "cancel")) as OKResponse
        await load()
    }

    private func redeploy() async {
        _ = try? await model.post(UserAPI.path("projects", project, "deploys", runId, "redeploy")) as OKResponse
        await load()
    }
}

struct ActionsView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ActionsList> = .idle
    @State private var workflow = ""
    @State private var ref = ""
    @State private var owner = ""
    @State private var repo = ""
    @State private var repos: [GitHubRepoRef] = []
    @State private var inputValues: [String: String] = [:]
    @State private var branchFilter = ""
    @State private var workflowFilter = ""

    var body: some View {
        VStack {
            CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo)
                .padding(.horizontal)
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            VStack {
            if ActionsFilterChoices.branches(list).isEmpty {
                TextField("Branch filter", text: $branchFilter)
                    .textInputAutocapitalization(.never)
                    .padding(.horizontal)
                    .onSubmit { Task { await load() } }
            } else {
                Picker("Branch", selection: $branchFilter) {
                    Text("Any").tag("")
                    ForEach(ActionsFilterChoices.branches(list), id: \.self) { branch in
                        Text(branch).tag(branch)
                    }
                }
                .padding(.horizontal)
            }
            if ActionsFilterChoices.workflows(list).isEmpty {
                TextField("Workflow filter", text: $workflowFilter)
                    .textInputAutocapitalization(.never)
                    .padding(.horizontal)
                    .onSubmit { Task { await load() } }
            } else {
                Picker("Workflow", selection: $workflowFilter) {
                    Text("Any").tag("")
                    ForEach(ActionsFilterChoices.workflows(list), id: \.self) { name in
                        Text(name).tag(name)
                    }
                }
                .padding(.horizontal)
            }
            List {
                Section("Runs") {
                    ForEach(list.runs ?? []) { run in
                        NavigationLink(value: Route.actionRun(project, run.id, owner, repo)) {
                            VStack(alignment: .leading) {
                                Text(run.title ?? run.workflowName ?? "\(run.id)")
                                Text("\(run.status ?? "") \(run.conclusion ?? "") \(run.branch ?? "")")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                HStack {
                                    if let workflow = run.workflowName, !workflow.isEmpty { Text(workflow) }
                                    if let event = run.event, !event.isEmpty { Text(event) }
                                }
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                if let created = run.createdAt, !created.isEmpty {
                                    Text(created)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                        .minimumScaleFactor(0.8)
                                }
                                HStack {
                                    if let sha = run.headSha, !sha.isEmpty {
                                        Text("@ \(String(sha.prefix(7)))").font(.caption.monospaced())
                                    }
                                    if let url = run.url, let link = URL(string: url) {
                                        Link("GitHub", destination: link)
                                    }
                                }
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if model.gates?.canGitHubWrite(project) == true {
                    Section("Dispatch") {
                        if dispatchableWorkflows(list).isEmpty {
                            TextField("Workflow", text: $workflow)
                        } else {
                            Picker("Workflow", selection: $workflow) {
                                Text("Choose").tag("")
                                ForEach(dispatchableWorkflows(list)) { row in
                                    Text(workflowLabel(row)).tag(row.path ?? row.name ?? "")
                                }
                            }
                        }
                        if selectedWorkflow(list)?.locked == true {
                            Text("Locked to \((selectedWorkflow(list)?.branches ?? []).joined(separator: ", "))")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if let branches = selectedWorkflow(list)?.branches, !branches.isEmpty {
                            Picker("Branch", selection: $ref) {
                                Text("Choose").tag("")
                                ForEach(branches, id: \.self) { branch in
                                    Text(branch).tag(branch)
                                }
                            }
                        } else {
                            TextField("Ref", text: $ref)
                        }
                        ForEach(selectedInputs(list)) { input in
                            dispatchInputField(input)
                        }
                        Button("Dispatch") { Task { await dispatch() } }
                    }
                }
            }
            }
        }
        .onChange(of: branchFilter) { _, _ in Task { await load() } }
        .onChange(of: workflowFilter) { _, _ in Task { await load() } }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Actions")
        .task { await loadCatalog(); await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .onChange(of: repo) { _, _ in
            workflow = ""
            ref = ""
            inputValues = [:]
            Task { await load() }
        }
        .onChange(of: workflow) { _, _ in
            inputValues = [:]
            if case .loaded(let list) = state, let branches = selectedWorkflow(list)?.branches, !branches.isEmpty {
                if !branches.contains(ref) { ref = branches[0] }
            }
        }
    }

    private func selectedWorkflow(_ list: ActionsList) -> WorkflowRow? {
        (list.workflows ?? []).first { ($0.path ?? $0.name ?? "") == workflow }
    }

    private func workflowLabel(_ row: WorkflowRow) -> String {
        let name = row.name ?? row.path ?? row.id
        if row.locked == true { return "\(name) · locked" }
        return name
    }

    private func dispatchableWorkflows(_ list: ActionsList) -> [WorkflowRow] {
        (list.workflows ?? []).filter { $0.dispatchable == true }
    }

    private func selectedInputs(_ list: ActionsList) -> [DispatchInput] {
        (list.workflows ?? []).first { ($0.path ?? $0.name ?? "") == workflow }?.inputs ?? []
    }

    @ViewBuilder
    private func dispatchInputField(_ input: DispatchInput) -> some View {
        let binding = Binding(
            get: { inputValues[input.name] ?? input.default ?? "" },
            set: { inputValues[input.name] = $0 }
        )
        if (input.type ?? "").lowercased() == "boolean" {
            Toggle(input.name, isOn: Binding(
                get: { ["1", "true", "on"].contains((inputValues[input.name] ?? input.default ?? "").lowercased()) },
                set: { inputValues[input.name] = $0 ? "true" : "false" }
            ))
        } else if let options = input.options, !options.isEmpty {
            Picker(input.name, selection: binding) {
                ForEach(options, id: \.self) { option in
                    Text(option).tag(option)
                }
            }
        } else {
            TextField(input.required == true ? "\(input.name) (required)" : input.name, text: binding)
                .textInputAutocapitalization(.never)
        }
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

    private var listQuery: [String: String] {
        ActionsListQuery.build(owner: owner, repo: repo, branch: branchFilter, workflow: workflowFilter)
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            let asked = listQuery
            let list: ActionsList = try await model.get(UserAPI.path("projects", project, "actions"), query: asked)
            if silent && asked != listQuery { return }
            state = .loaded(list)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func dispatch() async {
        var inputs = inputValues
        if case .loaded(let list) = state {
            for input in selectedInputs(list) where inputs[input.name] == nil {
                if let fallback = input.default, !fallback.isEmpty {
                    inputs[input.name] = fallback
                }
            }
        }
        let body = ActionsDispatchBody.build(workflow: workflow, ref: ref, owner: owner, repo: repo, inputs: inputs)
        _ = try? await model.post(UserAPI.path("projects", project, "actions", "dispatch"), body: body) as OKResponse
        await load()
    }
}

struct ActionRunView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let runId: Int
    let owner: String
    let repo: String
    @State private var state: LoadState<ActionRunDetail> = .idle
    @State private var selectedJob: Int?
    @State private var jobLog: String?
    @State private var jobClipped = false
    @State private var jobError: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { run in
            List {
                Section {
                    Text(run.title ?? run.workflowName ?? "Run \(runId)")
                        .font(.title3)
                    Text("\(run.status ?? "") \(run.conclusion ?? "")")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    if let workflow = run.workflowName, !workflow.isEmpty {
                        Text(workflow).font(.caption.monospaced())
                    }
                    if let branch = run.branch, !branch.isEmpty {
                        Text(branch).font(.caption.monospaced())
                    }
                    if let sha = run.headSha, !sha.isEmpty {
                        Text(sha).font(.caption.monospaced())
                    }
                    if let event = run.event, !event.isEmpty {
                        Text(event).font(.caption)
                    }
                    if let attempt = run.attempt {
                        Text("attempt \(attempt)").font(.caption)
                    }
                    if let url = run.url, let link = URL(string: url) {
                        Link("GitHub", destination: link)
                    }
                }
                Section("Jobs") {
                    ForEach(run.jobs ?? []) { job in
                        Button {
                            Task { await loadJob(job.id) }
                        } label: {
                            VStack(alignment: .leading) {
                                Text(job.name ?? "Job \(job.id)")
                                Text("\(job.status ?? "") \(job.conclusion ?? "")")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                if let url = job.url, let link = URL(string: url) {
                                    Link("GitHub", destination: link).font(.caption)
                                }
                                ForEach(job.steps ?? []) { step in
                                    Text("\(step.number ?? 0) \(step.name ?? "") · \(step.status ?? "") \(step.conclusion ?? "")")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                            }
                        }
                        .disabled(job.id <= 0)
                    }
                }
                if let selectedJob {
                    Section("Job \(selectedJob) log") {
                        if let jobError {
                            Text(jobError).foregroundStyle(.red)
                        } else if let jobLog {
                            Text(jobLog)
                                .font(.caption.monospaced())
                                .textSelection(.enabled)
                            if jobClipped {
                                Text("Log clipped").font(.caption).foregroundStyle(.secondary)
                            }
                        } else {
                            ProgressView()
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Run \(runId)")
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "actions", "runs", String(runId)), query: RepoQuery.build(owner: owner, repo: repo)))
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func loadJob(_ jobId: Int) async {
        guard jobId > 0 else {
            jobError = "invalid job id"
            return
        }
        selectedJob = jobId
        jobLog = nil
        jobError = nil
        jobClipped = false
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            var query = ["job": String(jobId)]
            for (key, value) in RepoQuery.build(owner: owner, repo: repo) { query[key] = value }
            let value: JSONValue = try await client.getJSON(
                UserAPI.path("projects", project, "actions", "runs", String(runId), "job"),
                query: query
            )
            jobLog = value["jobLog"]?.string ?? ""
            jobClipped = value["jobLogClipped"]?.bool ?? false
        } catch {
            jobError = error.localizedDescription
        }
    }
}

struct WorktreesView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var state: LoadState<WorktreeList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.rows) { row in
                VStack(alignment: .leading) {
                    Text(row.threadId).font(.headline.monospaced())
                    Text(row.project ?? "")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    if let branch = row.branch, !branch.isEmpty {
                        Text(branch).font(.caption.monospaced())
                    }
                    HStack {
                        if let idle = row.idleFor, !idle.isEmpty { Text("idle \(idle)") }
                        if let active = row.lastActiveAt, !active.isEmpty { Text("last active \(active)") }
                        if row.busy == true { StatusChip(text: "busy") }
                        if row.hasSession == true { StatusChip(text: "session") }
                        if row.idlePastTTL == true { StatusChip(text: "past TTL") }
                        if row.onDisk == false { StatusChip(text: "missing path") }
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    if model.gates?.isAdmin == true, row.canPrune {
                        ConfirmButton(title: "Prune", message: "Prune this worktree?") {
                            Task { await prune(row) }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Worktrees")
        .toolbar {
            if model.gates?.isAdmin == true {
                ToolbarItem(placement: .topBarTrailing) {
                    ConfirmButton(title: "Prune idle", message: "Prune idle worktrees?", role: nil) {
                        Task { await pruneIdle() }
                    }
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 30) { await load(silent: true) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            var query: [String: String] = [:]
            if let project { query["project"] = project }
            state = .loaded(try await model.get(UserAPI.path("worktrees"), query: query))
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func prune(_ row: WorktreeRow) async {
        if !row.canPrune { return }
        _ = try? await model.post(UserAPI.path("worktrees", "prune"), body: [
            "threadId": row.threadId, "project": row.project ?? "",
        ]) as OKResponse
        await load()
    }

    private func pruneIdle() async {
        _ = try? await model.post(UserAPI.path("worktrees", "prune-idle")) as OKResponse
        await load()
    }
}

enum DeployRunState {
    static func isActive(_ status: String?) -> Bool {
        ["pending", "running", "cancelling"].contains(status ?? "")
    }
}
