import SwiftUI

struct ProjectAgentChat: Decodable {
    var project: String?
    var started: Bool?
    var off: String?
    var busy: Bool?
    var elapsed: String?
    var activity: String?
    var prompt: String?
    var liveText: String?
    var older: Int?
    var turns: [ProjectAgentTurn]?
    var tasks: [ProjectAgentTask]?
    var queue: [ProjectAgentQueueItem]?
}

struct ProjectAgentTurn: Decodable, Identifiable, Hashable {
    var n: Int?
    var at: String?
    var prompt: String?
    var response: String?
    var status: String?
    var error: String?
    var runKind: String?
    var id: String { "\(n ?? 0)-\(at ?? "")-\(runKind ?? "")" }
}

struct ProjectAgentTask: Decodable, Identifiable, Hashable {
    var sessionId: String
    var project: String?
    var goal: String?
    var label: String?
    var caseKey: String?
    var id: String { sessionId }
}

struct ProjectAgentQueueItem: Decodable, Identifiable, Hashable {
    var taskId: String
    var intent: String?
    var position: Int?
    var id: String { taskId }
}

struct ProjectAgentView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ProjectAgentChat> = .idle
    @State private var draft = ""
    @State private var error: String?
    @State private var busySend = false
    @State private var showAll = false

    var body: some View {
        Group {
            if model.gates?.canProjectAgent() != true {
                ContentUnavailableView("Agent unavailable", systemImage: "lock")
            } else {
                chatBody
            }
        }
        .navigationTitle("Agent")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if model.gates?.canProjectAgent() == true, case .loaded(let chat) = state, chat.started == true {
                    ConfirmButton(
                        title: "New conversation",
                        message: "The agent forgets this conversation. The messages stay on this page, and running sessions keep going.",
                        role: nil
                    ) {
                        Task { await startNew() }
                    }
                }
            }
        }
        .task {
            if model.gates?.canProjectAgent() == true {
                await load()
            }
        }
        .refreshable {
            if model.gates?.canProjectAgent() == true {
                await load()
            }
        }
        .task(id: busyKey) {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(2))
                if model.gates?.canProjectAgent() == true,
                   case .loaded(let chat) = state, chat.busy == true || !(chat.queue ?? []).isEmpty {
                    await load(silent: true)
                }
            }
        }
    }

    private var chatBody: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { chat in
            VStack(spacing: 0) {
                List {
                    if let off = chat.off, !off.isEmpty {
                        Text(off).foregroundStyle(.secondary)
                    }
                    if chat.busy == true {
                        Section("Working") {
                            if let elapsed = chat.elapsed { Text(elapsed).font(.caption) }
                            if let activity = chat.activity { Text(activity).font(.caption).foregroundStyle(.secondary) }
                            if let prompt = chat.prompt { Text(prompt) }
                            if let live = chat.liveText, !live.isEmpty { MarkdownText(live) }
                            Button("Stop") { Task { await cancel() } }
                        }
                    }
                    if let queue = chat.queue, !queue.isEmpty {
                        Section("Up next") {
                            ForEach(queue) { item in
                                HStack {
                                    Text(item.intent ?? item.taskId)
                                    Spacer()
                                    Button("Remove") { Task { await remove(item.taskId) } }
                                }
                            }
                        }
                    }
                    if let turns = chat.turns, !turns.isEmpty {
                        Section("Chat") {
                            if let older = chat.older, older > 0 {
                                Button("Show \(older) older") {
                                    showAll = true
                                    Task { await load() }
                                }
                            }
                            ForEach(turns) { turn in
                                turnRow(turn)
                            }
                        }
                    } else if chat.busy != true {
                        Section {
                            Text("Tell it what you want done. For example: Fix issue #42.")
                                .foregroundStyle(.secondary)
                        }
                    }
                    if let tasks = chat.tasks, !tasks.isEmpty {
                        Section("Sessions") {
                            ForEach(tasks) { task in
                                NavigationLink(value: Route.session(task.sessionId)) {
                                    VStack(alignment: .leading) {
                                        Text(task.goal ?? task.sessionId)
                                        if let label = task.label { Text(label).font(.caption).foregroundStyle(.secondary) }
                                    }
                                }
                            }
                        }
                    }
                    if let error { Text(error).foregroundStyle(.red) }
                    Color.clear
                        .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                        .accessibilityHidden(true)
                }
                if chat.off == nil || chat.off?.isEmpty == true {
                    composer
                }
            }
        }
    }

    private var busyKey: String {
        if case .loaded(let chat) = state {
            return "\(chat.busy == true)-\(chat.queue?.count ?? 0)"
        }
        return "idle"
    }

    private var composer: some View {
        HStack(alignment: .bottom) {
            TextField("Message the agent…", text: $draft, axis: .vertical)
                .lineLimit(1...6)
            Button("Send") { Task { await send() } }
                .disabled(busySend || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                .accessibilityLabel("Send message")
        }
        .padding()
        .background(Theme.card)
    }

    @ViewBuilder
    private func turnRow(_ turn: ProjectAgentTurn) -> some View {
        if turn.runKind == "notice" {
            MarkdownText(turn.response ?? "")
                .font(.caption)
                .foregroundStyle(.secondary)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                if turn.runKind != "report", let prompt = turn.prompt, !prompt.isEmpty {
                    Text("You").font(.caption).foregroundStyle(.secondary)
                    MarkdownText(prompt)
                }
                if let response = turn.response, !response.isEmpty {
                    Text("Agent").font(.caption).foregroundStyle(.secondary)
                    MarkdownText(response)
                } else if let err = turn.error, !err.isEmpty {
                    Text(err).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
    }

    private func load(silent: Bool = false) async {
        if !silent { state = .loading }
        do {
            let chat: ProjectAgentChat = try await model.get(UserAPI.path("projects", project, "agent"), query: ProjectAgentQuery.all(showAll))
            state = .loaded(chat)
        } catch {
            if !silent {
                state = .failed(error.localizedDescription)
            }
        }
    }

    private func send() async {
        let prompt = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !prompt.isEmpty else { return }
        busySend = true
        defer { busySend = false }
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent"), body: ["prompt": prompt]) as OKResponse
            draft = ""
            error = nil
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func cancel() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent", "cancel")) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func startNew() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent", "new")) as OKResponse
            showAll = false
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func remove(_ taskId: String) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent", "queue", "remove"), body: ["taskId": taskId]) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
