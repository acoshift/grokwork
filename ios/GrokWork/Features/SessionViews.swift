import QuickLook
import SwiftUI
import UniformTypeIdentifiers

struct AttachmentPicker: View {
    @Binding var files: [AttachmentDraft]
    @State private var importing = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button("Attach files") { importing = true }
                .accessibilityLabel("Attach files")
            ForEach(files) { file in
                HStack {
                    Text(file.name).font(.caption)
                    Spacer()
                    Button("Remove") { files.removeAll { $0.id == file.id } }
                        .font(.caption)
                }
            }
            if let error { Text(error).font(.caption).foregroundStyle(.red) }
        }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            Task { await add(result) }
        }
    }

    private func add(_ result: Result<[URL], Error>) async {
        guard case .success(let urls) = result else { return }
        var next = files
        for url in urls {
            let accessed = url.startAccessingSecurityScopedResource()
            defer { if accessed { url.stopAccessingSecurityScopedResource() } }
            do {
                let data = try Data(contentsOf: url)
                if data.count > UserAPILimit.decodedUploadBytes {
                    error = "\(url.lastPathComponent) exceeds the 50 MiB upload limit."
                    continue
                }
                next.append(AttachmentDraft(name: url.lastPathComponent, data: data))
            } catch {
                self.error = error.localizedDescription
            }
        }
        if next.count > 10 {
            error = "At most 10 attachments."
            next = Array(next.prefix(10))
        }
        files = next
    }
}

struct DispatchFields: View {
    var project: String
    var kind: ModelPicker.Kind = .task
    @Binding var extra: String
    @Binding var modelName: String
    @Binding var forceNew: Bool
    var canShip: Bool

    var body: some View {
        TextField("Extra instructions", text: $extra, axis: .vertical)
        if canShip {
            ModelPicker(project: project, kind: kind, selection: $modelName)
        }
        Toggle("Start a new session", isOn: $forceNew)
    }
}

struct ReusePicker: View {
    let sessions: [BoundSession]
    @Binding var threadId: String
    @Binding var forceNew: Bool

    var body: some View {
        if !sessions.isEmpty {
            Picker("Session", selection: $threadId) {
                ForEach(sessions) { hit in
                    Text(label(hit)).tag(hit.sessionId)
                }
            }
            .disabled(forceNew)
            .onAppear {
                if threadId.isEmpty { threadId = ReusePick.defaultThreadId(sessions) }
            }
        }
    }

    private func label(_ hit: BoundSession) -> String {
        hit.reuseLabel
    }
}

struct BoundSessionTableRow: View {
    let hit: BoundSession
    var showKind: Bool = false

