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
    @State private var canDeployByEnv: [String: Bool] = [:]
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
    @State private var deploying = false
    @State private var generating = false

    var body: some View {
            List {
                if let project {
                    if let pipelineError, !pipelineError.isEmpty {
                        Section { Label(pipelineError, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                    }
                    if notConfigured {
                        Section {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(DeployListChrome.noPipelineHeading).font(.headline)
                                Text(manifestPath).font(.caption.monospaced()).foregroundStyle(.secondary)
                            }
                            if model.gates?.canGenerateDeploy(project) == true {
                                Button { generating = true } label: { Label("Generate pipeline", systemImage: "sparkles") }
                            }
                        }
                    }
                    ForEach(rows) { row in
                        Section {
                            ForEach(row.cells ?? [], id: \.env) { cell in cellRow(cell, service: row.service) }
                        } header: {
                            Text(row.service)
                        } footer: {
                            if let dir = row.dir, !dir.isEmpty { Text(dir).font(.caption.monospaced()) }
                        }
                    }
                    if model.gates?.canDeploy() == true, deployEnabled == false {
                        Text(DeployListChrome.deploysOffNotice).font(.footnote).foregroundStyle(.secondary)
                    }
                    if let message { Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                    switch projectState {
                    case .idle, .loading:
                        ProgressView()
                    case .failed(let message):
                        Text(message).foregroundStyle(.red)
                        Button("Try Again") { Task { await load() } }
                    case .loaded(let list):
                        Section(DeployListChrome.recentRunsHeading) {
                            ForEach(list.runs) { run in
                                NavigationLink(value: Route.deploy(project, run.id)) {
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(run.displayTitle).lineLimit(2)
                                        MetaRow {
                                            if let status = run.status, !status.isEmpty { StatusChip(text: status) }
                                            if let env = run.env, !env.isEmpty { Text(env) }
                                            if let when = run.queuedAt, !when.isEmpty { Text(DisplayDate.text(when)) }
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
                } else {
                    switch globalState {
                    case .idle, .loading:
                        ProgressView()
                    case .failed(let message):
                        Text(message).foregroundStyle(.red)
                        Button("Try Again") { Task { await load() } }
                    case .loaded(let board):
                        Section {
                            LabeledContent("Live", value: "\(board.live ?? 0)")
                            LabeledContent("Needs attention", value: "\(board.attention ?? 0)")
                        } footer: {
                            Text(DeployBoardChrome.lanesHint(projects: board.projects))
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
        .clearsFloatingTabBar()
        .navigationTitle("Deploys")
        .navigationSubtitle([project ?? "", repos.count > 1 ? repo : ""].filter { !$0.isEmpty }.joined(separator: " · "))
        .toolbar {
            if let project {
                if repos.count > 1 {
                    ToolbarItem(placement: .topBarTrailing) {
                        FilterMenu(active: false) { CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo) }
                    }
                }
                if model.gates?.canGenerateDeploy(project) == true, !notConfigured {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("Generate pipeline", systemImage: "sparkles") { generating = true }
                    }
                }
                if canTrigger, !triggerEnvironments.isEmpty {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("Deploy", systemImage: "paperplane") { openTrigger() }
                    }
                }
            }
        }
        .sheet(isPresented: $deploying) { if let project { triggerSheet(project) } }
        .sheet(isPresented: $generating) {
            if let project {
                NavigationStack {
                    Form {
                        TextField("Requirements (optional)", text: $requirements, axis: .vertical).lineLimit(4...12)
                        ModelPicker(project: project, selection: $modelName)
                    }
                    .navigationTitle("Generate pipeline")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) { Button("Cancel") { generating = false } }
                        ToolbarItem(placement: .confirmationAction) { Button("Start") { Task { await generate(project) } } }
                    }
                }
                .presentationDetents([.medium, .large])
            }
        }
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .onChange(of: repo) { old, _ in
            // Another repository has its own branches and commit.
            if !old.isEmpty { ref = ""; expectSha = "" }
            Task { await load() }
        }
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
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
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
                if !silent { projectState.begin() }
                let asked = RepoQuery.build(owner: owner, repo: repo)
                let list: DeployList = try await model.get(UserAPI.path("projects", project, "deploys"), query: asked)
                if silent {
                    // Only what is shown. The trigger form keeps the commit the
                    // person was reading, so a gated deploy still names it.
                    if asked == RepoQuery.build(owner: owner, repo: repo) { projectState = .loaded(list) }
                    return
                }
                environments = list.environments ?? []
                canDeployByEnv = list.canDeploy ?? [:]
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
                if service.isEmpty || (!rows.isEmpty && !rows.contains { $0.service == service }) { service = rows.first?.service ?? "" }
                gated = list.gated ?? [:]
                let allowed = DeployListChrome.triggerEnvironments(canTrigger: canTrigger, rows: rows, canDeploy: canDeployByEnv)
                if env.isEmpty || (!allowed.isEmpty && !allowed.contains(env)) { env = allowed.first ?? "" }
                projectState = .loaded(list)
            } else {
                if !silent { globalState.begin() }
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
        VStack(alignment: .leading, spacing: 4) {
            Text([lane.project, lane.service ?? "", lane.env ?? ""].filter { !$0.isEmpty }.joined(separator: " · "))
            if let subject = lane.subject, !subject.isEmpty {
                Text(subject).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
            }
            MetaRow {
                if let status = lane.latestStatus, !status.isEmpty { StatusChip(text: status) }
                Text(lane.liveLabel)
                if !lane.displaySHA.isEmpty { Text(lane.displaySHA).font(.caption.monospaced()).lineLimit(1) }
                if let repo = lane.repo, !repo.isEmpty { Text(repo) }
                if let actor = lane.actor, !actor.isEmpty { Text(actor) }
                if let age = lane.age, !age.isEmpty { Text(age) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }

    private var canTrigger: Bool {
        DeployListChrome.showTrigger(canDeploy: model.gates?.canDeploy() == true, deployEnabled: deployEnabled, notConfigured: notConfigured)
    }

    private var triggerEnvironments: [String] {
        DeployListChrome.triggerEnvironments(canTrigger: canTrigger, rows: rows, canDeploy: canDeployByEnv)
    }

    private func openTrigger(service: String? = nil, env: String? = nil) {
        if let service { self.service = service }
        if let env { self.env = env }
        if !shownSha.isEmpty { expectSha = shownSha }
        message = nil
        deploying = true
    }

    private func cellRow(_ cell: DeployPipelineCell, service: String) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: 2) {
                Text(cell.env ?? "")
                Text(cell.deployable == true ? DeployListChrome.stepCountLabel(cell.steps) : cell.reason ?? "unavailable")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer()
            if cell.deployable == true, let planned = cell.planned, !planned.isEmpty {
                Button("Planned steps", systemImage: "list.number") {
                    plannedService = service
                    plannedCell = cell
                }
                .labelStyle(.iconOnly)
                .buttonStyle(.borderless)
            }
            if DeployListChrome.showCellDeploy(canTrigger: canTrigger, deployable: cell.deployable, env: cell.env, canDeploy: canDeployByEnv) {
                Button("Deploy") { openTrigger(service: service, env: cell.env) }
                    .buttonStyle(.bordered)
                    .buttonBorderShape(.capsule)
                    .controlSize(.small)
                    .accessibilityLabel("Deploy \(service) to \(cell.env ?? "")")
            }
        }
    }

    private func triggerSheet(_ project: String) -> some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Environment", selection: $env) {
                        ForEach(triggerEnvironments, id: \.self) { Text($0).tag($0) }
                    }
                    if rows.isEmpty {
                        TextField("Service", text: $service)
                    } else {
                        Picker("Service", selection: $service) {
                            ForEach(rows) { Text($0.service).tag($0.service) }
                        }
                    }
                }
                Section {
                    LabeledContent("Branch or tag") {
                        TextField("main", text: $ref).multilineTextAlignment(.trailing)
                    }
                    // The host checks the commit only for a gated environment.
                    if selectedGated {
                        LabeledContent("Commit") {
                            TextField("Required", text: $expectSha)
                                .multilineTextAlignment(.trailing)
                                .font(.footnote.monospaced())
                        }
                    }
                } footer: {
                    if selectedGated {
                        Text("\(env) is gated. The deploy is refused if the branch has moved past this commit.")
                    }
                }
                if let message { Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            }
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .navigationTitle("Deploy")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { deploying = false } }
                ToolbarItem(placement: .confirmationAction) {
                    ConfirmButton(title: "Deploy", message: deployConfirm, role: nil) { Task { await trigger(project) } }
                        .disabled((selectedGated && expectSha.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) || service.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private var selectedGated: Bool { gated[env] == true }

    private var deployConfirm: String {
        let sha = expectSha.trimmingCharacters(in: .whitespacesAndNewlines)
        if selectedGated {
            return "Deploy \(ref.isEmpty ? "the selected ref" : ref) to \(env) at \(sha.isEmpty ? "the shown commit" : sha)? This environment is gated. If the branch has moved, the deploy is refused."
        }
        return "Deploy the latest \(ref.isEmpty ? "commit" : ref) to \(env.isEmpty ? "this environment" : env)?"
    }

    private func trigger(_ project: String) async {
        do {
            guard let body = DeployTriggerBody.build(
                service: service, env: env, ref: ref, owner: owner, repo: repo,
                expectSha: expectSha, gated: selectedGated
            ) else {
                message = "This environment is gated. Enter the commit to deploy."
                return
            }
            _ = try await model.post(UserAPI.path("projects", project, "deploys"), body: body) as JSONValue
            deploying = false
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
        do {
            let result: StartResult = try await model.post(UserAPI.path("projects", project, "deploys", "generate"), body: body)
            generating = false
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            generating = false
            model.refusal = error.localizedDescription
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
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(run.displayTitle).font(.title3.weight(.semibold))
                        MetaRow {
                            if let status = run.status, !status.isEmpty { StatusChip(text: status) }
                            if run.redeployOf?.isEmpty == false { StatusChip(text: "redeploy") }
                            if run.refCheck == "waived_redeploy" { Text("Ref check waived") }
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    }
                    if let runError = run.error, !runError.isEmpty {
                        Label(runError, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                    }
                    if let service = run.service, !service.isEmpty { LabeledContent("Service", value: service) }
                    if let env = run.env, !env.isEmpty { LabeledContent("Environment", value: env) }
                    if let ref = run.ref, !ref.isEmpty { LabeledContent("Ref", value: ref) }
                    if let sha = run.sha, !sha.isEmpty {
                        LabeledContent("Commit") { Text(String(sha.prefix(12))).font(.footnote.monospaced()).textSelection(.enabled) }
                    }
                    if let actor = run.displayActor { LabeledContent("By", value: actor) }
                }
                if let steps = run.steps, !steps.isEmpty {
                    Section("Steps") {
                        ForEach(steps) { step in
                            VStack(alignment: .leading, spacing: 4) {
                                HStack {
                                    Text(step.name ?? "")
                                    Spacer()
                                    if let status = step.status, !status.isEmpty { StatusChip(text: status) }
                                }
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
                if model.gates?.canDeploy() == true {
                    Section {
                        if DeployRunGate.showCancel(canDeploy: true, status: run.status) {
                            ConfirmButton(title: "Cancel deploy", message: "Cancel this deploy run?", icon: "stop.circle") {
                                Task { await cancel() }
                            }
                        }
                        if DeployRunGate.showRedeploy(canDeploy: true, status: run.status, runCanDeploy: run.canDeploy) {
                            ConfirmButton(title: "Redeploy", message: "Redeploy this run's pinned commit?", role: nil, icon: "arrow.clockwise") {
                                Task { await redeploy() }
                            }
                        }
                    }
                }
            }
            if let log {
                Section("Log") {
                    Text(log.log ?? "")
                        .font(.caption.monospaced())
                        .textSelection(.enabled)
                    if !fullLog {
                        Button { Task { await loadFullLog() } } label: { Label("Show full log", systemImage: "text.alignleft") }
                    }
                    if log.clipped == true {
                        Text(DeployListChrome.clippedTailNotice).font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
            if let error { Text(error).foregroundStyle(.red) }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Deploy")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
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
        await model.send(UserAPI.path("projects", project, "deploys", runId, "cancel"))
        await load()
    }

    private func redeploy() async {
        await model.send(UserAPI.path("projects", project, "deploys", runId, "redeploy"))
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
    @State private var dispatching = false
    @State private var dispatchError: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.runs ?? []) { run in
                NavigationLink(value: Route.actionRun(project, run.id, owner, repo)) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(run.title ?? run.workflowName ?? "\(run.id)").lineLimit(2)
                        MetaRow {
                            if let state = run.conclusion?.isEmpty == false ? run.conclusion : run.status, !state.isEmpty {
                                StatusChip(text: state)
                            }
                            if let workflow = run.workflowName, !workflow.isEmpty { Text(workflow) }
                            if let branch = run.branch, !branch.isEmpty { Text(branch) }
                            if let event = run.event, !event.isEmpty { Text(event) }
                            if let sha = run.headSha, !sha.isEmpty { Text(String(sha.prefix(7))).font(.caption.monospaced()) }
                            if let created = run.createdAt, !created.isEmpty { Text(DisplayDate.text(created)) }
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    }
                }
            }
            .overlay {
                if (list.runs ?? []).isEmpty { ContentUnavailableView("No runs", systemImage: "play.circle") }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Actions")
        .navigationSubtitle([branchFilter, workflowFilter].filter { !$0.isEmpty }.joined(separator: " · "))
        .refreshable { await load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: !branchFilter.isEmpty || !workflowFilter.isEmpty) {
                    CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo).pickerStyle(.menu)
                    Picker("Branch", selection: $branchFilter) {
                        Text("Any").tag("")
                        ForEach(filterChoices(ActionsFilterChoices.branches, current: branchFilter), id: \.self) { Text($0).tag($0) }
                    }
                    .pickerStyle(.menu)
                    Picker("Workflow", selection: $workflowFilter) {
                        Text("Any").tag("")
                        ForEach(filterChoices(ActionsFilterChoices.workflows, current: workflowFilter), id: \.self) { Text($0).tag($0) }
                    }
                    .pickerStyle(.menu)
                }
            }
            if model.gates?.canGitHubWrite(project) == true {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Run workflow", systemImage: "play") {
                        dispatchError = nil
                        dispatching = true
                    }
                }
            }
        }
        .sheet(isPresented: $dispatching) {
            if case .loaded(let list) = state { dispatchSheet(list) }
        }
        .onChange(of: branchFilter) { _, _ in Task { await load() } }
        .onChange(of: workflowFilter) { _, _ in Task { await load() } }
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

    /// The current choice stays listed when no shown run has it any more.
    private func filterChoices(_ choices: (ActionsList) -> [String], current: String) -> [String] {
        guard case .loaded(let list) = state else { return current.isEmpty ? [] : [current] }
        let shown = choices(list)
        return current.isEmpty || shown.contains(current) ? shown : [current] + shown
    }

    private func dispatchSheet(_ list: ActionsList) -> some View {
        NavigationStack {
            Form {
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
                if let dispatchError { Label(dispatchError, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            }
            .navigationTitle("Run workflow")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dispatching = false } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Run") { Task { await dispatch() } }.disabled(workflow.isEmpty || ref.isEmpty)
                }
            }
        }
        .presentationDetents([.medium, .large])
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
        if !silent { state.begin() }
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
        do {
            _ = try await model.post(UserAPI.path("projects", project, "actions", "dispatch"), body: body) as OKResponse
            dispatching = false
            await load()
        } catch {
            dispatchError = error.localizedDescription
        }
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
                    VStack(alignment: .leading, spacing: 8) {
                        Text(run.title ?? run.workflowName ?? "Run \(runId)").font(.title3.weight(.semibold))
                        if let state = run.conclusion?.isEmpty == false ? run.conclusion : run.status, !state.isEmpty {
                            StatusChip(text: state)
                        }
                    }
                    if let workflow = run.workflowName, !workflow.isEmpty { LabeledContent("Workflow", value: workflow) }
                    if let branch = run.branch, !branch.isEmpty { LabeledContent("Branch", value: branch) }
                    if let sha = run.headSha, !sha.isEmpty {
                        LabeledContent("Commit") { Text(String(sha.prefix(12))).font(.footnote.monospaced()) }
                    }
                    if let event = run.event, !event.isEmpty { LabeledContent("Event", value: event) }
                    if let attempt = run.attempt { LabeledContent("Attempt", value: "\(attempt)") }
                }
                Section("Jobs") {
                    ForEach(run.jobs ?? []) { job in
                        Button {
                            Task { await loadJob(job.id) }
                        } label: {
                            VStack(alignment: .leading, spacing: 6) {
                                HStack {
                                    Text(job.name ?? "Job \(job.id)")
                                    Spacer()
                                    if let state = job.conclusion?.isEmpty == false ? job.conclusion : job.status, !state.isEmpty {
                                        StatusChip(text: state)
                                    }
                                }
                                ForEach(job.steps ?? []) { step in
                                    HStack(alignment: .firstTextBaseline) {
                                        Text(step.name ?? "Step \(step.number ?? 0)")
                                        Spacer()
                                        Text(StatusStyle.label((step.conclusion?.isEmpty == false ? step.conclusion : step.status) ?? ""))
                                    }
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                }
                            }
                        }
                        .tint(.primary)
                        .accessibilityHint("Shows the job log")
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
        .navigationTitle("Run")
        .navigationSubtitle("\(runId)")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if case .loaded(let run) = state, let url = run.url, let link = URL(string: url) {
                ToolbarItem(placement: .topBarTrailing) {
                    Link(destination: link) { Label("Open on GitHub", systemImage: "safari") }
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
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
    @State private var pruning: WorktreeRow?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.rows) { row in
                VStack(alignment: .leading, spacing: 4) {
                    Text(row.branch?.isEmpty == false ? row.branch ?? "" : row.threadId)
                        .font(.subheadline.monospaced())
                        .lineLimit(1)
                        .truncationMode(.middle)
                    MetaRow {
                        if row.busy == true { StatusChip(text: "busy") }
                        if row.hasSession == true { StatusChip(text: "session") }
                        if row.idlePastTTL == true { StatusChip(text: "past TTL") }
                        if row.onDisk == false { StatusChip(text: "missing path") }
                        if let project = row.project, !project.isEmpty { Text(project) }
                        if let idle = row.idleFor, !idle.isEmpty { Text("Idle \(idle)") }
                        if let active = row.lastActiveAt, !active.isEmpty { Text(DisplayDate.text(active)) }
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                }
                .swipeActions {
                    if model.gates?.isAdmin == true, row.canPrune {
                        Button("Prune", systemImage: "trash") { pruning = row }.tint(.red)
                    }
                }
                .contextMenu {
                    if model.gates?.isAdmin == true, row.canPrune {
                        Button("Prune", systemImage: "trash", role: .destructive) { pruning = row }
                    }
                }
            }
            .overlay {
                if list.rows.isEmpty { ContentUnavailableView("No worktrees", systemImage: "arrow.triangle.branch") }
            }
        }
        .confirmationDialog("Prune this worktree?", isPresented: Binding(get: { pruning != nil }, set: { if !$0 { pruning = nil } }), titleVisibility: .visible, presenting: pruning) { row in
            Button("Prune", role: .destructive) { Task { await prune(row) } }
        } message: { row in
            Text(row.branch ?? row.threadId)
        }
        .refreshable { await load() }
        .clearsFloatingTabBar()
        .navigationTitle("Worktrees")
        .toolbar {
            if model.gates?.isAdmin == true {
                ToolbarItem(placement: .topBarTrailing) {
                    ConfirmButton(title: "Prune idle", message: "Prune idle worktrees?", icon: "trash") {
                        Task { await pruneIdle() }
                    }
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 30) { await load(silent: true) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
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
        await model.send(UserAPI.path("worktrees", "prune"), body: [
            "threadId": row.threadId, "project": row.project ?? "",
        ])
        await load()
    }

    private func pruneIdle() async {
        await model.send(UserAPI.path("worktrees", "prune-idle"))
        await load()
    }
}

enum DeployRunState {
    static func isActive(_ status: String?) -> Bool {
        ["pending", "running", "cancelling"].contains(status ?? "")
    }
}
