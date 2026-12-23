import SwiftUI

struct DeploysView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var state: LoadState<JSONValue> = .idle
    @State private var env = ""
    @State private var ref = ""
    @State private var expectSha = ""
    @State private var environments: [String] = []
    @State private var gated: [String: Bool] = [:]
    @State private var message: String?

    var body: some View {
        VStack {
            if let project {
                OpaqueCard {
                    if model.gates?.canDeploy() == true {
                        if environments.isEmpty {
                            TextField("Environment", text: $env)
                        } else {
                            Picker("Environment", selection: $env) {
                                ForEach(environments, id: \.self) { Text($0).tag($0) }
                            }
                        }
                        TextField("Ref", text: $ref)
                        TextField(selectedGated ? "expectSha (required)" : "expectSha", text: $expectSha)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        ConfirmButton(title: "Trigger deploy", message: deployConfirm, role: nil) {
                            Task { await trigger(project) }
                        }
                        .disabled(selectedGated && expectSha.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                    if model.gates?.canStart(project) == true {
                        Button("Generate pipeline") { Task { await generate(project) } }
                    }
                }
                .padding()
            }
            LoadBox(state: state, retry: { Task { await load() } }) { value in
                List {
                    if let runs = value["runs"]?.array {
                        ForEach(Array(runs.enumerated()), id: \.offset) { _, run in
                            let id = run["id"]?.string ?? ""
                            let proj = run["project"]?.string ?? project ?? ""
                            NavigationLink(value: Route.deploy(proj, id)) {
                                VStack(alignment: .leading) {
                                    Text("\(run["env"]?.string ?? "") \(run["status"]?.string ?? "")")
                                    Text(run["subject"]?.string ?? id).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                    } else {
                        Text(value.display).font(.footnote.monospaced())
                    }
                }
            }
            if let message { Text(message).font(.caption) }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project.map { "\($0) Deploys" } ?? "Deploys")
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        state = .loading
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            if let project {
                let value: JSONValue = try await client.getJSON(UserAPI.path("projects", project, "deploys"))
                environments = value["environments"]?.array?.compactMap(\.string) ?? []
                gated = [:]
                if let map = value["gated"]?.object {
                    for (name, flag) in map { gated[name] = flag.bool ?? false }
                }
                if let rows = value["environmentGates"]?.array {
                    for row in rows {
                        if let name = row["name"]?.string {
                            gated[name] = row["gated"]?.bool ?? gated[name] ?? false
                        }
                    }
                }
                if env.isEmpty { env = environments.first ?? "" }
                state = .loaded(value)
            } else {
                state = .loaded(try await client.getJSON(UserAPI.path("deploys")))
            }
        } catch {
            state = .failed(error.localizedDescription)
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
            var body: [String: Any] = ["env": env, "ref": ref]
            let sha = expectSha.trimmingCharacters(in: .whitespacesAndNewlines)
            if selectedGated && sha.isEmpty {
                message = "A gated environment requires expectSha."
                return
            }
            if !sha.isEmpty { body["expectSha"] = sha }
            _ = try await model.post(UserAPI.path("projects", project, "deploys"), body: body) as JSONValue
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func generate(_ project: String) async {
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "deploys", "generate")) {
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
    @State private var error: String?

    var body: some View {
        List {
            if let run {
                Text(run.subject ?? run.id).font(.title3)
                Text("\(run.env ?? "") · \(run.status ?? "")")
                Text(run.sha ?? "").font(.caption.monospaced())
                if model.gates?.canDeploy() == true {
                    ConfirmButton(title: "Cancel deploy", message: "Cancel this deploy run?") {
                        Task { await cancel() }
                    }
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
                }
            }
            if let error { Text(error).foregroundStyle(.red) }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Deploy")
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        do {
            run = try await model.get(UserAPI.path("projects", project, "deploys", runId))
            log = try await model.get(UserAPI.path("projects", project, "deploys", runId, "log"))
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

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                Section("Runs") {
                    ForEach(list.runs ?? []) { run in
                        NavigationLink(value: Route.actionRun(project, run.id)) {
                            VStack(alignment: .leading) {
                                Text(run.title ?? run.workflowName ?? "\(run.id)")
                                Text("\(run.status ?? "") \(run.conclusion ?? "")")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if model.gates?.canGitHubWrite(project) == true {
                    Section("Dispatch") {
                        TextField("Workflow", text: $workflow)
                        TextField("Ref", text: $ref)
                        Button("Dispatch") { Task { await dispatch() } }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Actions")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "actions")))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func dispatch() async {
        _ = try? await model.post(UserAPI.path("projects", project, "actions", "dispatch"), body: [
            "workflow": workflow, "ref": ref,
        ]) as OKResponse
        await load()
    }
}

struct ActionRunView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let runId: Int
    @State private var state: LoadState<JSONValue> = .idle
    @State private var selectedJob: Int?
    @State private var jobLog: String?
    @State private var jobClipped = false
    @State private var jobError: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { value in
            List {
                Section {
                    Text(value["title"]?.string ?? value["workflowName"]?.string ?? "Run \(runId)")
                        .font(.title3)
                    Text("\(value["status"]?.string ?? "") \(value["conclusion"]?.string ?? "")")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Section("Jobs") {
                    ForEach(Array((value["jobs"]?.array ?? []).enumerated()), id: \.offset) { _, job in
                        let jobId = job["id"]?.int ?? 0
                        Button {
                            Task { await loadJob(jobId) }
                        } label: {
                            VStack(alignment: .leading) {
                                Text(job["name"]?.string ?? "Job \(jobId)")
                                Text("\(job["status"]?.string ?? "") \(job["conclusion"]?.string ?? "")")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .disabled(jobId <= 0)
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
    }

    private func load() async {
        state = .loading
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            state = .loaded(try await client.getJSON(UserAPI.path("projects", project, "actions", "runs", String(runId))))
        } catch {
            state = .failed(error.localizedDescription)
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
            let value: JSONValue = try await client.getJSON(
                UserAPI.path("projects", project, "actions", "runs", String(runId), "job"),
                query: ["job": String(jobId)]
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
                    if model.gates?.isAdmin == true {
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
    }

    private func load() async {
        state = .loading
        do {
            var query: [String: String] = [:]
            if let project { query["project"] = project }
            state = .loaded(try await model.get(UserAPI.path("worktrees"), query: query))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func prune(_ row: WorktreeRow) async {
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