    var body: some View {
        VStack(alignment: .leading) {
            HStack {
                Text("\(hit.label ?? hit.sessionId) \(hit.goal ?? "")")
                if showKind, let badge = hit.kindBadge {
                    StatusChip(text: badge)
                }
            }
            HStack {
                if hit.busy == true { Text("running") }
                if let n = hit.queueLen, n > 0 { Text("queued (\(n))") }
                if let owner = hit.displayOwner { Text(owner) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }
}

struct CatalogRepoPicker: View {
    let repos: [GitHubRepoRef]
    @Binding var owner: String
    @Binding var repo: String

    var body: some View {
        if repos.count > 1 {
            Picker("Repository", selection: repoID) {
                ForEach(repos) { ref in
                    Text(ref.slug).tag(ref.id)
                }
            }
        }
    }

    private var repoID: Binding<String> {
        Binding(
            get: { "\(owner)/\(repo)" },
            set: { slug in
                if let ref = repos.first(where: { $0.id == slug }) {
                    owner = ref.owner
                    repo = ref.repo
                }
            }
        )
    }
}

struct SessionsView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var filterState = SessionListFilter.default
    @State private var mine = SessionListQuery.signedInDefaultMine
    @State private var query = ""
    @State private var state: LoadState<SessionList> = .idle

    var body: some View {
        VStack {
            Picker("State", selection: $filterState) {
                ForEach(SessionListFilter.options, id: \.value) { option in
                    Text(option.label).tag(option.value)
                }
            }
            .padding(.horizontal)
            Picker("Owner", selection: $mine) {
                Text("Mine").tag(true)
                Text("Anyone").tag(false)
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)
            TextField("Search", text: $query)
                .textInputAutocapitalization(.never)
                .padding(.horizontal)
                .onSubmit { Task { await load() } }
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                List {
                    if let total = list.unfilteredTotal ?? list.total {
                        Text("\(list.sessions.count) of \(total)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    ForEach(list.sessions) { row in
                        NavigationLink(value: Route.session(row.sessionId)) {
                            SessionRowLabel(row: row)
                        }
                    }
                }
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            Color.clear
                .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                .accessibilityHidden(true)
        }
        .navigationTitle(project.map { "\($0) Sessions" } ?? "Sessions")
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .onChange(of: filterState) { _, _ in Task { await load() } }
        .onChange(of: mine) { _, _ in Task { await load() } }
        .refreshable { await load() }
    }

    private var listQuery: [String: String] {
        SessionListQuery.build(project: project, state: filterState, mine: mine, q: query)
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        let asked = listQuery
        do {
            let list: SessionList = try await model.get(UserAPI.path("sessions"), query: asked)
            if silent && asked != listQuery { return }
            state = .loaded(list)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct StartSessionView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let project: String
    @State private var prompt = ""
    @State private var title = ""
    @State private var mode = ""
    @State private var defaultMode = ""
    @State private var modelName = ""
    @State private var attachments: [AttachmentDraft] = []
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        Form {
            Section {
                TextField("Title", text: $title)
                TextField("Prompt", text: $prompt, axis: .vertical)
                    .lineLimit(6...16)
                Picker("Mode", selection: $mode) {
                    if StartMode.showsProjectDefault(canShip: model.gates?.canStartFixMode(project) == true) {
                        Text(StartMode.label("", defaultMode: defaultMode)).tag("")
                    }
                    ForEach(StartMode.visible(canShip: model.gates?.canStartFixMode(project) == true), id: \.self) { item in
                        Text(StartMode.label(item, defaultMode: defaultMode)).tag(item)
                    }
                }
                if model.gates?.canShip(project) == true {
                    ModelPicker(project: project, selection: $modelName)
                }
                AttachmentPicker(files: $attachments)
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
        .task {
            mode = StartMode.initial(canShip: model.gates?.canStartFixMode(project) == true)
            await loadDefault()
        }
    }

    private func loadDefault() async {
        if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)) {
            defaultMode = overview.defaultMode ?? ""
        }
    }

    private func start() async {
        busy = true
        defer { busy = false }
        do {
            var body: [String: Any] = ["prompt": prompt, "title": title]
            if !mode.isEmpty { body["mode"] = mode }
            if model.gates?.canShip(project) == true && !modelName.isEmpty { body["model"] = modelName }
            AttachmentDraft.put(&body, files: attachments)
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
    @State private var followAttachments: [AttachmentDraft] = []
    @State private var goal = ""
    @State private var label = ""
    @State private var live: LiveRun?
    @State private var ticks = 0
    @State private var opened: URL?
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            VStack(spacing: 0) {
                List {
                    Section {
                        OpaqueCard {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(SessionTitle.display(detail.goal, fallback: sessionId))
                                    .font(.title3.weight(.semibold))
                                Text(sessionId).font(.caption.monospaced()).foregroundStyle(.secondary)
                                HStack {
                                    if let label = detail.label { StatusChip(text: label) }
                                    if detail.labelManual == true {
                                        Text("manual").font(.caption).foregroundStyle(.secondary)
                                    } else if detail.label != nil {
                                        Text("auto").font(.caption).foregroundStyle(.secondary)
                                    }
                                    if detail.running == true { StatusChip(text: "running") }
                                    if let q = detail.queueLen, q > 0 { StatusChip(text: "queue \(q)") }
                                }
                                if let origin = detail.origin, !origin.isEmpty {
                                    Text("origin \(origin)").font(.caption.monospaced()).foregroundStyle(.secondary)
                                }
                                if detail.worktreeCleaned == true {
                                    Text("worktree cleaned").font(.caption).foregroundStyle(.secondary)
                                }
                                if let activity = detail.activity, !activity.isEmpty {
                                    Text(activity).font(.caption).foregroundStyle(.secondary)
                                }
                                if let phases = detail.phases?.text, !phases.isEmpty {
                                    Text(phases).font(.caption).foregroundStyle(.secondary)
                                }
                                if let owner = detail.ownerName { Text("Owner \(owner)").font(.caption) }
                                if let mode = detail.mode, !mode.isEmpty {
                                    Text(mode).font(.caption).foregroundStyle(.secondary)
                                }
                                if let phase = detail.phase ?? detail.casePhase, !phase.isEmpty {
                                    StatusChip(text: phase)
                                }
                                if let elapsed = detail.elapsed, !elapsed.isEmpty {
                                    Text(elapsed).font(.caption).foregroundStyle(.secondary)
                                }
                                if let started = detail.startedAt, !started.isEmpty {
                                    Text("Started \(started)").font(.caption).foregroundStyle(.secondary)
                                }
                                if let agent = detail.agent, !agent.isEmpty {
                                    Text(detail.model.map { "\(agent) · \($0)" } ?? agent)
                                        .font(.caption.monospaced())
                                } else if let modelName = detail.model, !modelName.isEmpty {
                                    Text(modelName).font(.caption.monospaced())
                                }
                                if let owners = detail.coOwnerIds, !owners.isEmpty {
                                    Text("\(owners.count) co-owners").font(.caption).foregroundStyle(.secondary)
                                }
                                if let completion = detail.completion {
                                    Text("Last completion").font(.caption.weight(.semibold))
                                    if let status = completion.status, !status.isEmpty {
                                        StatusChip(text: status)
                                    }
                                    if let files = completion.fileCount, files > 0 {
                                        Text("\(files) file\(files == 1 ? "" : "s")").font(.caption)
                                    }
                                    if let ins = completion.insertions, ins > 0 {
                                        Text("+\(ins)").font(.caption.monospaced())
                                    }
                                    if let del = completion.deletions, del > 0 {
                                        Text("-\(del)").font(.caption.monospaced())
                                    }
                                    if completion.uncommitted == true {
                                        StatusChip(text: "uncommitted")
                                    }
                                    if let risky = completion.risky, !risky.isEmpty {
                                        Text("Risky paths: \(risky.joined(separator: ", "))")
                                            .font(.caption.monospaced())
                                    }
                                }
                                if let verify = detail.lastVerify {
                                    Text(verify.summary ?? verify.name ?? "Last verify")
                                        .font(.caption)
                                    if let at = verify.at, !at.isEmpty {
                                        Text(at).font(.caption).foregroundStyle(.secondary)
                                    }
                                    if verify.ok == true {
                                        StatusChip(text: "verify pass")
                                    } else if verify.ok == false {
                                        StatusChip(text: "verify fail")
                                    }
                                    if verify.ok == false, let exit = verify.exitCode {
                                        Text("exit \(exit)").font(.caption.monospaced())
                                    }
                                    if let tail = verify.logTail, !tail.isEmpty {
                                        Text(tail)
                                            .font(.caption.monospaced())
                                            .foregroundStyle(.secondary)
                                    }
                                }
                                if let discord = detail.discordUrl, let link = URL(string: discord) {
                                    Link("Discord", destination: link)
                                }
                                NavigationLink("Turn log", value: Route.historyDetail(sessionId))
                                if let spend = detail.spend, !spend.strip.isEmpty {
                                    Text(spend.strip)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .accessibilityLabel("Session spend \(spend.strip)")
                                }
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
                    if let project = detail.project, SessionContinue.visible(canContinue: model.gates?.canContinue(project) == true, closed: detail.isClosedCase) {
                        Section("Continue") {
                            TextField("Follow-up", text: $followUp, axis: .vertical)
                            AttachmentPicker(files: $followAttachments)
                            GlassChrome {
                                Button("Send") { Task { await continueRun(intent: nil) } }
                                    .buttonStyle(.glass)
                                    .accessibilityLabel("Continue session")
                            }
                            if canFixAndShip(detail, project: project) {
                                Button("Fix & ship") { Task { await continueRun(intent: "fix") } }
                                    .accessibilityLabel("Fix and ship")
                            }
                        }
                    }
                    Section("Control") {
                        if let project = detail.project, model.gates?.canControl(project) == true {
                            if SessionClaim.visible(label: detail.label) {
                                Button("Claim") { Task { await act("claim") } }
                            }
                            if ClosedCaseGate.showLabelGoal(canControl: true, closed: detail.isClosedCase) {
                                TextField("Label", text: $label)
                                Button("Set label") { Task { await setLabel() } }
                                TextField("Goal", text: $goal)
                                Button("Set goal") { Task { await setGoal() } }
                            }
                        }
                        if canControl(detail) {
                            GlassChrome {
                                ConfirmButton(title: "Cancel run", message: "Cancel the active run on this session?") {
                                    Task { await act("cancel") }
                                }
                                .buttonStyle(.glass)
                                .accessibilityLabel("Cancel run")
                            }
                            if SessionAbandon.visible(label: detail.label) {
                                ConfirmButton(title: "Abandon", message: "Reset and abandon this session?") {
                                    Task { await act("reset") }
                                }
                                .disabled(!SessionAbandon.enabled(running: detail.running, label: detail.label))
                                .accessibilityHint(SessionAbandon.enabled(running: detail.running) ? "" : "Cancel the active run before abandoning")
                            }
                        }
                        if WorktreeDiff.enabled(hasWorktree: detail.hasWorktree) {
                            NavigationLink("Diff", value: Route.sessionDiff(sessionId))
                        } else {
                            Text("Diff")
                                .foregroundStyle(.secondary)
                                .accessibilityLabel("Diff")
                                .accessibilityHint("Worktree no longer on disk")
                        }
                        if let key = detail.caseKey, !key.isEmpty {
                            NavigationLink("Case \(key)", value: Route.caseKey(key))
                        }
                    }
                    if let queue = detail.queue, !queue.isEmpty {
                        Section("Queue") {
                            ForEach(queue) { item in
                                HStack {
                                    if let pos = QueuePosition.label(item.position) {
                                        Text(pos)
                                            .font(.caption.monospaced())
                                            .foregroundStyle(.secondary)
                                    }
                                    VStack(alignment: .leading) {
                                        Text(item.authorName ?? item.authorId ?? item.taskId)
                                        Text("\(item.mode ?? "") \(item.intent ?? "")")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    if QueuePick.canRemove(authorId: item.authorId, actorId: model.who?.actorId, canControl: canControl(detail)) {
                                        Button("Remove") { Task { await dequeue(item.taskId) } }
                                            .accessibilityLabel("Remove queued item \(item.taskId)")
                                    }
                                }
                            }
                        }
                    }
                    if let questions = detail.openQuestions, !questions.isEmpty {
                        Section("Open questions") {
                            ForEach(questions) { q in
                                QuestionRow(
                                    sessionId: sessionId,
                                    project: detail.project ?? "",
                                    question: q,
                                    closed: detail.isClosedCase
                                ) {
                                    Task { await load() }
                                }
                            }
                        }
                    }
                    if let issues = detail.issues, !issues.isEmpty {
                        Section("Bound issues") {
                            ForEach(issues) { issue in
                                BoundIssueRow(project: detail.project, issue: issue)
                            }
                        }
                    }
                    if let prs = detail.prs, !prs.isEmpty {
                        Section("Pull requests") {
                            ForEach(prs) { pr in
                                VStack(alignment: .leading) {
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
                                    if pr.isDraft == true { StatusChip(text: "draft") }
                                    if let title = pr.title, !title.isEmpty {
                                        Text(title).font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                    if let live, live.busy {
                        Section("Running now") { LiveRunView(run: live) }
                    }
                    Section("Transcript") {
                        SessionTranscript(detail: detail, sessionId: sessionId) { path, name in
                            Task { await download(path, name: name) }
                        }
                    }
                    Section("Files") {
                        if detail.listedFiles.isEmpty {
                            Text("No files")
                                .foregroundStyle(.secondary)
                        } else {
                            ForEach(detail.listedFiles) { item in
                                Button(item.label) {
                                    Task { await download(item.downloadPath(sessionId: sessionId), name: item.file.name) }
                                }
                                .accessibilityLabel("Download \(item.label)")
                            }
                        }
                    }
                    if let error { Text(error).foregroundStyle(.red) }
                }
                Color.clear
                    .frame(height: sessionBottomInset)
                    .accessibilityHidden(true)
            }
        }
        .navigationTitle("Session")
        .quickLookPreview($opened)
        .task { await load(); await refreshLive() }
        .autoRefresh(every: 2) { await refreshLive() }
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

    /// The streaming reply every two seconds. The full session is read again
    /// only when a run starts or ends, and otherwise about every ten seconds.
    private func refreshLive() async {
        guard case .loaded = state else { return }
        ticks += 1
        let next: LiveRun? = try? await model.get(UserAPI.path("sessions", sessionId, "live"))
        let changed = next != nil && (next?.running != live?.running || next?.queueLen != live?.queueLen)
        if let next { live = next }
        if changed || ticks % 5 == 0 { await load(silent: true) }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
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
                if detail.casePhase == nil { detail.casePhase = status.casePhase }
                if detail.phase == nil { detail.phase = status.casePhase }
            }
            if !silent {
                // A silent reload must not replace what the person is typing.
                goal = detail.goal ?? ""
                label = detail.label ?? ""
            }
            state = .loaded(detail)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func canFixAndShip(_ detail: SessionDetail, project: String) -> Bool {
        guard model.gates?.canStartFixMode(project) == true else { return false }
        let mode = (detail.mode ?? "").lowercased()
        let phase = (detail.phase ?? "").lowercased()
        return mode == "investigate" || phase == "investigate"
    }

    private func continueRun(intent: String?) async {
        do {
            var body: [String: Any] = ["prompt": followUp]
            if let intent, !intent.isEmpty { body["intent"] = intent }
            AttachmentDraft.put(&body, files: followAttachments)
            _ = try await model.post(UserAPI.path("sessions", sessionId, "continue"), body: body) as StartResult
            followUp = ""
            followAttachments = []
            await model.focusSession(sessionId, startedOrContinued: true)
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func act(_ name: String) async {
        if name == "claim", case .loaded(let detail) = state, !SessionClaim.visible(label: detail.label) {
            return
        }
        if name == "reset", case .loaded(let detail) = state, !SessionAbandon.enabled(running: detail.running, label: detail.label) {
            return
        }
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

    private func dequeue(_ taskId: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, "dequeue"), body: QueuePick.dequeueBody(taskId: taskId)) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func download(_ path: String, name: String) async {
        guard let client = model.client, !name.isEmpty else { return }
        do {
            let data = try await client.download(path)
            opened = try DownloadedFile.save(data, name: name)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct BoundIssueRow: View {
    let project: String?
    let issue: BoundIssue

    var body: some View {
        switch BoundIssueOpen.target(project: project, issue: issue) {
        case .issue(let number, let owner, let repo):
            NavigationLink(issue.label, value: Route.issue(project ?? "", number, owner, repo))
        case .linear(let id):
            NavigationLink(issue.label, value: Route.linearIssue(project ?? "", id))
        case .clickup(let id):
            NavigationLink(issue.label, value: Route.clickupTask(project ?? "", id))
        case .external(let url):
            if let link = URL(string: url) {
                Link(issue.label, destination: link)
            } else {
                Text(issue.label)
            }
        case .none:
            Text(issue.label)
        }
    }
}

struct QuestionRow: View {
    @Environment(AppModel.self) private var model
    let sessionId: String
    let project: String
    let question: OpenQuestion
    var closed: Bool = false
    var onAnswered: () -> Void
    @State private var freeAnswer = ""
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(question.text ?? question.id)
            if question.status == "answered", let a = question.answer {
                Text(a).foregroundStyle(.secondary)
            } else if ClosedCaseGate.showDecisionAnswer(canAnswer: model.gates?.canAnswerQuestion(project) == true, closed: closed) {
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
                    HStack {
                        if let n = turn.n { Text("#\(n)").font(.caption.monospaced()) }
                        if let status = turn.status, !status.isEmpty { StatusChip(text: status) }
                        Text(turn.user ?? "turn").font(.caption).foregroundStyle(.secondary)
                        if let at = turn.at, !at.isEmpty {
                            Text(at).font(.caption.monospaced()).foregroundStyle(.secondary)
                        }
                        if let exit = turn.exitCode, exit != 0 {
                            Text("exit \(exit)").font(.caption.monospaced())
                        }
                        if let elapsed = turn.elapsed, !elapsed.isEmpty {
                            Text(elapsed).font(.caption).foregroundStyle(.secondary)
                        }
                        if let sid = turn.sessionId, !sid.isEmpty {
                            Text(sid).font(.caption.monospaced()).foregroundStyle(.secondary)
                        }
                    }
                    if let prompt = turn.prompt, !prompt.isEmpty {
                        MarkdownText(prompt).font(.subheadline)
                    }
                    if let response = turn.response, !response.isEmpty {
                        MarkdownText(response)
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
                    ForEach(turn.artifacts ?? []) { file in
                        if let download {
                            Button(file.summary) {
                                download(UserAPI.path("sessions", sessionId, "artifacts", file.name), file.name)
                            }
                            .accessibilityLabel("Download turn artifact \(file.name)")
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
