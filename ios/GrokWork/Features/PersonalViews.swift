import SwiftUI

/// One project's part of Home.
struct TodayView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<TodayBoard> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { board in
            List {
                WaitingSection(board: board, showsProject: false)
                ReadySection(board: board, project: project)
                ConflictsSection(board: board, project: project)
                Section {
                    ForEach(board.sessions ?? []) { SessionLink(row: $0, showsProject: false) }
                } header: {
                    Text("Your sessions")
                } footer: {
                    if let shown = board.sessionShown, let matched = board.sessionMatched, shown < matched {
                        Text("Showing \(shown) of \(matched)")
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Waiting on you")
        .navigationSubtitle(project)
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let board: TodayBoard = try await model.get(UserAPI.path("today"), query: ["project": project])
            state = .loaded(board)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct InboxView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<InboxList> = .idle
    @State private var unreadOnly = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            let items = unreadOnly ? list.items.filter { $0.unread == true } : list.items
            List(items) { item in
                Button {
                    Task { await open(item) }
                } label: {
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        Circle()
                            .fill(item.unread == true ? Color.accentColor : .clear)
                            .frame(width: 9, height: 9)
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(alignment: .firstTextBaseline) {
                                Text(item.subject ?? item.kind)
                                    .font(item.unread == true ? .body.weight(.semibold) : .body)
                                    .lineLimit(2)
                                Spacer(minLength: 8)
                                if let at = item.at, !at.isEmpty {
                                    Text(DisplayDate.text(at)).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            if let body = item.body, !body.isEmpty {
                                Text(body).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                            }
                            Text([item.displayKind, item.project ?? ""].filter { !$0.isEmpty }.joined(separator: " · "))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
                .tint(.primary)
                .accessibilityValue(item.unread == true ? "Unread" : "Read")
                .swipeActions(edge: .leading) {
                    if item.unread == true {
                        Button("Read", systemImage: "envelope.open") { Task { await markRead(item) } }.tint(.accentColor)
                    }
                }
            }
            .listStyle(.plain)
            .overlay {
                if items.isEmpty {
                    ContentUnavailableView(unreadOnly ? "All read" : "No notifications", systemImage: "tray")
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Inbox")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: unreadOnly) { Toggle("Unread only", isOn: $unreadOnly) }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button { Task { await markAll() } } label: { Label("Mark all read", systemImage: "envelope.open") }
                    .disabled(model.inboxUnread == 0)
            }
        }
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let list: InboxList = try await model.get(UserAPI.path("inbox"))
            state = .loaded(list)
            await model.refreshInboxBadge()
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func markAll() async {
        _ = try? await model.post(UserAPI.path("inbox", "read"), body: ["all": true]) as OKResponse
        await load()
    }

    private func markRead(_ item: InboxItem) async {
        _ = try? await model.post(UserAPI.path("inbox", "read"), body: ["seq": item.seq]) as OKResponse
        await load(silent: true)
    }

    private func open(_ item: InboxItem) async {
        if item.unread == true { Task { await markRead(item) } }
        if let url = item.url, !url.isEmpty {
            model.pendingLink = DeepLink.parse(url)
        } else {
            model.pendingLink = DeepLink.parseNotification([
                "kind": item.kind,
                "unitId": item.unitId ?? "",
                "project": item.project ?? "",
                "url": item.url ?? "",
            ])
        }
    }
}

struct SearchView: View {
    @Environment(AppModel.self) private var model
    @State private var query = ""
    @State private var project = ""
    @State private var state: LoadState<SearchResponse> = .idle

    var body: some View {
        List {
            switch state {
            case .idle, .loading, .failed:
                EmptyView()
            case .loaded(let result):
                if let redirect = result.redirect, let key = redirect.caseKey, !key.isEmpty {
                    NavigationLink("Open \(key)", value: Route.caseKey(key))
                } else if let redirect = result.redirect, let id = redirect.sessionId {
                    NavigationLink("Open \(id)", value: Route.session(id))
                }
                if result.shown != nil || result.total != nil {
                    Text("\(result.shown ?? 0) of \(result.total ?? 0)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                if !result.boundsNote.isEmpty {
                    Text(result.boundsNote)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                ForEach((result.groups ?? []).filter { !($0.hits ?? []).isEmpty }) { group in
                    Section {
                        ForEach(group.hits ?? []) { hit in
                            Button {
                                open(hit)
                            } label: {
                                RecordRow(title: hit.displayTitle, states: [hit.badge], facts: [hit.mono, hit.project, hit.detail])
                            }
                            .tint(.primary)
                        }
                    } header: {
                        HStack {
                            Text(group.label ?? group.kind ?? "Results")
                            if let total = group.total { Text("\(total)") }
                        }
                    } footer: {
                        if group.capped == true {
                            Text("Showing \(group.hits?.count ?? 0) of \(group.total ?? 0)")
                        }
                    }
                }
            }
        }
        .overlay {
            switch state {
            case .idle:
                ContentUnavailableView("Search everything", systemImage: "magnifyingglass", description: Text("Cases, sessions, pull requests, and issues. A case key such as WEBAPP-14 opens that case."))
            case .loading:
                ProgressView()
            case .failed(let message):
                ContentUnavailableView {
                    Label("Could not search", systemImage: "exclamationmark.triangle")
                } description: {
                    Text(message)
                } actions: {
                    Button("Try Again") { Task { await load() } }.buttonStyle(.bordered)
                }
            case .loaded(let result):
                if result.redirect == nil, (result.groups ?? []).allSatisfy({ ($0.hits ?? []).isEmpty }) {
                    ContentUnavailableView.search(text: query)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Search")
        .navigationSubtitle(project)
        .searchable(text: $query, prompt: "Cases, sessions, PRs, issues")
        .textInputAutocapitalization(.never)
        .autocorrectionDisabled()
        .onSubmit(of: .search) { Task { await load() } }
        .onChange(of: query) { _, text in if text.isEmpty { state = .idle } }
        .onChange(of: project) { _, _ in Task { await load() } }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: !project.isEmpty) {
                    Picker("Project", selection: $project) {
                        Text("All projects").tag("")
                        ForEach(model.who?.projects ?? [], id: \.self) { Text($0).tag($0) }
                    }
                }
            }
        }
    }

    private func load() async {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        if q.isEmpty {
            state = .idle
            return
        }
        state = .loading
        do {
            let result: SearchResponse = try await model.get(UserAPI.path("search"), query: [
                "q": q, "project": project,
            ])
            state = .loaded(result)
            if let key = result.redirect?.caseKey, !key.isEmpty {
                model.pendingLink = .caseKey(key)
            } else if let id = result.redirect?.sessionId {
                model.pendingLink = .session(id)
            }
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func open(_ hit: SearchHit) {
        if let href = hit.href, let url = URL(string: href) {
            let link = DeepLink.parse(url)
            if link != .unknown {
                model.pendingLink = link
                return
            }
            model.pendingLink = DeepLink.parsePath(href)
        }
    }
}

struct ReviewsView: View {
    @Environment(AppModel.self) private var model
    @State private var status = "pending"
    @State private var project = ""
    @State private var state: LoadState<ReviewList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
                List {
                    ForEach(list.rows) { row in
                        if let owner = row.owner, let repo = row.repo, let number = row.number {
                            NavigationLink(value: Route.pr(owner, repo, number)) {
                                RecordRow(
                                    title: "\(owner)/\(repo)#\(number)",
                                    detail: row.note,
                                    states: [row.stale == true ? "head moved" : nil, row.status, row.state],
                                    facts: [row.project, row.requesterName ?? row.requesterId, row.createdAt.map { DisplayDate.text($0) }]
                                )
                            }
                        }
                    }
                }
                .overlay {
                    if list.rows.isEmpty { ContentUnavailableView("No reviews", systemImage: "checkmark.seal") }
                }
            }
        .clearsFloatingTabBar()
        .navigationTitle("Reviews")
        .navigationSubtitle([StatusStyle.label(status), project].filter { !$0.isEmpty }.joined(separator: " · "))
        .refreshable { await load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: status != "pending" || !project.isEmpty) {
                    Picker("Status", selection: $status) {
                        ForEach(["pending", "completed", "cancelled", "obsolete", "all"], id: \.self) {
                            Text(StatusStyle.label($0)).tag($0)
                        }
                    }
                    Picker("Project", selection: $project) {
                        Text("All projects").tag("")
                        ForEach(model.who?.projects ?? [], id: \.self) { Text($0).tag($0) }
                    }
                    .pickerStyle(.menu)
                }
            }
        }
        .task { await load() }
        .autoRefresh(every: 20) { await load(silent: true) }
        .onChange(of: status) { _, _ in Task { await load() } }
        .onChange(of: project) { _, _ in Task { await load() } }
    }

    private var listQuery: [String: String] {
        project.isEmpty ? ["status": status] : ["status": status, "project": project]
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let asked = listQuery
            let list: ReviewList = try await model.get(UserAPI.path("reviews"), query: asked)
            if silent && asked != listQuery { return }
            state = .loaded(list)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct AccountView: View {
    @Environment(AppModel.self) private var model
    @State private var account: AccountPage?
    @State private var settings: AccountSettings?
    @State private var cursorKey = ""
    @State private var page: WebPage?
    @State private var message: String?

    var body: some View {
        List {
            if let who = model.who {
                LabeledContent("Name", value: who.displayName)
                LabeledContent("Actor", value: who.actorId)
                LabeledContent("Role", value: who.role)
            }
            if let login = account?.githubLogin, !login.isEmpty {
                LabeledContent("GitHub", value: login)
            }
            Section("This host") {
                RouteRow("Spend", "chart.bar", .spend(nil))
                RouteRow("Worktrees", "arrow.triangle.branch", .worktrees(nil))
                if model.gates?.isAdmin == true { RouteRow("Config", "gearshape", .config) }
            }
            if let logins = account?.logins, !logins.isEmpty {
                Section("Logins") {
                    ForEach(logins) { login in
                        VStack(alignment: .leading, spacing: 4) {
                            Text(login.label ?? login.provider ?? "")
                            if let subject = login.subject, !subject.isEmpty {
                                Text(subject).font(.caption.monospaced())
                            }
                            if let name = login.name, !name.isEmpty {
                                Text(name).font(.caption)
                            }
                            if let actor = login.actorId, !actor.isEmpty {
                                Text(actor).font(.caption.monospaced())
                            }
                            if login.canonical == true {
                                StatusChip(text: "canonical")
                            }
                            if let linked = login.linkedAt, !linked.isEmpty {
                                Text("linked \(linked)").font(.caption).foregroundStyle(.secondary)
                            }
                            if login.handleUnverified == true {
                                Text("handle unverified").font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            } else if let aliases = account?.aliases, !aliases.isEmpty {
                Section("Linked logins") {
                    ForEach(aliases, id: \.self) { alias in
                        Text(alias)
                    }
                }
            }
            if let settings, settings.available == true {
                Section {
                    Text(settings.status)
                    SecureField(settings.cursorKeySet == true ? "New key" : "Key", text: $cursorKey)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button(settings.cursorKeySet == true ? "Replace key" : "Save key") {
                        Task { await updateKey("cursor-key", body: ["key": cursorKey]) }
                    }
                    .disabled(cursorKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    if settings.cursorKeySet == true {
                        ConfirmButton(title: "Clear key", message: "Clear your Cursor API key? Your Grok Build agents get no more messages from grokwork until you save another.") {
                            Task { await updateKey("cursor-key", "clear") }
                        }
                    }
                    if let message { Text(message).font(.caption) }
                } header: {
                    Text("Cursor API key")
                } footer: {
                    Text(settings.wakeOn == true
                        ? "grokwork uses this key to message your Grok Build agent when a session it follows goes idle."
                        : "Messages to Grok Build agents are turned off on this host, so a key is not used.")
                }
            }
            Section {
                Button { page = model.webURL("/account").map(WebPage.init) } label: { Label("Link or unlink logins", systemImage: "person.badge.key") }
                Button { page = model.webURL("/account/tokens").map(WebPage.init) } label: { Label("Create or revoke login tokens", systemImage: "key") }
            } footer: {
                Text("These open your host here in the app. Sign in there with Discord, Google, or GitHub: the login token this app holds cannot create tokens or attach logins.")
            }
            Section {
                ConfirmButton(title: "Sign out", message: "Sign out of this host on this phone?") {
                    Task { await model.signOut() }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Account")
        .sheet(item: $page, onDismiss: { Task { await load() } }) { page in
            InAppBrowser(url: page.url).ignoresSafeArea()
        }
        .task { await load() }
    }

    private func load() async {
        // A failed reload keeps what is already on screen.
        if let next: AccountPage = try? await model.get(UserAPI.path("account")) { account = next }
        if let next: AccountSettings = try? await model.get(UserAPI.path("account", "settings")) { settings = next }
    }

    private func updateKey(_ action: String..., body: [String: Any] = [:]) async {
        do {
            let path = UserAPI.path("account", "settings") + "/" + action.joined(separator: "/")
            settings = try await model.post(path, body: body)
            cursorKey = ""
            message = nil
        } catch {
            message = error.localizedDescription
        }
    }
}

struct SpendView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var state: LoadState<SpendReport> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { report in
            List {
                Section("Total") {
                    LabeledContent("Cost", value: report.total.costText)
                    LabeledContent("Tokens", value: (report.total.tokens ?? 0).formatted())
                    Text("in \(report.total.input ?? 0) · cached \(report.total.cacheRead ?? 0) · out \(report.total.output ?? 0)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Text("\(report.total.priced ?? 0) priced · \(report.total.unpriced ?? 0) unpriced")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    LabeledContent("Turns", value: "\(report.total.turns ?? 0)")
                    if let last = report.total.lastAt, !last.isEmpty {
                        LabeledContent("Last run", value: DisplayDate.text(last))
                    }
                    if report.partial == true {
                        Text("\(report.total.unpriced ?? 0) of \(report.total.turns ?? 0) turns have no rate — this is a floor.")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                if let models = report.unpricedModels, !models.isEmpty {
                    Section("Unpriced models") {
                        ForEach(models, id: \.self) { Text($0) }
                    }
                }
                spendSection("By month", rows: report.byMonth ?? [])
                if project == nil {
                    Section("By project") {
                        ForEach(report.byProject ?? []) { row in
                            if let key = row.key, !key.isEmpty {
                                NavigationLink(value: Route.spend(key)) {
                                    spendRow(row, title: key)
                                }
                            } else {
                                spendRow(row, title: row.label ?? "—")
                            }
                        }
                    }
                }
                spendSection("By person", rows: report.byActor ?? [])
                Section("By session") {
                    ForEach(report.bySession ?? []) { row in
                        if let key = row.key, !key.isEmpty {
                            NavigationLink(value: Route.session(key)) {
                                spendRow(row, title: row.label ?? key)
                            }
                        } else {
                            spendRow(row, title: row.label ?? "—")
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project.map { "\($0) Spend" } ?? "Spend")
        .task { await load() }
    }

    @ViewBuilder
    private func spendSection(_ title: String, rows: [SpendReportRow]) -> some View {
        Section(title) {
            ForEach(rows) { row in
                spendRow(row, title: row.label ?? row.key ?? "—")
            }
        }
    }

    private func spendRow(_ row: SpendReportRow, title: String) -> some View {
        VStack(alignment: .leading) {
            Text(title)
            Text("\(row.costText) · \((row.tokens ?? 0).formatted()) tokens · \(row.turns ?? 0) turns")
                .font(.caption)
                .foregroundStyle(.secondary)
            if let models = row.models, !models.isEmpty {
                Text(models.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            if let last = row.lastAt, !last.isEmpty {
                Text("Last run \(DisplayDate.text(last))")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func load() async {
        state.begin()
        do {
            var query: [String: String] = [:]
            if let project { query["project"] = project }
            let report: SpendReport = try await model.get(UserAPI.path("spend"), query: query)
            state = .loaded(report)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}
