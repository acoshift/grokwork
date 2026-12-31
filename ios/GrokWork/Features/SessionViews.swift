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

/// Starts agent work from a record: what to add, on which model, and in which
/// session. It opens the session it started.
struct DispatchSheet: View {
    @Environment(AppModel.self) private var model
    let title: String
    let project: String
    var kind: ModelPicker.Kind = .task
    var note = ""
    /// Sessions that could take the work. Empty means it always starts a new one.
    var sessions: [BoundSession] = []
    let start: ([String: Any]) async throws -> StartResult
    @State private var extra = ""
    @State private var modelName = ""
    @State private var threadId: String

    init(_ title: String, project: String, kind: ModelPicker.Kind = .task, note: String = "", sessions: [BoundSession] = [], start: @escaping ([String: Any]) async throws -> StartResult) {
        self.title = title
        self.project = project
        self.kind = kind
        self.note = note
        self.sessions = sessions
        self.start = start
        _threadId = State(initialValue: ReusePick.defaultThreadId(sessions))
    }

    private var canShip: Bool { model.gates?.canShip(project) == true }

    var body: some View {
        FormSheet(title: title, confirm: "Start", note: note) {
            let forceNew = !sessions.isEmpty && threadId.isEmpty
            let body = DispatchBody.build(extra: extra, model: modelName, forceNew: forceNew, canShip: canShip, threadId: threadId)
            let result = try await start(body)
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } fields: {
            TextField("Extra instructions (optional)", text: $extra, axis: .vertical).lineLimit(3...10)
            if !sessions.isEmpty {
                Picker("Run in", selection: $threadId) {
                    ForEach(sessions) { Text(SessionTitle.display($0.goal, fallback: $0.sessionId) + ($0.busy == true ? " (running)" : "")).tag($0.sessionId) }
                    Text("A new session").tag("")
                }
            }
            // A session that goes on keeps the model it started with.
            if canShip, threadId.isEmpty {
                ModelPicker(project: project, kind: kind, selection: $modelName)
            }
        }
    }
}

/// The sessions that already work on a record.
struct BoundSessionsSection: View {
    let sessions: [BoundSession]?
    var showKind = false

    var body: some View {
        if let sessions, !sessions.isEmpty {
            Section("Sessions") {
                ForEach(sessions) { hit in
                    NavigationLink(value: Route.session(hit.sessionId)) {
                        RecordRow(
                            title: SessionTitle.display(hit.goal, fallback: hit.sessionId),
                            states: [hit.busy == true ? "running" : nil, (hit.queueLen ?? 0) > 0 ? "\(hit.queueLen ?? 0) queued" : nil, hit.label],
                            facts: [showKind ? hit.kindBadge.map { StatusStyle.label($0) } : nil, hit.displayOwner]
                        )
                    }
                }
            }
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
                        SessionLink(row: row, showsProject: project == nil)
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
            ToolbarItem(placement: .topBarTrailing) { NewSessionButton(project: project) }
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
        if !silent { state.begin() }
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
    @AppStorage("lastStartProject") private var lastProject = ""
    let draft: SessionDraft
    @State private var project = ""
    @State private var prompt = ""
    @State private var title = ""
    @State private var mode = ""
    @State private var defaultMode = ""
    @State private var modelName = ""
    @State private var attachments: [AttachmentDraft] = []
    @FocusState private var typing: Bool

    private var projects: [String] {
        guard let gates = model.gates else { return [] }
        return (model.who?.projects ?? []).filter(gates.canStart)
    }

    private var canFix: Bool { model.gates?.canStartFixMode(project) == true }

    var body: some View {
        FormSheet(
            title: "New session",
            confirm: "Start",
            disabled: project.isEmpty || prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            submit: start
        ) {
            TextField("What should it do?", text: $prompt, axis: .vertical)
                .lineLimit(5...16)
                .focused($typing)
                .accessibilityLabel("Prompt")
            if draft.project == nil {
                Picker("Project", selection: $project) {
                    if project.isEmpty { Text("Choose").tag("") }
                    ForEach(projects, id: \.self) { Text($0).tag($0) }
                }
            } else {
                LabeledContent("Project", value: project)
            }
            if !project.isEmpty {
                Picker("Mode", selection: $mode) {
                    if StartMode.showsProjectDefault(canShip: canFix) {
                        Text(StartMode.label("", defaultMode: defaultMode)).tag("")
                    }
                    ForEach(StartMode.visible(canShip: canFix), id: \.self) { item in
                        Text(StartMode.label(item, defaultMode: defaultMode)).tag(item)
                    }
                }
            }
            if !project.isEmpty, model.gates?.canShip(project) == true {
                ModelPicker(project: project, selection: $modelName).id(project)
            }
            TextField("Title (optional)", text: $title)
            AttachmentPicker(files: $attachments)
        }
        .onAppear {
            guard project.isEmpty else { return }
            project = StartProject.initial(asked: draft.project, last: lastProject, allowed: projects)
            typing = true
        }
        .task(id: project) {
            // Another project has its own modes, models, and default.
            mode = StartMode.initial(canShip: canFix)
            modelName = ""
            defaultMode = ""
            guard !project.isEmpty else { return }
            if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)), !Task.isCancelled {
                defaultMode = overview.defaultMode ?? ""
            }
        }
    }

