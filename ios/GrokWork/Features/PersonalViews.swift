import SwiftUI

struct TodayView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var state: LoadState<TodayBoard> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { board in
            List {
                Section("Waiting on you") {
                    ForEach(board.waiting ?? []) { item in
                        if let id = item.sessionId {
                            NavigationLink(value: Route.session(id)) {
                                VStack(alignment: .leading) {
                                    Text(item.displayTitle)
                                        .lineLimit(2)
                                    Text((item.reasons ?? []).joined(separator: " · "))
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                            }
                        } else {
                            Text(item.displayTitle)
                        }
                    }
                }
                Section("Your sessions") {
                    ForEach(board.sessions ?? []) { row in
                        NavigationLink(value: Route.session(row.sessionId)) {
                            SessionRowLabel(row: row)
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project.map { "\($0) Today" } ?? "Today")
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        state = .loading
        do {
            var query: [String: String] = [:]
            if let project { query["project"] = project }
            let board: TodayBoard = try await model.get(UserAPI.path("today"), query: query)
            state = .loaded(board)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct InboxView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<InboxList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.items) { item in
                Button {
                    Task { await open(item) }
                } label: {
                    VStack(alignment: .leading, spacing: 4) {
                        HStack {
                            Text(item.subject ?? item.kind).font(.headline)
                            if item.unread == true { StatusChip(text: "unread") }
                        }
                        if let body = item.body, !body.isEmpty {
                            Text(body)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                                .lineLimit(3)
                                .padding(8)
                                .background(Theme.card, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                        Text(item.displayKind).font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Inbox")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("Mark all read") {
                    Task { await markAll() }
                }
            }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let list: InboxList = try await model.get(UserAPI.path("inbox"))
            state = .loaded(list)
            await model.refreshInboxBadge()
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func markAll() async {
        _ = try? await model.post(UserAPI.path("inbox", "read"), body: ["all": true]) as OKResponse
        await load()
    }

    private func open(_ item: InboxItem) async {
        _ = try? await model.post(UserAPI.path("inbox", "read"), body: ["seq": item.seq]) as OKResponse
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
        await load()
    }
}

struct SearchView: View {
    @Environment(AppModel.self) private var model
    @State private var query = ""
    @State private var project = ""
    @State private var state: LoadState<SearchResponse> = .idle

    var body: some View {
        VStack {
            OpaqueCard {
                TextField("Search", text: $query)
                    .textInputAutocapitalization(.never)
                    .onSubmit { Task { await load() } }
                TextField("Project (optional)", text: $project)
                    .textInputAutocapitalization(.never)
            }
            .padding()
            LoadBox(state: state, retry: { Task { await load() } }) { result in
                if let redirect = result.redirect, let key = redirect.caseKey, !key.isEmpty {
                    NavigationLink("Open \(key)", value: Route.caseKey(key))
                        .padding()
                } else if let redirect = result.redirect, let id = redirect.sessionId {
                    NavigationLink("Open \(id)", value: Route.session(id))
                        .padding()
                }
                List(result.groups ?? []) { group in
                    Section(group.label ?? group.kind ?? "Results") {
                        ForEach(group.hits ?? []) { hit in
                            Button {
                                open(hit)
                            } label: {
                                VStack(alignment: .leading) {
                                    Text(hit.displayTitle)
                                        .lineLimit(2)
                                    Text(hit.detail ?? hit.project ?? "")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Search")
    }

    private func load() async {
        state = .loading
        do {
            let result: SearchResponse = try await model.get(UserAPI.path("search"), query: [
                "q": query, "project": project,
            ])
            if let key = result.redirect?.caseKey, !key.isEmpty {
                model.pendingLink = .caseKey(key)
            } else if let id = result.redirect?.sessionId {
                model.pendingLink = .session(id)
            }
            state = .loaded(result)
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
    @State private var state: LoadState<ReviewList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.rows) { row in
                if let owner = row.owner, let repo = row.repo, let number = row.number {
                    NavigationLink(value: Route.pr(owner, repo, number)) {
                        VStack(alignment: .leading) {
                            Text("\(owner)/\(repo)#\(number)")
                            Text(row.note ?? row.status ?? "")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Reviews")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let list: ReviewList = try await model.get(UserAPI.path("reviews"))
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct AccountView: View {
    @Environment(AppModel.self) private var model
    @State private var account: AccountPage?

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
            if let aliases = account?.aliases, !aliases.isEmpty {
                Section("Linked logins") {
                    ForEach(aliases, id: \.self) { alias in
                        Text(alias)
                    }
                }
            }
            Text("Link or unlink logins, and mint login tokens, on the web Account page. This phone can sign out and drop the Keychain token.")
                .font(.footnote)
                .foregroundStyle(.secondary)
            Button("Sign out", role: .destructive) {
                Task { await model.signOut() }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Account")
        .task {
            guard let client = model.client else { return }
            account = try? await client.get(UserAPI.path("account"))
        }
    }
}

struct HistoryView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<HistoryList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.items) { row in
                NavigationLink(value: Route.historyDetail(row.sessionId)) {
                    SessionRowLabel(row: row)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("History")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let list: HistoryList = try await model.get(UserAPI.path("history"))
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct HistoryDetailView: View {
    @Environment(AppModel.self) private var model
    let threadId: String
    @State private var state: LoadState<SessionDetail> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            SessionTranscript(detail: detail)
        }
        .clearsFloatingTabBar()
        .navigationTitle("History")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                NavigationLink("Session", value: Route.session(threadId))
            }
        }
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let detail: SessionDetail = try await model.get(UserAPI.path("history", threadId))
            state = .loaded(detail)
        } catch {
            state = .failed(error.localizedDescription)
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
                    LabeledContent("Tokens", value: "\(report.total.tokens ?? 0)")
                    LabeledContent("Turns", value: "\(report.total.turns ?? 0)")
                    if let last = report.total.lastAt, !last.isEmpty {
                        LabeledContent("Last run", value: last)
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
            Text("\(row.costText) · \(row.tokens ?? 0) tokens · \(row.turns ?? 0) turns")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    private func load() async {
        state = .loading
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
