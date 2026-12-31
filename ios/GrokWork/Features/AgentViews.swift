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
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if case .loaded(let chat) = state, let tasks = chat.tasks, !tasks.isEmpty {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        ForEach(tasks) { task in
                            Button {
                                model.pendingLink = .session(task.sessionId)
                            } label: {
                                Text(SessionTitle.display(task.goal, fallback: task.sessionId))
                                if let label = task.label, !label.isEmpty { Text(StatusStyle.label(label)) }
                            }
                        }
                    } label: {
                        Label("Sessions it started", systemImage: "bubble.left.and.bubble.right")
                    }
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                if model.gates?.canProjectAgent() == true, case .loaded(let chat) = state, chat.started == true {
                    ConfirmButton(
                        title: "New conversation",
                        message: "The agent forgets this conversation. The messages stay on this page, and running sessions keep going.",
                        role: nil,
                        icon: "square.and.pencil"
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
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let turns = chat.turns, !turns.isEmpty {
                        if let older = chat.older, older > 0 {
                            Button("Show \(older) older") {
                                showAll = true
                                Task { await load(silent: true) }
                            }
                            .buttonStyle(.bordered)
                            .buttonBorderShape(.capsule)
                            .controlSize(.small)
                            .frame(maxWidth: .infinity)
                        }
                        ForEach(turns) { turnRow($0) }
                    } else if chat.busy != true, chat.off?.isEmpty != false {
                        agentEmpty
                            .padding(.top, 80)
                    }
                    if chat.busy == true {
                        if let prompt = chat.prompt, !prompt.isEmpty { ChatBubble(text: prompt) }
                        if let live = chat.liveText, !live.isEmpty { MarkdownText(live) }
                        HStack(spacing: 8) {
                            ProgressView()
                            Text([chat.activity ?? "Working", chat.elapsed ?? ""].filter { !$0.isEmpty }.joined(separator: " · "))
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                            Spacer()
                            Button("Stop", systemImage: "stop.fill") { Task { await cancel() } }
                                .buttonStyle(.bordered)
                                .buttonBorderShape(.capsule)
                                .controlSize(.small)
                        }
                    }
                    ForEach(chat.queue ?? []) { item in
                        HStack {
                            Label(item.intent ?? item.taskId, systemImage: "clock").lineLimit(2)
                            Spacer()
                            Button { Task { await remove(item.taskId) } } label: { Image(systemName: "xmark.circle.fill") }
                                .accessibilityLabel("Remove queued message")
                        }
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                    }
                    if let off = chat.off, !off.isEmpty {
                        Label(off, systemImage: "moon.zzz").font(.footnote).foregroundStyle(.secondary)
                    }
                    if let error { Label(error, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.red) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding()
            }
            .followsNewest()
            .scrollDismissesKeyboard(.interactively)
            .safeAreaBar(edge: .bottom, spacing: 0) {
                if chat.off?.isEmpty != false {
                    Composer(placeholder: "Message the agent…", text: $draft, sending: busySend) { Task { await send() } }
                }
            }
        }
        .clearsFloatingTabBar()
    }

    /// Someone who cannot change code comes here to ask. Matches the web chat.
    @ViewBuilder
    private var agentEmpty: some View {
        if model.gates?.canShip(project) != true {
            ContentUnavailableView {
                Label("Ask how it works", systemImage: "sparkles")
            } description: {
                Text("It reads the code of \(project) and answers in plain words. It changes nothing in the code. Only you see this chat.")
            } actions: {
                VStack(spacing: 8) {
                    ForEach(askExamples, id: \.self) { question in
                        Button(question) { Task { await send(question) } }
                            .buttonStyle(.bordered)
                            .buttonBorderShape(.capsule)
                    }
                }
            }
        } else {
            ContentUnavailableView("Ask it to do something", systemImage: "sparkles", description: Text("It starts sessions, checks on them, files cases, and tells you what is going on in \(project). Only you see this chat."))
        }
    }

    private var askExamples: [String] {
        ["What does \(project) do?", "What changed in the last week?", "Who can do what in this product?"]
    }

    private var busyKey: String {
        if case .loaded(let chat) = state {
            return "\(chat.busy == true)-\(chat.queue?.count ?? 0)"
        }
        return "idle"
    }

    @ViewBuilder
    private func turnRow(_ turn: ProjectAgentTurn) -> some View {
        if turn.runKind == "notice" {
            MarkdownText(turn.response ?? "")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity)
        } else {
            if turn.runKind != "report", let prompt = turn.prompt, !prompt.isEmpty {
                ChatBubble(text: prompt)
            }
            if let response = turn.response, !response.isEmpty {
                MarkdownText(response)
            } else if let err = turn.error, !err.isEmpty {
                Label(err, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.secondary)
            }
        }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let chat: ProjectAgentChat = try await model.get(UserAPI.path("projects", project, "agent"), query: ProjectAgentQuery.all(showAll))
            state = .loaded(chat)
        } catch {
            if !silent {
                state = .failed(error.localizedDescription)
            }
        }
    }

    private func send(_ text: String? = nil) async {
        let prompt = (text ?? draft).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !prompt.isEmpty else { return }
        busySend = true
        defer { busySend = false }
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent"), body: ["prompt": prompt]) as OKResponse
            if text == nil { draft = "" }
            error = nil
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func cancel() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent", "cancel")) as OKResponse
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func startNew() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent", "new")) as OKResponse
            showAll = false
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func remove(_ taskId: String) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "agent", "queue", "remove"), body: ["taskId": taskId]) as OKResponse
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

/// The person's own message, on the right as in Messages.
struct ChatBubble: View {
    let text: String

    var body: some View {
        content
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(Theme.fill, in: .rect(cornerRadius: 20))
            .frame(maxWidth: .infinity, alignment: .trailing)
            .padding(.leading, 48)
    }

    /// Plain text keeps the bubble as narrow as the text.
    @ViewBuilder
    private var content: some View {
        if case let blocks = Markdown.blocks(in: text), blocks.count == 1, case .paragraph(let line) = blocks[0] {
            Text(Markdown.inline(line)).textSelection(.enabled)
        } else {
            MarkdownText(text)
        }
    }
}