    private func start() async throws {
        var body: [String: Any] = ["prompt": prompt, "title": title]
        if !mode.isEmpty { body["mode"] = mode }
        if model.gates?.canShip(project) == true && !modelName.isEmpty { body["model"] = modelName }
        AttachmentDraft.put(&body, files: attachments)
        let result: StartResult = try await model.post(UserAPI.path("projects", project, "sessions"), body: body)
        lastProject = project
        await model.focusSession(result.sessionId, startedOrContinued: true)
        model.pendingLink = .session(result.sessionId)
    }
}

enum StartProject {
    /// The project the sheet was opened for, else the one used last, else the
    /// only one there is.
    static func initial(asked: String?, last: String, allowed: [String]) -> String {
        if let asked, !asked.isEmpty { return asked }
        if allowed.contains(last) { return last }
        return allowed.count == 1 ? allowed[0] : ""
    }
}

/// A session reads as a conversation. Its records are one tap away above it,
/// and everything else is in the details sheet.
struct SessionDetailView: View {
    @Environment(AppModel.self) private var model
    let sessionId: String
    @State private var state: LoadState<SessionDetail> = .idle
    @State private var followUp = ""
    @State private var followAttachments: [AttachmentDraft] = []
    @State private var goal = ""
    @State private var live: LiveRun?
    @State private var ticks = 0
    /// The full history, once the person asks for the turns the session GET leaves out.
    @State private var earlier: [Turn] = []
    @State private var loadingEarlier = false
    @State private var opened: URL?
    @State private var error: String?
    @State private var sending = false
    @State private var editingGoal = false
    @State private var showingDetails = false
    @State private var confirmingCancel = false
    @State private var confirmingAbandon = false
    @State private var confirmingShipAnyway = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    header(detail)
                    if let notice = detail.notice, !notice.isEmpty {
                        Text(notice)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                    if let warning = detail.overlapWarning {
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: "exclamationmark.triangle")
                            Text(warning)
                                .font(.footnote)
                            Spacer(minLength: 0)
                            Button("Show") { showingDetails = true }
                                .buttonStyle(.bordered)
                                .buttonBorderShape(.capsule)
                                .controlSize(.small)
                        }
                    }
                    if earlier.isEmpty, detail.earlierTurnCount > 0 {
                        Button { Task { await loadEarlier() } } label: {
                            Label("Show \(detail.earlierTurnCount) earlier turn\(detail.earlierTurnCount == 1 ? "" : "s")", systemImage: "clock.arrow.circlepath")
                        }
                        .buttonStyle(.bordered)
                        .buttonBorderShape(.capsule)
                        .controlSize(.small)
                        .frame(maxWidth: .infinity)
                        .disabled(loadingEarlier)
                    }
                    SessionTranscript(turns: detail.turns(withEarlier: earlier), sessionId: sessionId) { path, name in
                        Task { await download(path, name: name) }
                    }
                    if let live, live.busy { LiveRunView(run: live) }
                    queue(detail)
                    questions(detail)
                    if live?.running != true, let blocked = detail.shipBlocked, !blocked.isEmpty {
                        shipBlockedCard(detail, reason: blocked)
                    }
                    if live?.busy != true, let completion = detail.completion { LastRunCard(completion: completion) }
                    if let error { Label(error, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.red) }
                }
                .frame(maxWidth: 720, alignment: .leading)
                .padding()
                .frame(maxWidth: .infinity)
            }
            .followsNewest()
            .scrollDismissesKeyboard(.interactively)
            .safeAreaBar(edge: .top, spacing: 0) { SessionRecords(sessionId: sessionId, detail: detail) }
            .safeAreaBar(edge: .bottom, spacing: 0) { bottom(detail) }
            .navigationTitle(SessionTitle.display(detail.goal, fallback: detail.caseKey ?? "Session"))
            .navigationSubtitle(Text(FactLine.text(states: detail.states.prefix(1).map { $0 }, facts: [detail.project])))
            .sheet(isPresented: $showingDetails) {
                SessionDetailsSheet(
                    sessionId: sessionId,
                    detail: detail,
                    running: live?.busy == true || detail.running == true,
                    controls: canControl(detail),
                    download: { path, name in Task { await download(path, name: name) } },
                    changed: { await load(silent: true) }
                )
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if case .loaded(let detail) = state {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { showingDetails = true } label: { Label("Details", systemImage: "info.circle") }
                }
                ToolbarItem(placement: .topBarTrailing) { actionsMenu(detail) }
            }
        }
        .alert("Goal", isPresented: $editingGoal) {
            TextField("Goal", text: $goal)
            Button("Save") { Task { await save("goal", goal) } }
            Button("Cancel", role: .cancel) {}
        }
        .confirmationDialog("Stop the run on this session?", isPresented: $confirmingCancel, titleVisibility: .visible) {
            Button("Stop run", role: .destructive) { Task { await act("cancel") } }
            Button("Keep running", role: .cancel) {}
        }
        .confirmationDialog("Reset and abandon this session?", isPresented: $confirmingAbandon, titleVisibility: .visible) {
            Button("Abandon", role: .destructive) { Task { await act("reset") } }
        }
        .confirmationDialog("Ship without passing checks?", isPresented: $confirmingShipAnyway, titleVisibility: .visible) {
            Button("Ship anyway", role: .destructive) { Task { await ship(anyway: true) } }
        } message: {
            Text("This goes straight to the main branch.")
        }
        .quickLookPreview($opened)
        .task { await load(); await refreshLive() }
        .autoRefresh(every: 2) { await refreshLive() }
    }

    private func header(_ detail: SessionDetail) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(SessionTitle.display(detail.goal, fallback: detail.caseKey ?? "Session")).font(.title3.weight(.semibold))
            Text(FactLine.text(states: detail.states, facts: [detail.ownerName, detail.autoPending == true ? "Auto" : (detail.model ?? detail.agent)]))
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder
    private func queue(_ detail: SessionDetail) -> some View {
        if let queue = detail.queue, !queue.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text("Up next").font(.subheadline.weight(.semibold))
                ForEach(queue) { item in
                    HStack {
                        Text([QueuePosition.label(item.position), item.authorName ?? item.authorId, item.intent ?? item.mode].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                        Spacer()
                        if QueuePick.canRemove(authorId: item.authorId, actorId: model.who?.actorId, canControl: canControl(detail)) {
                            Button("Remove") { Task { await dequeue(item.taskId) } }
                                .font(.subheadline)
                                .accessibilityLabel("Remove queued item \(QueuePosition.label(item.position) ?? "")")
                        }
                    }
                }
            }
            .padding(14)
            .background(Theme.card, in: .rect(cornerRadius: 18))
        }
    }

    @ViewBuilder
    private func shipBlockedCard(_ detail: SessionDetail, reason: String) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Label("Not shipped", systemImage: "exclamationmark.triangle").font(.subheadline.weight(.semibold))
            Text(reason)
            Text("The work is still in this session. Send a message to have it fixed, and it ships after that.")
                .font(.footnote)
                .foregroundStyle(.secondary)
            if let project = detail.project, model.gates?.canStartFixMode(project) == true {
                HStack {
                    Button("Check again and ship") { Task { await ship(anyway: false) } }
                        .buttonStyle(.borderedProminent)
                    Button("Ship anyway…", role: .destructive) { confirmingShipAnyway = true }
                        .buttonStyle(.bordered)
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.card, in: .rect(cornerRadius: 18))
    }

    @ViewBuilder
    private func questions(_ detail: SessionDetail) -> some View {
        ForEach(detail.openQuestions ?? []) { question in
            QuestionRow(sessionId: sessionId, project: detail.project ?? "", question: question, closed: detail.isClosedCase) {
                Task { await load(silent: true) }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.card, in: .rect(cornerRadius: 18))
        }
    }

    @ViewBuilder
    private func bottom(_ detail: SessionDetail) -> some View {
        if let project = detail.project {
            VStack(spacing: 0) {
                if canFixAndShip(detail, project: project), live?.busy != true {
                    Button { Task { await continueRun(intent: "fix") } } label: { Label("Fix & ship", systemImage: "shippingbox") }
                        .buttonStyle(.glassProminent)
                        .buttonBorderShape(.capsule)
                        .disabled(sending)
                        .accessibilityLabel("Fix and ship")
                }
                if detail.isStored, SessionContinue.visible(canContinue: model.gates?.canContinue(project) == true, closed: detail.isClosedCase) {
                    let busy = live?.busy == true
                    Composer(
                        placeholder: busy ? "Queue a follow-up…" : "Follow up…",
                        text: $followUp, files: $followAttachments, sending: sending,
                        stop: busy && canControl(detail) ? { confirmingCancel = true } : nil
                    ) {
                        Task { await continueRun(intent: nil) }
                    }
                }
            }
            .frame(maxWidth: 752)
            .frame(maxWidth: .infinity)
        }
    }

    private var project: String {
        if case .loaded(let detail) = state { return detail.project ?? "" }
        return ""
    }

    private func actionsMenu(_ detail: SessionDetail) -> some View {
        Menu {
            Section {
                if model.focusedSessionId == sessionId {
                    Button("Stop following", systemImage: "scope") { Task { await model.unfocus() } }
                } else {
                    Button("Follow on Lock Screen", systemImage: "scope") { Task { await model.focusSession(sessionId) } }
                }
                if model.gates?.canWatch() == true, detail.isStored {
                    if detail.watching != true {
                        Button("Notify me", systemImage: "bell") { Task { await act("watch") } }
                    }
                    if detail.watching != false {
                        Button("Stop notifying me", systemImage: "bell.slash") { Task { await act("unwatch") } }
                    }
                }
                if let discord = detail.discordUrl, let link = URL(string: discord) {
                    Link(destination: link) { Label("Open in Discord", systemImage: "bubble.left") }
                }
            }
            if let project = detail.project, model.gates?.canControl(project) == true, detail.isStored {
                Section {
                    if SessionClaim.visible(label: detail.label) {
                        Button("Claim", systemImage: "hand.raised") { Task { await act("claim") } }
                    }
                    if ClosedCaseGate.showLabelGoal(canControl: true, closed: detail.isClosedCase) {
                        Picker(selection: Binding(get: { detail.label ?? "" }, set: { next in Task { await save("label", next) } })) {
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
            if SessionStop.visible(canControl: canControl(detail), stored: detail.isStored) {
                Section {
                    Button("Stop run", systemImage: "stop.circle", role: .destructive) { confirmingCancel = true }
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
        let verifying = if case .loaded(let detail) = state { detail.verifying == true } else { false }
        if changed || ticks % 5 == 0 || verifying { await load(silent: true) }
    }

    private func ship(anyway: Bool) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, "ship"), body: ["anyway": anyway]) as JSONValue
            error = nil
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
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
        guard model.gates?.canStartFixMode(project) == true, detail.isStored, !detail.isClosedCase else { return false }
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
        if name == "claim", case .loaded(let detail) = state, !detail.isStored || !SessionClaim.visible(label: detail.label) {
            return
        }
        if (name == "watch" || name == "unwatch"), case .loaded(let detail) = state, !detail.isStored {
            return
        }
        if (name == "cancel" || name == "reset"), case .loaded(let detail) = state, !detail.isStored {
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

    private func save(_ field: String, _ value: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, field), body: [field: value]) as OKResponse
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
        await load(silent: true)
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
    let open: (Route) -> Void

    var body: some View {
        switch BoundIssueOpen.target(project: project, issue: issue) {
        case .issue(let number, let owner, let repo):
            Button(issue.label) { open(.issue(project ?? "", number, owner, repo)) }
        case .linear(let id):
            Button(issue.label) { open(.linearIssue(project ?? "", id)) }
        case .clickup(let id):
            Button(issue.label) { open(.clickupTask(project ?? "", id)) }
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
    let download: (String, String) -> Void

    var body: some View {
        ForEach(turns) { turn in
            VStack(alignment: .leading, spacing: 10) {
                if let prompt = turn.prompt, !prompt.isEmpty {
                    VStack(alignment: .trailing, spacing: 4) {
                        ChatBubble(text: prompt)
                        Text(FactLine.text(facts: [turn.user, turn.at.map { DisplayDate.text($0) }]))
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                ForEach(turn.files ?? []) { file in
                    if let n = turn.n {
                        FileButton(file: file) { download(UserAPI.path("sessions", sessionId, "turns", String(n), "files", file.name), file.name) }
                    }
                }
                if let response = turn.response, !response.isEmpty { MarkdownText(response) }
                if let error = turn.error, !error.isEmpty {
                    Label(error, systemImage: "exclamationmark.triangle").font(.subheadline).foregroundStyle(.red)
                }
                ForEach(turn.artifacts ?? []) { file in
                    FileButton(file: file) { download(UserAPI.path("sessions", sessionId, "artifacts", file.name), file.name) }
                }
                let line = FactLine.text(
                    states: [["ok", "done"].contains(turn.status ?? "") ? nil : turn.status],
                    facts: [(turn.exitCode ?? 0) != 0 ? "exit \(turn.exitCode ?? 0)" : nil, turn.elapsed.map { "took \($0)" }]
                )
                if !line.characters.isEmpty { Text(line).font(.caption).foregroundStyle(.secondary) }
            }
        }
    }
}

struct FileButton: View {
    let file: SessionFile
    let open: () -> Void

    var body: some View {
        Button(action: open) {
            Label {
                VStack(alignment: .leading, spacing: 1) {
                    Text(file.name).font(.subheadline).lineLimit(1).truncationMode(.middle)
                    if let size = file.size {
                        Text(Int64(size), format: .byteCount(style: .file)).font(.caption).foregroundStyle(.secondary)
                    }
                }
            } icon: {
                Image(systemName: "doc")
            }
        }
        .buttonStyle(.bordered)
        .buttonBorderShape(.roundedRectangle(radius: 12))
        .accessibilityLabel("Open \(file.name)")
    }
}

/// The records this session works on, always in reach above the conversation.
struct SessionRecords: View {
    let sessionId: String
    let detail: SessionDetail

    var body: some View {
        if hasRecords {
            ScrollView(.horizontal) {
                HStack(spacing: 8) {
                    if WorktreeDiff.enabled(hasWorktree: detail.hasWorktree) {
                        chip("Changes", "plus.forwardslash.minus", .sessionDiff(sessionId))
                    }
                    if let key = detail.caseKey, !key.isEmpty { chip(key, "lifepreserver", .caseKey(key)) }
                    ForEach(detail.prs ?? []) { pr in
                        if let route = pr.route {
                            chip("#\(pr.number ?? 0) \(pr.failing == true ? "CI failing" : pr.isDraft == true ? "draft" : (pr.state ?? "").lowercased())",
                                 "arrow.triangle.pull", route, tone: pr.failing == true ? "failing" : "")
                        }
                    }
                }
                .buttonStyle(.glass)
                .buttonBorderShape(.capsule)
                .controlSize(.small)
                .padding(.horizontal)
                .padding(.vertical, 6)
            }
            .scrollIndicators(.hidden)
        }
    }

    private var hasRecords: Bool {
        WorktreeDiff.enabled(hasWorktree: detail.hasWorktree) || detail.caseKey?.isEmpty == false || (detail.prs ?? []).contains { $0.route != nil }
    }

    private func chip(_ title: String, _ icon: String, _ route: Route, tone: String = "") -> some View {
        NavigationLink(value: route) {
            Label(title, systemImage: icon)
                .font(.subheadline.weight(.medium))
                .foregroundStyle(tone.isEmpty ? Color.primary : StatusStyle.ink(tone))
        }
    }
}

struct LastRunCard: View {
    let completion: SessionCompletion

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Text("Last run").font(.subheadline.weight(.semibold))
                if let files = completion.fileCount, files > 0 {
                    Text("\(files) file\(files == 1 ? "" : "s")").foregroundStyle(.secondary)
                }
                if let added = completion.insertions, added > 0 { Text("+\(added)").foregroundStyle(StatusStyle.ink("done")) }
                if let removed = completion.deletions, removed > 0 { Text("−\(removed)").foregroundStyle(StatusStyle.ink("failed")) }
                Spacer(minLength: 0)
            }
            .font(.subheadline.monospacedDigit())
            let line = FactLine.text(states: [completion.status, completion.uncommitted == true ? "uncommitted" : nil])
            if !line.characters.isEmpty { Text(line).font(.footnote) }
            if let risky = completion.risky, !risky.isEmpty {
                Text("Risky paths: \(risky.joined(separator: ", "))").font(.caption.monospaced()).foregroundStyle(.secondary)
            }
            if let files = completion.projectFiles, !files.isEmpty {
                Text("Project files: \(files.joined(separator: ", "))").font(.caption.monospaced()).foregroundStyle(.secondary)
                if completion.projectFilesShared == true {
                    Text("Another session was running too, so some of these changes may be its own.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .padding(14)
        .background(Theme.card, in: .rect(cornerRadius: 18))
    }
}

/// What a person looks up now and then: files, issues, the last check, spend.
struct SessionDetailsSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let sessionId: String
    let detail: SessionDetail
    var running = false
    var controls = false
    let download: (String, String) -> Void
    var changed: () async -> Void = {}
    @State private var current: SessionDetail?
    @State private var error: String?
    @State private var runningChecks = false

    private var shown: SessionDetail { current ?? detail }

    var body: some View {
        NavigationStack {
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                if !shown.listedFiles.isEmpty {
                    Section("Files") {
                        ForEach(shown.listedFiles) { item in
                            Button {
                                // The preview belongs to the page below, so this goes first.
                                dismiss()
                                download(item.downloadPath(sessionId: sessionId), item.file.name)
                            } label: {
                                Label(item.label, systemImage: "doc")
                            }
                            .accessibilityLabel("Open \(item.label)")
                        }
                    }
                }
                if let issues = shown.issues, !issues.isEmpty {
                    Section("Issues") {
                        ForEach(issues) { issue in
                            BoundIssueRow(project: shown.project, issue: issue) { route in
                                dismiss()
                                model.pendingRoute = route
                            }
                        }
                    }
                }
                if let overlaps = shown.overlaps, !overlaps.isEmpty {
                    Section {
                        ForEach(overlaps) { overlap in
                            Button {
                                dismiss()
                                model.pendingRoute = .session(overlap.sessionId)
                            } label: {
                                RecordRow(
                                    title: SessionTitle.display(overlap.goal, fallback: overlap.sessionId),
                                    detail: overlap.filesLine,
                                    states: [overlap.stateLabel, overlap.running == true ? "running" : nil],
                                    facts: [
                                        overlap.pr.flatMap { pr in
                                            guard let repo = pr.repo, let number = pr.number else { return nil }
                                            return "\(repo)#\(number)"
                                        },
                                        overlap.ownerName ?? overlap.ownerId
                                    ]
                                )
                            }
                        }
                    } header: {
                        Text("Same files in other sessions")
                    } footer: {
                        Text("Checked every minute. The one that merges first is not affected.")
                    }
                }
                if let completion = shown.completion, completion.status != nil || (completion.fileCount ?? 0) > 0 || !(completion.projectFiles ?? []).isEmpty {
                    Section("Last run") {
                        if let status = completion.status, !status.isEmpty { LabeledContent("Result", value: StatusStyle.label(status)) }
                        if let files = completion.fileCount, files > 0 {
                            LabeledContent("Changes", value: "\(files) file\(files == 1 ? "" : "s") +\(completion.insertions ?? 0) −\(completion.deletions ?? 0)")
                        }
                        if completion.uncommitted == true { LabeledContent("Worktree", value: "Uncommitted changes") }
                        if let risky = completion.risky, !risky.isEmpty {
                            LabeledContent("Risky paths", value: risky.joined(separator: ", "))
                        }
                        if let files = completion.projectFiles, !files.isEmpty {
                            LabeledContent("Project files", value: files.joined(separator: ", "))
                            if completion.projectFilesShared == true {
                                Text("Another session was running too, so some of these changes may be its own.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if shown.canVerify == true || shown.lastVerify != nil || shown.verifying == true {
                    Section {
                        if shown.verifying == true {
                            if let project = shown.project, let runId = shown.verifyRunId, !runId.isEmpty {
                                Button {
                                    dismiss()
                                    model.pendingRoute = .checkRun(project, runId)
                                } label: {
                                    RecordRow(title: "Running now", states: ["running"])
                                }
                            } else {
                                RecordRow(title: "Running now", states: ["running"])
                            }
                        } else if let verify = shown.lastVerify {
                            if let project = shown.project, let runId = verify.runId, !runId.isEmpty {
                                Button {
                                    dismiss()
                                    model.pendingRoute = .checkRun(project, runId)
                                } label: {
                                    RecordRow(
                                        title: verify.summary ?? verify.name ?? "Checks",
                                        states: [verify.ok.map { $0 ? "passed" : "failed" }],
                                        facts: [verify.ok == false ? verify.exitCode.map { "exit \($0)" } : nil, verify.at.map { DisplayDate.text($0) }]
                                    )
                                }
                            } else {
                                RecordRow(
                                    title: verify.summary ?? verify.name ?? "Check",
                                    states: [verify.ok.map { $0 ? "passed" : "failed" }],
                                    facts: [verify.ok == false ? verify.exitCode.map { "exit \($0)" } : nil, verify.at.map { DisplayDate.text($0) }]
                                )
                            }
                            if let tail = verify.logTail, !tail.isEmpty, verify.ok != true {
                                Text(tail).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                            }
                        } else {
                            Text("Runs the project’s checks on the files that this session has now, also those that are not committed.")
                                .foregroundStyle(.secondary)
                        }
                        if canRunChecks {
                            Button("Run checks") { Task { await runChecks() } }
                                .disabled(running || runningChecks || shown.verifying == true)
                        }
                    } header: {
                        Text("Checks")
                    }
                }
                Section("About") {
                    if let owner = shown.ownerName, !owner.isEmpty { LabeledContent("Owner", value: owner) }
                    if let owners = shown.coOwnerIds, !owners.isEmpty { LabeledContent("Co-owners", value: "\(owners.count)") }
                    if let label = shown.label, !label.isEmpty {
                        LabeledContent("Label", value: StatusStyle.label(label) + (shown.labelManual == true ? ", set by hand" : ""))
                    }
                    if let mode = shown.mode, !mode.isEmpty { LabeledContent("Mode", value: StatusStyle.label(mode)) }
                    if let agent = shown.agent, !agent.isEmpty { LabeledContent("Agent", value: agent) }
                    LabeledContent("Model", value: shown.autoPending == true ? "Auto" : (shown.model ?? shown.agent ?? "—"))
                    if let schedule = shown.schedule, let project = shown.project, !project.isEmpty {
                        Button {
                            dismiss()
                            model.pendingRoute = .schedule(project, schedule.id)
                        } label: {
                            LabeledContent("Schedule", value: schedule.name)
                        }
                    }
                    if let reason = shown.autoReason, !reason.isEmpty { LabeledContent("Auto", value: reason) }
                    if let started = shown.startedAt, !started.isEmpty { LabeledContent("Started", value: DisplayDate.text(started)) }
                    if let origin = shown.origin, !origin.isEmpty { LabeledContent("Started from", value: StatusStyle.label(origin)) }
                    if shown.worktreeCleaned == true || shown.hasWorktree == false { LabeledContent("Worktree", value: "Removed") }
                    if let spend = shown.spend, !spend.strip.isEmpty {
                        LabeledContent("Spend", value: spend.strip).accessibilityLabel("Session spend \(spend.strip)")
                    }
                    LabeledContent("ID") { Text(sessionId).font(.footnote.monospaced()).textSelection(.enabled) }
                }
            }
            .navigationTitle("Details")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
        .presentationDetents([.medium, .large])
        // The screen behind keeps loading. What it has is newer than our own copy.
        .onChange(of: detail) { current = nil }
        .autoRefresh(every: 4) {
            if shown.verifying == true { await reload() }
        }
    }

    private var canRunChecks: Bool {
        guard shown.canVerify == true, let project = shown.project else { return false }
        return model.gates?.canRunSessionChecks(project, controls: controls) == true
    }

    private func runChecks() async {
        runningChecks = true
        defer { runningChecks = false }
        do {
            _ = try await model.post(UserAPI.path("sessions", sessionId, "verify")) as JSONValue
            error = nil
            await reload()
            await changed()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func reload() async {
        if let next: SessionDetail = try? await model.get(UserAPI.path("sessions", sessionId)) {
            current = next
        }
    }
}

extension SessionDetail {
    /// The states worth showing, the most urgent first.
    var states: [String?] {
        [running == true ? "running" : nil, (queueLen ?? 0) > 0 ? "\(queueLen ?? 0) queued" : nil, label, phase ?? casePhase]
            .filter { $0?.isEmpty == false }
    }
}

extension TrackedPR {
    var route: Route? {
        if let owner, let repo, let number, !owner.isEmpty, !repo.isEmpty { return .pr(owner, repo, number) }
        guard let url = url.flatMap(URL.init(string:)) else { return nil }
        let parts = url.path.split(separator: "/").map(String.init)
        guard parts.count >= 4, parts[2] == "pull", let number = Int(parts[3]) else { return nil }
        return .pr(parts[0], parts[1], number)
    }
}
