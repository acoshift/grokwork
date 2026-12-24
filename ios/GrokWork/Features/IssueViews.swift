import SwiftUI

struct IssuesView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var filter = "open"
    @State private var state: LoadState<IssueList> = .idle

    var body: some View {
        VStack {
            Picker("State", selection: $filter) {
                Text("Open").tag("open")
                Text("Fixing").tag("fixing")
                Text("Closed").tag("closed")
                Text("All").tag("all")
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                List(list.issues) { issue in
                    NavigationLink(value: Route.issue(project, issue.number)) {
                        VStack(alignment: .leading) {
                            Text("#\(issue.number) \(issue.title ?? "")")
                            HStack {
                                if let state = issue.state { StatusChip(text: state) }
                                if issue.workState == "fixing" { StatusChip(text: "FIXING") }
                            }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Issues")
        .toolbar {
            if model.gates?.canGitHubWrite(project) == true {
                ToolbarItem(placement: .topBarTrailing) {
                    NavigationLink("New", value: Route.newIssue(project))
                }
            }
        }
        .task { await load() }
        .onChange(of: filter) { _, _ in Task { await load() } }
    }

    private func load() async {
        state = .loading
        do {
            let list: IssueList = try await model.get(UserAPI.path("projects", project, "issues"), query: ["state": filter])
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct NewIssueView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var title = ""
    @State private var bodyText = ""
    @State private var kind = "bug"
    @State private var error: String?

    var body: some View {
        Form {
            TextField("Title", text: $title)
            TextField("Body", text: $bodyText, axis: .vertical)
            Picker("Kind", selection: $kind) {
                Text("Bug").tag("bug")
                Text("Feature").tag("feature")
            }
            if let error { Text(error).foregroundStyle(.red) }
            Button("Create") { Task { await create() } }
        }
        .clearsFloatingTabBar()
        .navigationTitle("New issue")
    }

    private func create() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "issues"), body: [
                "title": title, "body": bodyText, "kind": kind,
            ]) as JSONValue
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct IssueDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let number: Int
    @State private var state: LoadState<IssueRow> = .idle
    @State private var comment = ""
    @State private var modelName = ""
    @State private var item = ""
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { issue in
            List {
                Section {
                    Text(issue.title ?? "").font(.title3)
                    GitHubBodyView(project: project, text: issue.body ?? "")
                }
                if model.gates?.canGitHubWrite(project) == true {
                    Section("GitHub") {
                        TextField("Comment", text: $comment, axis: .vertical)
                        Button("Comment") { Task { await postComment() } }
                        ConfirmButton(title: "Close issue", message: "Close this GitHub issue?") {
                            Task { await close() }
                        }
                    }
                }
                if model.gates?.canStart(project) == true {
                    Section("Start") {
                        if model.gates?.canShip(project) == true {
                            TextField("Model", text: $modelName)
                        }
                        Button("Fix") { Task { await start("fix") } }
                        Button("Implement") { Task { await start("implement") } }
                        Button("Plan") { Task { await start("plan") } }
                        TextField("Plan item", text: $item)
                        Button("Start item") { Task { await startItem() } }
                    }
                }
                if let comments = issue.comments {
                    Section("Comments") {
                        ForEach(comments) { c in
                            VStack(alignment: .leading) {
                                Text(c.author ?? "").font(.caption)
                                GitHubBodyView(project: project, text: c.body ?? "")
                            }
                        }
                    }
                }
                if let error { Text(error).foregroundStyle(.red) }
                Color.clear
                    .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                    .accessibilityHidden(true)
            }
        }
        .navigationTitle("#\(number)")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let issue: IssueRow = try await model.get(UserAPI.path("projects", project, "issues", String(number)))
            state = .loaded(issue)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func postComment() async {
        _ = try? await model.post(UserAPI.path("projects", project, "issues", String(number), "comments"), body: ["body": comment]) as OKResponse
        comment = ""
        await load()
    }

    private func close() async {
        _ = try? await model.post(UserAPI.path("projects", project, "issues", String(number), "close")) as OKResponse
        await load()
    }

    private func start(_ kind: String) async {
        do {
            var body: [String: Any] = [:]
            if !modelName.isEmpty { body["model"] = modelName }
            let result: StartResult = try await model.post(UserAPI.path("projects", project, "issues", String(number), kind), body: body)
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func startItem() async {
        do {
            let result: StartResult = try await model.post(
                UserAPI.path("projects", project, "issues", String(number), "items", "start"),
                body: ["item": item]
            )
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct LinearView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<LinearList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.issues) { issue in
                NavigationLink(value: Route.linearIssue(project, issue.identifier)) {
                    VStack(alignment: .leading) {
                        Text("\(issue.identifier) \(issue.title ?? "")")
                        Text(issue.state ?? "").font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Linear")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "linear")))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct LinearDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let identifier: String
    @State private var state: LoadState<LinearIssue> = .idle
    @State private var modelName = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { issue in
            List {
                Text(issue.title ?? identifier).font(.title3)
                Text(issue.description ?? "")
                if model.gates?.canStart(project) == true {
                    if model.gates?.canShip(project) == true {
                        TextField("Model", text: $modelName)
                    }
                    Button("Fix") { Task { await fix() } }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(identifier)
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "linear", identifier)))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func fix() async {
        var body: [String: Any] = [:]
        if !modelName.isEmpty { body["model"] = modelName }
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "linear", identifier, "fix"), body: body) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        }
    }
}

struct ClickUpView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ClickUpList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.items) { task in
                NavigationLink(value: Route.clickupTask(project, task.id)) {
                    Text(task.displayTitle)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("ClickUp")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "clickup")))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct ClickUpDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let taskId: String
    @State private var state: LoadState<ClickUpTask> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { task in
            List {
                Text(task.displayTitle).font(.title3)
                Text(task.status ?? "")
                if model.gates?.canStart(project) == true {
                    Button("Fix") { Task { await fix() } }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(taskId)
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "clickup", taskId)))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func fix() async {
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "clickup", taskId, "fix")) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        }
    }
}

struct ErrorsView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var src = ""
    @State private var state: LoadState<ErrorList> = .idle

    var body: some View {
        VStack {
            TextField("Source (gcp, sentry, deploys)", text: $src)
                .textInputAutocapitalization(.never)
                .padding(.horizontal)
                .onSubmit { Task { await load() } }
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                List(list.items) { row in
                    NavigationLink(value: Route.error(project, row.src ?? src, row.id)) {
                        Text(row.displayTitle)
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Errors")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "errors"), query: ["src": src]))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct ErrorDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let src: String
    let errorId: String
    @State private var state: LoadState<JSONValue> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { value in
            List {
                Text(value.display).font(.footnote.monospaced())
                if model.gates?.canStart(project) == true {
                    Button("Investigate") { Task { await start("investigate") } }
                    Button("Fix") { Task { await start("fix") } }
                    Button("Resolve") { Task { await resolve() } }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Error")
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            state = .loaded(try await client.getJSON(UserAPI.path("projects", project, "errors", src, errorId)))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func start(_ kind: String) async {
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "errors", src, errorId, kind)) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        }
    }

    private func resolve() async {
        _ = try? await model.post(UserAPI.path("projects", project, "errors", src, errorId, "resolve")) as OKResponse
        await load()
    }
}
