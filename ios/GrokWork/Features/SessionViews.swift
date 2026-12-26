import QuickLook
import SwiftUI
import UniformTypeIdentifiers

enum AttachmentImport {
    static func add(_ urls: [URL], to files: [AttachmentDraft]) -> ([AttachmentDraft], String?) {
        var next = files
        var problem: String?
        for url in urls {
            let accessed = url.startAccessingSecurityScopedResource()
            defer { if accessed { url.stopAccessingSecurityScopedResource() } }
            do {
                let data = try Data(contentsOf: url)
                if data.count > UserAPILimit.decodedUploadBytes {
                    problem = "\(url.lastPathComponent) exceeds the 50 MiB upload limit."
                    continue
                }
                next.append(AttachmentDraft(name: url.lastPathComponent, data: data))
            } catch {
                problem = error.localizedDescription
            }
        }
        if next.count > 10 {
            problem = "At most 10 attachments."
            next = Array(next.prefix(10))
        }
        return (next, problem)
    }
}

/// Attachment rows for a form.
struct AttachmentPicker: View {
    @Binding var files: [AttachmentDraft]
    @State private var importing = false
    @State private var error: String?

    var body: some View {
        ForEach(files) { file in
            Label(file.name, systemImage: "doc")
        }
        .onDelete { files.remove(atOffsets: $0) }
        Button { importing = true } label: { Label("Attach files", systemImage: "paperclip") }
            .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                guard case .success(let urls) = result else { return }
                (files, error) = AttachmentImport.add(urls, to: files)
            }
        if let error { Text(error).font(.caption).foregroundStyle(.red) }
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
        VStack(alignment: .leading, spacing: 4) {
            Text(hit.goal?.isEmpty == false ? hit.goal ?? "" : hit.sessionId).lineLimit(2)
            MetaRow {
                if let label = hit.label, !label.isEmpty { StatusChip(text: label) }
                if showKind, let badge = hit.kindBadge {
                    StatusChip(text: badge)
                }
                if hit.busy == true { StatusChip(text: "running") }
                if let n = hit.queueLen, n > 0 { StatusChip(text: "\(n) queued") }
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
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                Section {
                    ForEach(list.sessions) { row in
                        NavigationLink(value: Route.session(row.sessionId)) {
                            SessionRowLabel(row: row)
                        }
                    }
                } footer: {
                    if let total = list.unfilteredTotal ?? list.total, !list.sessions.isEmpty {
                        Text("\(list.sessions.count) of \(total)")
                    }
                }
            }
            .overlay {
                if list.sessions.isEmpty {
                    if query.isEmpty {
                        ContentUnavailableView("No sessions", systemImage: "bubble.left.and.bubble.right", description: Text("Change the filter to see others."))
                    } else {
                        ContentUnavailableView.search(text: query)
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Sessions")
        .navigationSubtitle([project ?? "", filterLabel, mine ? "Mine" : "Anyone"].filter { !$0.isEmpty }.joined(separator: " · "))
        .searchable(text: $query, prompt: "Search sessions")
        .textInputAutocapitalization(.never)
        .onSubmit(of: .search) { Task { await load() } }
        .onChange(of: query) { _, text in if text.isEmpty { Task { await load() } } }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: filterState != SessionListFilter.default || mine != SessionListQuery.signedInDefaultMine) {
                    Picker("Owner", selection: $mine) {
                        Text("Mine").tag(true)
                        Text("Anyone").tag(false)
                    }
                    Picker("State", selection: $filterState) {
                        ForEach(SessionListFilter.options, id: \.value) { option in
                            Text(option.label).tag(option.value)
                        }
                    }
                }
            }
            if let project, model.gates?.canStart(project) == true {
                ToolbarItem(placement: .topBarTrailing) {
                    NavigationLink(value: Route.start(project)) { Label("Start session", systemImage: "plus") }
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 10) { await load(silent: true) }
        .onChange(of: filterState) { _, _ in Task { await load() } }
        .onChange(of: mine) { _, _ in Task { await load() } }
        .refreshable { await load() }
    }

    private var filterLabel: String {
        SessionListFilter.options.first { $0.value == filterState }?.label ?? filterState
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
                TextField("What should it do?", text: $prompt, axis: .vertical)
                    .lineLimit(6...16)
                    .accessibilityLabel("Prompt")
                TextField("Title (optional)", text: $title)
            }
            Section {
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
            }
            Section { AttachmentPicker(files: $attachments) }
            if let error { Text(error).foregroundStyle(.red) }
        }
        .clearsFloatingTabBar()
        .navigationTitle("New session")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button(busy ? "Starting…" : "Start") { Task { await start() } }
                    .disabled(busy || prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("Start session")
            }
        }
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
    /// The full history, once the person asks for the turns the session GET leaves out.
    @State private var earlier: [Turn] = []
    @State private var loadingEarlier = false
    @State private var opened: URL?
    @State private var error: String?
    @State private var sending = false
    @State private var editingGoal = false
    @State private var confirmingCancel = false
    @State private var confirmingAbandon = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            List {
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(SessionTitle.display(detail.goal, fallback: detail.caseKey ?? "Session"))
                            .font(.title3.weight(.semibold))
                        MetaRow {
                            if detail.running == true { StatusChip(text: "running") }
                            if let q = detail.queueLen, q > 0 { StatusChip(text: "\(q) queued") }
                            if let label = detail.label, !label.isEmpty { StatusChip(text: label) }
                            if let phase = detail.phase ?? detail.casePhase, !phase.isEmpty { StatusChip(text: phase) }
                            if let owner = detail.ownerName, !owner.isEmpty { Text(owner) }
                            if let modelName = detail.model ?? detail.agent, !modelName.isEmpty { Text(modelName) }
                            if let elapsed = detail.elapsed, !elapsed.isEmpty { Text(elapsed) }
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        if let activity = detail.activity, !activity.isEmpty {
                            Text(activity).font(.footnote).foregroundStyle(.secondary)
                        }
                        if let phases = detail.phases?.text, !phases.isEmpty {
                            Text(phases.replacingOccurrences(of: "**", with: "")).font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
                if let error { Section { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) } }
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
                if let live, live.busy {
                    Section("Running now") { LiveRunView(run: live) }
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
                                    Button { Task { await dequeue(item.taskId) } } label: { Image(systemName: "xmark.circle.fill") }
                                    .buttonStyle(.borderless)
                                    .foregroundStyle(.secondary)
                                        .accessibilityLabel("Remove queued item \(item.taskId)")
                                }
                            }
                        }
                    }
                }
                Section {
                    if WorktreeDiff.enabled(hasWorktree: detail.hasWorktree) {
                        RouteRow("Changes", "plus.forwardslash.minus", .sessionDiff(sessionId))
                    } else {
                        LabeledContent {
                            Text("Worktree removed")
                        } label: {
                            Label("Changes", systemImage: "plus.forwardslash.minus")
                        }
                        .foregroundStyle(.secondary)
                        .accessibilityHint("Worktree no longer on disk")
                    }
                    if let key = detail.caseKey, !key.isEmpty {
                        RouteRow("Case \(key)", "lifepreserver", .caseKey(key))
                    }
                    if let project = detail.project, canFixAndShip(detail, project: project) {
                        Button { Task { await continueRun(intent: "fix") } } label: { Label("Fix & ship", systemImage: "shippingbox") }
                            .disabled(sending)
                            .accessibilityLabel("Fix and ship")
                    }
                }
                if let prs = detail.prs, !prs.isEmpty {
                    Section("Pull requests") {
                        ForEach(prs) { pr in
                            if let url = pr.url, let parsed = URL(string: url), case .pr(let o, let r, let n) = DeepLink.parse(parsed) {
                                NavigationLink(value: Route.pr(o, r, n)) { pullRow(pr, number: pr.number ?? n) }
                            } else {
                                pullRow(pr, number: pr.number ?? 0)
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
                if !detail.listedFiles.isEmpty {
                    Section("Files") {
                        ForEach(detail.listedFiles) { item in
                            Button {
                                Task { await download(item.downloadPath(sessionId: sessionId), name: item.file.name) }
                            } label: {
                                Label(item.label, systemImage: "doc")
                            }
                            .accessibilityLabel("Download \(item.label)")
                        }
                    }
                }
                results(detail)
                if earlier.isEmpty, detail.earlierTurnCount > 0 {
                    Section {
                        Button { Task { await loadEarlier() } } label: {
                            Label("Show \(detail.earlierTurnCount) earlier turn\(detail.earlierTurnCount == 1 ? "" : "s")", systemImage: "clock.arrow.circlepath")
                        }
                        .disabled(loadingEarlier)
                    }
                }
                SessionTranscript(turns: detail.turns(withEarlier: earlier), sessionId: sessionId) { path, name in
                    Task { await download(path, name: name) }
                }
                about(detail)
            }
            .safeAreaBar(edge: .bottom, spacing: 0) {
                if let project = detail.project, SessionContinue.visible(canContinue: model.gates?.canContinue(project) == true, closed: detail.isClosedCase) {
                    Composer(placeholder: "Follow up…", text: $followUp, files: $followAttachments, sending: sending) {
                        Task { await continueRun(intent: nil) }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Session")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.hidden, for: .tabBar)
        .toolbar {
            if case .loaded(let detail) = state {
                ToolbarItem(placement: .topBarTrailing) { actionsMenu(detail) }
            }
        }
        .alert("Goal", isPresented: $editingGoal) {
            TextField("Goal", text: $goal)
            Button("Save") { Task { await setGoal() } }
            Button("Cancel", role: .cancel) {}
        }
        .confirmationDialog("Cancel the active run on this session?", isPresented: $confirmingCancel, titleVisibility: .visible) {
            Button("Cancel run", role: .destructive) { Task { await act("cancel") } }
            Button("Keep running", role: .cancel) {}
        }
        .confirmationDialog("Reset and abandon this session?", isPresented: $confirmingAbandon, titleVisibility: .visible) {
            Button("Abandon", role: .destructive) { Task { await act("reset") } }
        }
        .quickLookPreview($opened)
        .task { await load(); await refreshLive() }
        .autoRefresh(every: 2) { await refreshLive() }
        .refreshable { await load(silent: true) }
    }

    private var project: String {
        if case .loaded(let detail) = state { return detail.project ?? "" }
        return ""
    }

    private func actionsMenu(_ detail: SessionDetail) -> some View {
        Menu {
            Section {
                if model.focusedSessionId == sessionId {
                    Button("Unfocus", systemImage: "scope") { Task { await model.unfocus() } }
                } else {
                    Button("Focus", systemImage: "scope") { Task { await model.focusSession(sessionId) } }
                }
                if model.gates?.canWatch() == true {
                    Button("Watch", systemImage: "bell") { Task { await act("watch") } }
                    Button("Unwatch", systemImage: "bell.slash") { Task { await act("unwatch") } }
                }
                if let discord = detail.discordUrl, let link = URL(string: discord) {
                    Link(destination: link) { Label("Open in Discord", systemImage: "bubble.left") }
                }
            }
            if let project = detail.project, model.gates?.canControl(project) == true {
                Section {
                    if SessionClaim.visible(label: detail.label) {
                        Button("Claim", systemImage: "hand.raised") { Task { await act("claim") } }
                    }
                    if ClosedCaseGate.showLabelGoal(canControl: true, closed: detail.isClosedCase) {
                        Picker(selection: Binding(get: { detail.label ?? "" }, set: { next in label = next; Task { await setLabel() } })) {
                            ForEach(SessionLabels.choices(current: detail.label ?? ""), id: \.self) { Text(StatusStyle.label($0)).tag($0) }
                        } label: {
                            Label("Label", systemImage: "tag")
                        }
                        .pickerStyle(.menu)
                        Button("Edit goal", systemImage: "pencil") {
                            goal = detail.goal ?? ""
                            editingGoal = true
                        }
                    }
                }
            }
            if canControl(detail) {
                Section {
                    Button("Cancel run", systemImage: "stop.circle", role: .destructive) { confirmingCancel = true }
                        .disabled(detail.running != true && (detail.queueLen ?? 0) == 0)
                    if SessionAbandon.visible(label: detail.label) {
                        Button("Abandon", systemImage: "trash", role: .destructive) { confirmingAbandon = true }
                            .disabled(!SessionAbandon.enabled(running: detail.running, label: detail.label))
                    }
                }
            }
        } label: {
            Label("Session actions", systemImage: "ellipsis")
        }
        .menuOrder(.fixed)
    }

    private func pullRow(_ pr: TrackedPR, number: Int) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(pr.title?.isEmpty == false ? pr.title ?? "" : "Pull request").lineLimit(2)
            MetaRow {
                Text("#\(number)").font(.caption.monospaced()).foregroundStyle(.secondary)
                if let state = pr.state, !state.isEmpty { StatusChip(text: state) }
                if pr.isDraft == true { StatusChip(text: "draft") }
            }
        }
    }

    @ViewBuilder
    private func results(_ detail: SessionDetail) -> some View {
        if let completion = detail.completion {
            Section("Last run") {
                VStack(alignment: .leading, spacing: 6) {
                    MetaRow {
                        if let status = completion.status, !status.isEmpty { StatusChip(text: status) }
                        if completion.uncommitted == true { StatusChip(text: "uncommitted") }
                        if let files = completion.fileCount, files > 0 { Text("\(files) file\(files == 1 ? "" : "s")") }
                        if let ins = completion.insertions, ins > 0 { Text("+\(ins)").foregroundStyle(.green) }
                        if let del = completion.deletions, del > 0 { Text("−\(del)").foregroundStyle(.red) }
                    }
                    .font(.subheadline)
                    if let risky = completion.risky, !risky.isEmpty {
                        Text("Risky paths: \(risky.joined(separator: ", "))").font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                }
            }
        }
        if let verify = detail.lastVerify {
            Section("Last verify") {
                VStack(alignment: .leading, spacing: 6) {
                    Text(verify.summary ?? verify.name ?? "Verify")
                    MetaRow {
                        if let ok = verify.ok { StatusChip(text: ok ? "passed" : "failed") }
                        if verify.ok == false, let exit = verify.exitCode { Text("exit \(exit)") }
                        if let at = verify.at, !at.isEmpty { Text(DisplayDate.text(at)) }
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    if let tail = verify.logTail, !tail.isEmpty {
                        Text(tail).font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private func about(_ detail: SessionDetail) -> some View {
        Section("About") {
            LabeledContent("Session") { Text(sessionId).font(.footnote.monospaced()).textSelection(.enabled) }
            if let mode = detail.mode, !mode.isEmpty { LabeledContent("Mode", value: StatusStyle.label(mode)) }
            if let agent = detail.agent, !agent.isEmpty { LabeledContent("Agent", value: agent) }
            if let started = detail.startedAt, !started.isEmpty { LabeledContent("Started", value: DisplayDate.text(started)) }
            if detail.label?.isEmpty == false {
                LabeledContent("Label set", value: detail.labelManual == true ? "By hand" : "Automatically")
            }
            if let owners = detail.coOwnerIds, !owners.isEmpty { LabeledContent("Co-owners", value: "\(owners.count)") }
            if let origin = detail.origin, !origin.isEmpty { LabeledContent("Origin", value: origin) }
            if detail.worktreeCleaned == true { LabeledContent("Worktree", value: "Cleaned") }
            if let spend = detail.spend, !spend.strip.isEmpty {
                LabeledContent("Spend", value: spend.strip).accessibilityLabel("Session spend \(spend.strip)")
            }
        }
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
            // Enough new turns while the page is open would leave a gap between the two lists.
            if let last = earlier.last?.n, last < detail.earlierTurnCount { await loadEarlier() }
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func loadEarlier() async {
        loadingEarlier = true
        defer { loadingEarlier = false }
        do {
            let all: SessionDetail = try await model.get(UserAPI.path("history", sessionId))
            earlier = all.turns ?? []
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func canFixAndShip(_ detail: SessionDetail, project: String) -> Bool {
        guard model.gates?.canStartFixMode(project) == true else { return false }
        let mode = (detail.mode ?? "").lowercased()
        let phase = (detail.phase ?? "").lowercased()
        return mode == "investigate" || phase == "investigate"
    }

    private func continueRun(intent: String?) async {
        sending = true
        defer { sending = false }
        do {
            var body: [String: Any] = ["prompt": followUp]
            if let intent, !intent.isEmpty { body["intent"] = intent }
            AttachmentDraft.put(&body, files: followAttachments)
            _ = try await model.post(UserAPI.path("sessions", sessionId, "continue"), body: body) as StartResult
            followUp = ""
            followAttachments = []
            error = nil
            await model.focusSession(sessionId, startedOrContinued: true)
            await load(silent: true)
            await refreshLive()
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

enum SessionLabels {
    /// The labels a person can set. A label outside this list stays selectable
    /// while it is the current one, so the picker never shows an empty choice.
    static let all = ["open", "in_progress", "blocked", "needs_review", "done", "abandoned"]

    static func choices(current: String) -> [String] {
        current.isEmpty || all.contains(current) ? all : [current] + all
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
                        .buttonStyle(.bordered)
                    }
                } else {
                    TextField("Answer", text: $freeAnswer)
                    Button("Answer") {
                        Task { await answer(["answer": freeAnswer]) }
                    }
                    .buttonStyle(.borderedProminent)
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
    let turns: [Turn]
    var sessionId: String = ""
    var download: ((String, String) -> Void)? = nil
    var body: some View {
        ForEach(turns) { turn in
            Section {
                VStack(alignment: .leading, spacing: 10) {
                    MetaRow {
                        Text(turn.user?.isEmpty == false ? turn.user ?? "" : "Turn").fontWeight(.semibold).foregroundStyle(.primary)
                        if let status = turn.status, !status.isEmpty, !["ok", "done"].contains(status) { StatusChip(text: status) }
                        if let exit = turn.exitCode, exit != 0 { Text("exit \(exit)") }
                        if let at = turn.at, !at.isEmpty { Text(DisplayDate.text(at)) }
                        if let elapsed = turn.elapsed, !elapsed.isEmpty { Text(elapsed) }
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    if let prompt = turn.prompt, !prompt.isEmpty {
                        MarkdownText(prompt)
                            .padding(12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(Theme.fill, in: .rect(cornerRadius: 14))
                    }
                    if let response = turn.response, !response.isEmpty {
                        MarkdownText(response)
                    }
                    if let error = turn.error, !error.isEmpty {
                        Text(error).foregroundStyle(.red)
                    }
                    ForEach(turn.files ?? []) { file in
                        if let n = turn.n, let download {
                            Button {
                                download(UserAPI.path("sessions", sessionId, "turns", String(n), "files", file.name), file.name)
                            } label: {
                                Label(file.summary, systemImage: "doc").font(.subheadline).multilineTextAlignment(.leading)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("Download turn file \(file.name)")
                        } else {
                            Text(file.summary)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    ForEach(turn.artifacts ?? []) { file in
                        if let download {
                            Button {
                                download(UserAPI.path("sessions", sessionId, "artifacts", file.name), file.name)
                            } label: {
                                Label(file.summary, systemImage: "doc").font(.subheadline).multilineTextAlignment(.leading)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("Download turn artifact \(file.name)")
                        } else {
                            Text(file.summary)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            } header: {
                if turn.id == turns.first?.id { Text("Transcript") }
            }
        }
    }
}
