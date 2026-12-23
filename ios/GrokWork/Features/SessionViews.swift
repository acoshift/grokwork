import SwiftUI

struct SessionsView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var state: LoadState<SessionList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.sessions) { row in
                NavigationLink(value: Route.session(row.sessionId)) {
                    SessionRowLabel(row: row)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project.map { "\($0) Sessions" } ?? "Sessions")
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        state = .loading
        do {
            var query: [String: String] = [:]
            if let project, !project.isEmpty { query["project"] = project }
            let list: SessionList = try await model.get(UserAPI.path("sessions"), query: query)
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct StartSessionView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let project: String
    @State private var prompt = ""
    @State private var title = ""
    @State private var mode = "ship"
    @State private var modelName = ""
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        Form {
            Section {
                TextField("Title", text: $title)
                TextField("Prompt", text: $prompt, axis: .vertical)
                    .lineLimit(6...16)
                Picker("Mode", selection: $mode) {
                    Text("Ship").tag("ship")
                    Text("Investigate").tag("investigate")
                    Text("Plan").tag("plan")
                }
                if model.gates?.canShip(project) == true {
                    TextField("Model (optional)", text: $modelName)
                        .textInputAutocapitalization(.never)
                }
            }
            if let error { Text(error).foregroundStyle(.red) }
            GlassChrome {
                PrimaryButton(title: busy ? "Starting…" : "Start") {
                    Task { await start() }
                }
                .disabled(busy || prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                .accessibilityLabel("Start session")
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Start")
    }

    private func start() async {
        busy = true
        defer { busy = false }
        do {
            var body: [String: Any] = ["prompt": prompt, "title": title, "mode": mode]
            if !modelName.isEmpty { body["model"] = modelName }
            let result: StartResult = try await model.post(UserAPI.path("projects", project, "sessions"), body: body)
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct SessionDetailView: View {
    @Environment(AppModel.self) private var model
    let sessionId: String
    @State private var state: LoadState<SessionDetail> = .idle
    @State private var followUp = ""
    @State private var goal = ""
    @State private var label = ""
    @State private var error: String?
    @State private var turnNumber = "1"
    @State private var turnFile = ""
    @State private var runFile = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            VStack(spacing: 0) {
                List {
                    Section {
                        OpaqueCard {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(SessionTitle.display(detail.goal, fallback: sessionId))
                                    .font(.title3.weight(.semibold))
                                HStack {
                                    if let label = detail.label { StatusChip(text: label) }
                                    if detail.running == true { StatusChip(text: "running") }
                                    if let q = detail.queueLen, q > 0 { StatusChip(text: "queue \(q)") }
                                }
                                if let activity = detail.activity, !activity.isEmpty {
                                    Text(activity).font(.caption).foregroundStyle(.secondary)
                                }
                                if let phases = detail.phases?.text, !phases.isEmpty {
                                    Text(phases).font(.caption).foregroundStyle(.secondary)
                                }
                                if let owner = detail.ownerName { Text("Owner \(owner)").font(.caption) }
                            }
                        }
                        .listRowBackground(Color.clear)
                    }
                    Section("Live") {
                        GlassChrome {
                            HStack {
                                Button(model.focusedSessionId == sessionId ? "Focused" : "Focus") {
                                    Task { await model.focusSession(sessionId) }
                                }
                                .buttonStyle(.glass)
                                .disabled(model.focusedSessionId == sessionId)
                                .accessibilityLabel(model.focusedSessionId == sessionId ? "Session focused" : "Focus session")
                                if model.gates?.canWatch() == true {
                                    Button("Watch") { Task { await act("watch") } }
                                        .buttonStyle(.glass)
                                        .accessibilityLabel("Watch session")
                                    Button("Unwatch") { Task { await act("unwatch") } }
                                        .buttonStyle(.glass)
                                        .accessibilityLabel("Unwatch session")
                                }
                            }
                        }
                        .listRowBackground(Color.clear)
                    }
                    if let project = detail.project, model.gates?.canContinue(project) == true {
                        Section("Continue") {
                            TextField("Follow-up", text: $followUp, axis: .vertical)
                            GlassChrome {
                                Button("Send") { Task { await continueRun() } }
                                    .buttonStyle(.glass)
                                    .accessibilityLabel("Continue session")
                            }
                        }
                    }
                    Section("Control") {
                        if let project = detail.project, model.gates?.canControl(project) == true {
                            Button("Claim") { Task { await act("claim") } }
                            TextField("Label", text: $label)
                            Button("Set label") { Task { await setLabel() } }
                            TextField("Goal", text: $goal)
                            Button("Set goal") { Task { await setGoal() } }
                        }
                        if canControl(detail) {
                            GlassChrome {
                                ConfirmButton(title: "Cancel run", message: "Cancel the active run on this session?") {
                                    Task { await act("cancel") }
                                }
                                .buttonStyle(.glass)
                                .accessibilityLabel("Cancel run")
                            }
                            ConfirmButton(title: "Abandon", message: "Reset and abandon this session?") {
                                Task { await act("reset") }
                            }
                            Button("Dequeue last") { Task { await dequeue() } }
                        }
                        NavigationLink("Diff", value: Route.sessionDiff(sessionId))
                        if let key = detail.caseKey, !key.isEmpty {
                            NavigationLink("Case \(key)", value: Route.caseKey(key))
                        }
                    }
                    if let questions = detail.openQuestions, !questions.isEmpty {
                        Section("Open questions") {
                            ForEach(questions) { q in
                                QuestionRow(
                                    sessionId: sessionId,
                                    project: detail.project ?? "",
                                    question: q
                                ) {
                                    Task { await load() }
                                }
                            }
                        }
                    }
                    if let prs = detail.prs, !prs.isEmpty {
                        Section("Pull requests") {
                            ForEach(prs) { pr in
                                if let url = pr.url, let parsed = URL(string: url) {
                                    let link = DeepLink.parse(parsed)
                                    if case .pr(let o, let r, let n) = link {
                                        NavigationLink("#\(pr.number ?? n) \(pr.state ?? "")", value: Route.pr(o, r, n))
                                    } else {
                                        Text("#\(pr.number ?? 0) \(pr.state ?? "")")
                                    }
                                } else {
                                    Text("#\(pr.number ?? 0) \(pr.state ?? "")")
                                }
                            }
                        }
                    }
                    Section("Transcript") {
                        SessionTranscript(detail: detail, sessionId: sessionId) { path, name in
                            Task { await download(path, name: name) }
                        }
                    }
                    Section("Files") {
                        ForEach(detail.artifacts ?? detail.files ?? []) { file in
                            Button(file.summary) {
                                Task { await download(UserAPI.path("sessions", sessionId, "artifacts", file.name), name: file.name) }
                            }
                            .accessibilityLabel("Download artifact \(file.name)")
                        }
                        ForEach(detail.runFiles ?? []) { file in
                            Button(file.summary) {
                                Task { await download(UserAPI.path("sessions", sessionId, "run", "files", file.name), name: file.name) }
                            }
                            .accessibilityLabel("Download run file \(file.name)")
                        }
                        TextField("Turn number", text: $turnNumber)
                            .keyboardType(.numberPad)
                        TextField("Turn file name", text: $turnFile)
                        Button("Download turn file") {
                            Task { await download(UserAPI.path("sessions", sessionId, "turns", turnNumber, "files", turnFile), name: turnFile) }
                        }
                        .disabled(turnFile.isEmpty)
                        TextField("Run file name", text: $runFile)
                        Button("Download run file") {
                            Task { await download(UserAPI.path("sessions", sessionId, "run", "files", runFile), name: runFile) }
                        }
                        .disabled(runFile.isEmpty)
                    }
                    if let error { Text(error).foregroundStyle(.red) }
                }
                Color.clear
                    .frame(height: sessionBottomInset)
                    .accessibilityHidden(true)
            }
        }
        .navigationTitle("Session")
        .task { await load() }
        .refreshable { await load() }
    }

    private var sessionBottomInset: CGFloat {
        if model.focusedSessionId == nil {
            return TabBarInset.sessionBottom
        }
        return TabBarInset.sessionBottom + TabBarInset.focusBanner
    }

    private func canControl(_ detail: SessionDetail) -> Bool {
        guard let project = detail.project, model.gates?.canControl(project) == true else { return false }
        if model.gates?.isAdmin == true { return true }
        guard let actor = model.who?.actorId else { return false }
        if detail.ownerId == actor { return true }
        if detail.coOwnerIds?.contains(actor) == true { return true }
        return detail.ownerId == nil || detail.ownerId?.isEmpty == true
    }

    private func load() async {
        state = .loading
        do {
            var detail: SessionDetail = try await model.get(UserAPI.path("sessions", sessionId))
            if let status: SessionStatus = try? await model.get(UserAPI.path("sessions", sessionId, "status")) {
                detail.running = status.running
                detail.queueLen = status.queueLen
                detail.activity = status.activity
                detail.elapsed = status.elapsed
                detail.phases = status.phases
                detail.startedAt = status.startedAt
                detail.openQuestionCount = status.openQuestionCount
                if detail.caseKey == nil { detail.caseKey = status.caseKey }
            }
            goal = detail.goal ?? ""
            label = detail.label ?? ""
            state = .loaded(detail)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func continueRun() async {
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, "continue"), body: ["prompt": followUp]) as StartResult
            followUp = ""
            await model.focusSession(sessionId, startedOrContinued: true)
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func act(_ name: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, name)) as OKResponse
            if name == "cancel" || name == "reset" {
                await model.unfocus()
            }
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func setLabel() async {
        _ = try? await model.post(UserAPI.path("sessions", sessionId, "label"), body: ["label": label]) as OKResponse
        await load()
    }

    private func setGoal() async {
        _ = try? await model.post(UserAPI.path("sessions", sessionId, "goal"), body: ["goal": goal]) as OKResponse
        await load()
    }

    private func dequeue() async {
        _ = try? await model.post(UserAPI.path("sessions", sessionId, "dequeue"), body: ["index": 0]) as OKResponse
        await load()
    }

    private func download(_ path: String, name: String) async {
        guard let client = model.client, !name.isEmpty else { return }
        do {
            let data = try await client.download(path)
            let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
            try data.write(to: url)
            error = "Saved \(name)"
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct QuestionRow: View {
    @Environment(AppModel.self) private var model
    let sessionId: String
    let project: String
    let question: OpenQuestion
    var onAnswered: () -> Void
    @State private var freeAnswer = ""
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(question.text ?? question.id)
            if question.status == "answered", let a = question.answer {
                Text(a).foregroundStyle(.secondary)
            } else if model.gates?.canAnswerQuestion(project) == true {
                if let options = question.options, !options.isEmpty {
                    ForEach(Array(options.enumerated()), id: \.offset) { index, option in
                        Button(option) {
                            Task { await answer(["optionIndex": index]) }
                        }
                        .buttonStyle(.glass)
                    }
                } else {
                    TextField("Answer", text: $freeAnswer)
                    Button("Answer") {
                        Task { await answer(["answer": freeAnswer]) }
                    }
                    .disabled(freeAnswer.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            if let error { Text(error).foregroundStyle(.red).font(.caption) }
        }
    }

    private func answer(_ body: [String: Any]) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, "questions", question.id, "answer"), body: body) as OKResponse
            await model.focusSession(sessionId, startedOrContinued: true)
            onAnswered()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct SessionTranscript: View {
    let detail: SessionDetail
    var sessionId: String = ""
    var download: ((String, String) -> Void)? = nil
    var body: some View {
        ForEach(detail.turns ?? []) { turn in
            OpaqueCard {
                VStack(alignment: .leading, spacing: 6) {
                    Text(turn.user ?? "turn").font(.caption).foregroundStyle(.secondary)
                    if let prompt = turn.prompt, !prompt.isEmpty {
                        Text(prompt).font(.subheadline)
                    }
                    if let response = turn.response, !response.isEmpty {
                        Text(response)
                    }
                    if let error = turn.error, !error.isEmpty {
                        Text(error).foregroundStyle(.red)
                    }
                    ForEach(turn.files ?? []) { file in
                        if let n = turn.n, let download {
                            Button(file.summary) {
                                download(UserAPI.path("sessions", sessionId, "turns", String(n), "files", file.name), file.name)
                            }
                            .accessibilityLabel("Download turn file \(file.name)")
                        } else {
                            Text(file.summary)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .listRowBackground(Color.clear)
        }
    }
}
