import PDFKit
import QuickLook
import SwiftUI
import UIKit
import UniformTypeIdentifiers

struct CommitsView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var owner = ""
    @State private var repo = ""
    @State private var repos: [GitHubRepoRef] = []
    @State private var ref = ""
    @State private var page = 1
    @State private var refs: [String] = []
    @State private var hasNext = false
    @State private var state: LoadState<CommitList> = .idle
    @State private var target = ""
    @State private var targets: [String]?
    @State private var selected: Set<String> = []
    @State private var message: String?
    @State private var cherryJob: String?
    @State private var openJob: CherryPickJobRef?
    @State private var forcePushTargets: Bool?
    @State private var editMode = EditMode.inactive
    @State private var forcing = false
    @State private var fetching = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(selection: $selected) {
                if let job = openJob {
                    Section {
                        RouteRow("Resolve conflict on \(job.target ?? "target")", "arrow.triangle.merge", .cherryPick(project, job.id))
                    } footer: {
                        Text("A cherry-pick is waiting on a conflict.")
                    }
                } else if let cherryJob {
                    RouteRow("Resolve cherry-pick conflict", "arrow.triangle.merge", .cherryPick(project, cherryJob))
                }
                if let message { Text(message).font(.footnote).foregroundStyle(.secondary) }
                Section {
                    ForEach(list.commits, id: \.sha) { commit in
                        NavigationLink(value: Route.commit(project, commit.sha, owner, repo)) {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(commit.subject ?? commit.sha).lineLimit(2)
                                MetaRow {
                                    Text(commit.shortSha ?? String(commit.sha.prefix(8))).font(.caption.monospaced())
                                    if let author = commit.authorName, !author.isEmpty { Text(author) }
                                    if let date = commit.authorDate, !date.isEmpty { Text(DisplayDate.text(date)) }
                                }
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if page > 1 || hasNext {
                    HStack {
                        Button("Newer", systemImage: "chevron.left") { turnPage(-1) }.disabled(page <= 1)
                        Spacer()
                        Text("Page \(page)").font(.subheadline).foregroundStyle(.secondary)
                        Spacer()
                        Button { turnPage(1) } label: {
                            HStack { Text("Older"); Image(systemName: "chevron.right") }
                        }
                        .disabled(!hasNext)
                    }
                    .buttonStyle(.borderless)
                    .selectionDisabled()
                }
            }
            .overlay {
                if list.commits.isEmpty { ContentUnavailableView("No commits", systemImage: "clock.arrow.circlepath") }
            }
        }
        .environment(\.editMode, $editMode)
        .clearsFloatingTabBar()
        .navigationTitle("Commits")
        .navigationSubtitle([repos.count > 1 ? repo : "", ref].filter { !$0.isEmpty }.joined(separator: " · "))
        .refreshable { await load() }
        .toolbar(editMode.isEditing ? .hidden : .automatic, for: .tabBar)
        .toolbar {
            if editMode.isEditing {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Done") { stopSelecting() }.fontWeight(.semibold)
                }
                ToolbarItemGroup(placement: .bottomBar) {
                    TargetPicker(targets: targets, selection: $target).pickerStyle(.menu)
                    Spacer()
                    if forcePushTargets != true {
                        Button("Cherry-pick") { Task { await cherryPick() } }
                            .disabled(target.isEmpty || selected.isEmpty)
                            .accessibilityLabel("Cherry-pick selected commits")
                    }
                    if forcePushTargets != false {
                        Button("Force-push", role: .destructive) { forcing = true }
                            .disabled(target.isEmpty || selected.count != 1)
                            .accessibilityLabel("Force-push selected commits")
                    }
                }
            } else {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    if model.gates?.canCherryPick(project) == true {
                        Button("Select") { withAnimation { editMode = .active } }
                    }
                    if repos.count > 1 || !refs.isEmpty {
                        FilterMenu(active: false) {
                            CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo).pickerStyle(.menu)
                            Picker("Branch", selection: $ref) {
                                ForEach(refs.contains(ref) ? refs : [ref] + refs, id: \.self) { Text($0).tag($0) }
                            }
                            .pickerStyle(.menu)
                        }
                    }
                    if model.gates?.canFetch() == true {
                        Button("Fetch", systemImage: "arrow.clockwise") { Task { await fetch() } }.disabled(fetching)
                    }
                }
            }
        }
        .confirmationDialog("Force-push the selected commit onto \(target)?", isPresented: $forcing, titleVisibility: .visible) {
            Button("Force-push", role: .destructive) { Task { await forcePush() } }
        }
        .task { await loadCatalog(); await load() }
        .onChange(of: owner) { _, _ in
            CatalogBrowse.reset(ref: &ref, page: &page)
            refs = []
            Task { await load() }
        }
        .onChange(of: repo) { _, _ in
            CatalogBrowse.reset(ref: &ref, page: &page)
            refs = []
            Task { await load() }
        }
        .onChange(of: ref) { _, _ in page = 1; Task { await load() } }
    }

    private func turnPage(_ by: Int) {
        page = max(1, page + by)
        Task { await load() }
    }

    private func stopSelecting() {
        withAnimation { editMode = .inactive }
        selected = []
    }

    private func loadCatalog() async {
        if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)) {
            repos = overview.githubRepos ?? []
            if owner.isEmpty, let first = repos.first, repo.isEmpty {
                owner = first.owner
                repo = first.repo
            }
        }
    }

    private func load() async {
        state = .loading
        do {
            let list: CommitList = try await model.get(UserAPI.path("projects", project, "commits"), query: CommitsQuery.build(owner: owner, repo: repo, ref: ref, page: page))
            refs = list.refs ?? refs
            if ref.isEmpty, let shown = list.ref, !shown.isEmpty { ref = shown }
            hasNext = list.hasNext == true
            openJob = list.openCherryPickJob
            targets = list.cherryPickTargets
            if let targets, !targets.contains(target) { target = "" }
            state = .loaded(list)
            await loadForcePushSetting()
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func loadForcePushSetting() async {
        if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)),
           let flag = overview.forcePushTargets {
            forcePushTargets = flag
            return
        }
        guard model.gates?.isAdmin == true, let client = model.client else {
            forcePushTargets = nil
            return
        }
        do {
            let snap = try await client.getJSON(UserAPI.path("config"), query: ["project": project])
            forcePushTargets = snap["projects"]?.array?.first?["forcePushTargets"]?.bool ?? false
        } catch {
            forcePushTargets = nil
        }
    }

    private func fetch() async {
        fetching = true
        defer { fetching = false }
        var body: [String: Any] = [:]
        RepoQuery.put(&body, owner: owner, repo: repo)
        _ = try? await model.post(UserAPI.path("projects", project, "commits", "fetch"), body: body) as OKResponse
        await load()
    }

    /// Newest first, the order the web form posts its checkboxes in.
    private var pickedShas: [String] {
        guard case .loaded(let list) = state else { return Array(selected) }
        let shown = list.commits.map(\.sha).filter(selected.contains)
        return shown + selected.subtracting(shown)
    }

    private func cherryPick() async {
        do {
            var body: [String: Any] = ["target": target, "shas": pickedShas]
            RepoQuery.put(&body, owner: owner, repo: repo)
            let result: CherryPickResult = try await model.post(UserAPI.path("projects", project, "commits", "cherrypick"), body: body)
            if result.conflict == true, let job = result.jobId {
                message = nil
                cherryJob = job
            } else {
                message = "Cherry-picked onto \(target)."
            }
            stopSelecting()
        } catch {
            message = error.localizedDescription
        }
    }

    private func forcePush() async {
        do {
            var body: [String: Any] = ["target": target, "shas": pickedShas]
            RepoQuery.put(&body, owner: owner, repo: repo)
            _ = try await model.post(UserAPI.path("projects", project, "commits", "force-push"), body: body) as OKResponse
            message = "\(target) was force-pushed."
            stopSelecting()
        } catch {
            message = error.localizedDescription
        }
    }
}

struct CommitDetailView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let sha: String
    let owner: String
    let repo: String
    @State private var state: LoadState<CommitRow> = .idle
    @State private var extra = ""
    @State private var modelName = ""
    @State private var revertTarget = ""
    @State private var revertMessage: String?
    @State private var revertPR: CommitRevertPR?
    @State private var pickTarget = ""
    @State private var forcePushTargets = false
    @State private var conflictJob: String?
    @State private var busy = false
    @State private var message: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { commit in
            List {
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(commit.subject ?? sha).font(.title3.weight(.semibold))
                        if let body = commit.body, !body.isEmpty { Text(body).font(.subheadline) }
                        MetaRow {
                            if let author = commit.authorName, !author.isEmpty { Text(author) }
                            if let date = commit.authorDate, !date.isEmpty { Text(DisplayDate.text(date)) }
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    }
                    if let email = commit.authorEmail, !email.isEmpty { LabeledContent("Email", value: email) }
                    LabeledContent("Commit") {
                        Text(String(commit.sha.prefix(12))).font(.footnote.monospaced()).textSelection(.enabled)
                    }
                }
                Section {
                    NavigationLink(value: Route.commitDiff(project, sha, owner, repo)) {
                        LabeledContent {
                            if let adds = commit.totalAdds, let dels = commit.totalDels {
                                Text("\(Text("+\(adds)").foregroundStyle(.green)) \(Text("−\(dels)").foregroundStyle(.red))")
                                    .font(.subheadline.monospacedDigit())
                            }
                        } label: {
                            Label(commit.files.map { "\($0.count) changed file\($0.count == 1 ? "" : "s")" } ?? "Changes", systemImage: "plus.forwardslash.minus")
                        }
                    }
                    RouteRow("Browse code", "chevron.left.forwardslash.chevron.right", .codeAt(project, sha, owner, repo))
                }
                if model.gates?.canStart(project) == true {
                    Section("Review") {
                        TextField("Extra instructions", text: $extra, axis: .vertical)
                        if model.gates?.canShip(project) == true {
                            ModelPicker(project: project, kind: .review, selection: $modelName)
                        }
                        Button { Task { await review() } } label: { Label("Review commit", systemImage: "eye") }
                    }
                }
                if model.gates?.canCherryPick(project) == true, let targets = commit.cherryPickTargets, !targets.isEmpty {
                    Section(forcePushTargets ? "Force-push" : "Cherry-pick") {
                        TargetPicker(targets: targets, selection: $pickTarget)
                        ConfirmButton(
                            title: forcePushTargets ? "Force-push" : "Cherry-pick",
                            message: forcePushTargets
                                ? "Moves \(pickTarget) to this commit and pushes. Commits only on \(pickTarget) disappear from that branch."
                                : "Cherry-picks this commit onto \(pickTarget) and pushes. It does not force-push or merge a PR."
                        ) {
                            Task { await pick(commit.sha) }
                        }
                        .disabled(busy || pickTarget.isEmpty)
                        if let conflictJob {
                            NavigationLink("Resolve cherry-pick conflict", value: Route.cherryPick(project, conflictJob))
                        }
                    }
                }
                if busy { ProgressView() }
                if let message { Text(message).font(.caption) }
                if CommitRevertGate.show(canRevert: model.gates?.canRevert(project) == true, targets: commit.revertTargets) {
                    let targets = commit.revertTargets ?? []
                    Section {
                        Picker("Branch", selection: $revertTarget) {
                            ForEach(targets) { target in
                                Text(target.label).tag(target.branch)
                            }
                        }
                        ConfirmButton(title: "Revert commit", message: "Makes a commit that undoes this one on the branch you pick. It does not start an agent, does not force-push, and does not merge a PR.", icon: "arrow.uturn.backward") {
                            Task { await revert() }
                        }
                        .disabled(busy)
                    } header: {
                        Text("Revert")
                    } footer: {
                        Text("Undoes this commit on a branch that has it. It does not start an agent, does not force-push, and does not merge a PR.")
                    }
                }
                if let revertMessage {
                    Text(revertMessage).font(.caption)
                }
                if let revertPR {
                    NavigationLink("Open pull request", value: Route.pr(revertPR.owner, revertPR.repo, revertPR.number))
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(String(sha.prefix(8)))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let commit: CommitRow = try await model.get(UserAPI.path("projects", project, "commits", sha), query: RepoQuery.build(owner: owner, repo: repo))
            revertTarget = CommitRevertGate.selected(revertTarget, targets: commit.revertTargets ?? [])
            if commit.cherryPickTargets?.isEmpty == false,
               let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)) {
                forcePushTargets = overview.forcePushTargets == true
            }
            state = .loaded(commit)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func pick(_ sha: String) async {
        busy = true
        defer { busy = false }
        conflictJob = nil
        do {
            var body: [String: Any] = ["target": pickTarget, "shas": [sha]]
            RepoQuery.put(&body, owner: owner, repo: repo)
            if forcePushTargets {
                _ = try await model.post(UserAPI.path("projects", project, "commits", "force-push"), body: body) as OKResponse
                message = "\(pickTarget) now points at this commit."
                return
            }
            let result: CherryPickResult = try await model.post(UserAPI.path("projects", project, "commits", "cherrypick"), body: body)
            if result.conflict == true, let job = result.jobId {
                conflictJob = job
                message = "The cherry-pick onto \(pickTarget) has a conflict."
            } else {
                message = "Cherry-picked onto \(pickTarget)."
            }
        } catch {
            message = error.localizedDescription
        }
    }

    private func review() async {
        var body = DispatchBody.build(extra: extra, model: modelName, forceNew: false, canShip: model.gates?.canShip(project) == true)
        RepoQuery.put(&body, owner: owner, repo: repo)
        if let result: StartResult = try? await model.post(UserAPI.path("projects", project, "commits", sha, "review"), body: body) {
            await model.focusSession(result.sessionId, startedOrContinued: true)
            model.pendingLink = .session(result.sessionId)
        }
    }

    private func revert() async {
        busy = true
        defer { busy = false }
        revertMessage = nil
        revertPR = nil
        do {
            let result: CommitRevertResult = try await model.post(
                UserAPI.path("projects", project, "commits", sha, "revert"),
                body: CommitRevertPost.body(target: revertTarget, owner: owner, repo: repo)
            )
            revertMessage = CommitRevertCopy.message(result)
            revertPR = CommitRevertCopy.pullRequest(result, owner: owner, repo: repo)
        } catch {
            revertMessage = error.localizedDescription
        }
    }
}

struct CherryPickView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let jobId: String
    @State private var state: LoadState<CherryPickJob> = .idle
    @State private var path = ""
    @State private var content = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { job in
            Form {
                LabeledContent("Status", value: job.status ?? "—")
                if let target = job.target, !target.isEmpty {
                    LabeledContent("Target", value: target)
                }
                if let current = job.current, !current.isEmpty {
                    LabeledContent("Current", value: current)
                }
                if let files = job.files, !files.isEmpty {
                    Section("Conflict files") {
                        ForEach(files) { file in
                            Button {
                                path = file.path
                                content = file.content ?? ""
                            } label: {
                                VStack(alignment: .leading) {
                                    HStack {
                                        Text(file.path)
                                        Spacer()
                                        if file.path == path { Image(systemName: "checkmark").foregroundStyle(.tint) }
                                    }
                                    if file.tooBig == true {
                                        Text("too large").font(.caption).foregroundStyle(.secondary)
                                    } else if file.binary == true {
                                        Text("binary").font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                            .tint(.primary)
                        }
                    }
                }
                if model.gates?.canCherryPick(project) == true {
                    if !path.isEmpty {
                        Section(path) {
                            TextField("File content", text: $content, axis: .vertical)
                                .font(.footnote.monospaced())
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button { Task { await post("file", ["path": path, "content": content]) } } label: { Label("Save file", systemImage: "square.and.arrow.down") }
                            Button { Task { await post("ours", ["path": path]) } } label: { Label("Use ours", systemImage: "arrow.left.to.line") }
                            Button { Task { await post("theirs", ["path": path]) } } label: { Label("Use theirs", systemImage: "arrow.right.to.line") }
                            Button { Task { await post("suggest", ["path": path]) } } label: { Label("Suggest a fix", systemImage: "sparkles") }
                        }
                    }
                    Section {
                        ConfirmButton(title: "Abort cherry-pick", message: "Abort this cherry-pick?", icon: "xmark.circle") {
                            Task { await post("abort") }
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Cherry-pick")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if model.gates?.canCherryPick(project) == true {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Continue") { Task { await post("continue") } }
                }
            }
        }
        .task { await load() }
    }

    private func load() async {
        state = .loading
        do {
            let job: CherryPickJob = try await model.get(UserAPI.path("projects", project, "cherrypick", jobId))
            if path.isEmpty, let first = job.files?.first {
                path = first.path
                content = first.content ?? ""
            }
            state = .loaded(job)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func post(_ action: String, _ body: [String: Any] = [:]) async {
        _ = try? await model.post(UserAPI.path("projects", project, "cherrypick", jobId, action), body: body) as OKResponse
        await load()
    }
}

struct CodeView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var path = ""
    @State private var query = ""
    @State private var owner = ""
    @State private var repo = ""
    @State private var repos: [GitHubRepoRef] = []
    @State private var ref = ""
    @State private var commit = ""

    init(project: String, owner: String = "", repo: String = "", commit: String = "") {
        self.project = project
        _owner = State(initialValue: owner)
        _repo = State(initialValue: repo)
        _commit = State(initialValue: commit)
    }
    @State private var branches: [String] = []
    @State private var tags: [CodeTag] = []
    @State private var commits: [CodeCommitChoice] = []
    @State private var state: LoadState<CodeList> = .idle
    @State private var file: CodeRead?
    @State private var colored: AttributedString?
    @State private var rawBlob: CodeRaw?
    @State private var showingFile = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                if searching(list) {
                    Section {
                        ForEach(list.matches ?? []) { match in
                            Button { Task { await openMatch(match) } } label: {
                                Label(match.path ?? match.name ?? "", systemImage: "doc.text")
                            }
                            .tint(.primary)
                        }
                    } footer: {
                        if let note = list.queryNote, !note.isEmpty {
                            Text(note)
                        } else if list.queryClipped == true {
                            Text("Showing \(list.queryShown ?? 0) of \(list.queryTotal ?? 0).")
                        }
                    }
                } else {
                    if !commit.isEmpty {
                        RouteRow("Commit \(String(commit.prefix(8)))", "clock.arrow.circlepath", .commit(project, commit, owner, repo))
                    }
                    Section {
                        if !path.isEmpty {
                            Button { Task { await goUp() } } label: { Label("Back to \(parentName)", systemImage: "arrow.turn.left.up") }
                        }
                        ForEach(list.items) { entry in
                            Button { Task { await open(entry) } } label: { entryRow(entry) }
                                .tint(.primary)
                        }
                    } header: {
                        if !path.isEmpty { Text(path).textCase(nil) }
                    } footer: {
                        if list.clipped == true { Text("Showing \(list.items.count) of \(list.total ?? list.items.count)") }
                    }
                }
            }
            .overlay {
                if searching(list), (list.matches ?? []).isEmpty, list.queryNote?.isEmpty != false {
                    ContentUnavailableView.search(text: query)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Code")
        .navigationSubtitle([repos.count > 1 ? repo : "", ref, String(commit.prefix(8))].filter { !$0.isEmpty }.joined(separator: " · "))
        .searchable(text: $query, prompt: "Find a file")
        .textInputAutocapitalization(.never)
        .autocorrectionDisabled()
        .onSubmit(of: .search) { Task { await load() } }
        .onChange(of: query) { _, text in if text.isEmpty { Task { await load() } } }
        .refreshable { await load() }
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                FilterMenu(active: !commit.isEmpty) {
                    CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo).pickerStyle(.menu)
                    if !branches.isEmpty || !tags.isEmpty {
                        Picker("Branch or tag", selection: $ref) {
                            ForEach(branches, id: \.self) { Text($0).tag($0) }
                            ForEach(tags) { Text($0.label ?? $0.ref).tag($0.ref) }
                        }
                        .pickerStyle(.menu)
                    }
                    Picker("Commit", selection: $commit) {
                        Text("Latest").tag("")
                        ForEach(commits) { choice in
                            Text("\(choice.short ?? choice.sha) \(choice.subject ?? "")").tag(choice.sha)
                        }
                    }
                    .pickerStyle(.menu)
                }
                if model.gates?.canFetch() == true {
                    Button("Fetch", systemImage: "arrow.clockwise") { Task { await fetch() } }
                }
            }
        }
        .sheet(isPresented: $showingFile) { if let file { fileSheet(file) } }
        .task { await loadCatalog(); await load() }
        .onChange(of: owner) { _, _ in
            CatalogBrowse.reset(ref: &ref, commit: &commit, path: &path)
            branches = []
            tags = []
            commits = []
            file = nil
            rawBlob = nil
            Task { await load() }
        }
        .onChange(of: repo) { _, _ in
            CatalogBrowse.reset(ref: &ref, commit: &commit, path: &path)
            branches = []
            tags = []
            commits = []
            file = nil
            rawBlob = nil
            Task { await load() }
        }
        .onChange(of: ref) { _, _ in commit = ""; Task { await load() } }
        .onChange(of: commit) { _, _ in Task { await load() } }
    }

    private func searching(_ list: CodeList) -> Bool { list.query?.isEmpty == false }

    private var parentPath: String { path.split(separator: "/").dropLast().joined(separator: "/") }

    private var parentName: String { parentPath.split(separator: "/").last.map(String.init) ?? "top folder" }

    private func goUp() async {
        path = parentPath
        await load()
    }

    private func entryRow(_ entry: CodeEntry) -> some View {
        HStack {
            Label(entry.name ?? entry.path ?? "", systemImage: entry.kind == "dir" ? "folder.fill" : "doc.text")
            Spacer()
            if let meta = entry.meta, !meta.isEmpty {
                Text(meta).font(.caption).foregroundStyle(.secondary)
            } else if entry.kind != "dir", let size = entry.size, size >= 0 {
                Text(Int64(size), format: .byteCount(style: .file)).font(.caption).foregroundStyle(.secondary)
            }
            if entry.kind == "dir" {
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
            }
        }
    }

    private func fileSheet(_ file: CodeRead) -> some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if file.submodule == true {
                        Text("Submodule \(file.blobShort). This view does not open it.")
                    } else if file.symlink == true {
                        Text("Symlink to \((file.linkText?.isEmpty == false) ? (file.linkText ?? "(not text)") : "(not text)")")
                            .font(.footnote.monospaced())
                    } else if file.missingObject == true {
                        Text("Object is not in this clone. Fetch to try again.")
                    } else if file.empty == true {
                        Text("Empty file.").foregroundStyle(.secondary)
                    } else {
                        if file.lfs == true {
                            Text("Git LFS pointer. The object is not in this view.")
                        }
                        Text(colored ?? AttributedString(rawCode(file)))
                            .font(.footnote.monospaced())
                            .textSelection(.enabled)
                    }
                    if let rawBlob {
                        Divider()
                        Text("Raw blob").font(.headline)
                        Text(rawBlobText(rawBlob)).font(.footnote.monospaced()).textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding()
            }
            .navigationTitle(file.path?.split(separator: "/").last.map(String.init) ?? "File")
            .navigationSubtitle(fileFacts(file))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Menu("File actions", systemImage: "ellipsis") {
                        Button("Show raw blob", systemImage: "doc.plaintext") { Task { await loadRaw(file.path ?? path) } }
                        if let path = file.path { Button("Copy path", systemImage: "doc.on.doc") { UIPasteboard.general.string = path } }
                    }
                }
                ToolbarItem(placement: .confirmationAction) { Button("Done") { showingFile = false } }
            }
        }
    }

    private func fileFacts(_ file: CodeRead) -> String {
        var facts: [String] = []
        if let size = file.size { facts.append(Int64(size).formatted(.byteCount(style: .file))) }
        if let mode = file.mode, !mode.isEmpty { facts.append(mode) }
        if !file.blobShort.isEmpty { facts.append(file.blobShort) }
        return facts.joined(separator: " · ")
    }

    private func loadCatalog() async {
        if let overview: ProjectOverview = try? await model.get(UserAPI.path("projects", project)) {
            repos = overview.githubRepos ?? []
            if owner.isEmpty, let first = repos.first, repo.isEmpty {
                owner = first.owner
                repo = first.repo
            }
        }
    }

    private func codeQuery(path: String) -> [String: String] {
        CodeQuery.build(owner: owner, repo: repo, ref: ref, commit: commit, path: path, q: query)
    }

    private func load() async {
        state = .loading
        do {
            let list: CodeList = try await model.get(UserAPI.path("projects", project, "code"), query: codeQuery(path: path))
            branches = list.branches ?? branches
            tags = list.tags ?? tags
            commits = list.commits ?? commits
            if ref.isEmpty, let shown = list.ref, !shown.isEmpty { ref = shown }
            state = .loaded(list)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func open(_ entry: CodeEntry) async {
        if entry.kind == "dir" {
            path = entry.path ?? entry.name ?? path
            await load()
            return
        }
        rawBlob = nil
        show(try? await model.get(UserAPI.path("projects", project, "code", "file"), query: codeQuery(path: entry.path ?? "")))
    }

    private func openMatch(_ match: CodeMatch) async {
        rawBlob = nil
        show(try? await model.get(UserAPI.path("projects", project, "code", "file"), query: codeQuery(path: match.path ?? match.name ?? "")))
    }

    private func show(_ next: CodeRead?) {
        file = next
        colored = next?.tokens.map(CodeColor.text)
        showingFile = next != nil
    }

    private func loadRaw(_ filePath: String) async {
        rawBlob = try? await model.get(UserAPI.path("projects", project, "code", "raw"), query: codeQuery(path: filePath))
    }

    private func rawBlobText(_ blob: CodeRaw) -> String {
        if blob.binary == true {
            return "Binary blob, \(blob.size ?? 0) bytes, base64."
        }
        return blob.content ?? ""
    }

    private func fetch() async {
        _ = try? await model.post(UserAPI.path("projects", project, "code", "fetch"), body: CodeQuery.fetchBody(owner: owner, repo: repo, ref: ref, commit: commit)) as OKResponse
        await load()
    }

    private func rawCode(_ file: CodeRead) -> String {
        if file.tooBig == true || file.tooMany == true { return "File too large to show" }
        if file.binary == true { return "Binary file" }
        if let link = file.linkText { return link }
        return file.content ?? ""
    }
}

struct FilesView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var prefix = ""
    @State private var state: LoadState<FileList> = .idle
    @State private var importing = false
    @State private var overwrite = false
    @State private var message: String?
    @State private var previewImage: UIImage?
    @State private var previewPDF: Data?
    @State private var previewNote: String?
    @State private var opened: URL?
    @State private var shared: URL?
    @State private var previewing = false
    @State private var deleting: StorageFile?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                if let message { Text(message).font(.footnote).foregroundStyle(.secondary) }
                Section {
                    if !prefix.isEmpty {
                        Button { Task { await goUp() } } label: { Label("Back to \(parentName)", systemImage: "arrow.turn.left.up") }
                    }
                    ForEach(list.files) { file in
                        Button { Task { await open(file) } } label: { fileRow(file) }
                            .tint(.primary)
                            .swipeActions {
                                if model.gates?.canStorageWrite(project) == true, file.key != nil {
                                    Button("Delete", systemImage: "trash") { deleting = file }.tint(.red)
                                }
                            }
                            .contextMenu {
                                if let url = DriveFolderOpen.url(file.openURL) {
                                    Link(destination: url) { Label("Open in Drive", systemImage: "arrow.up.right.square") }
                                }
                                if model.gates?.canStorageWrite(project) == true, file.key != nil {
                                    Button("Delete", systemImage: "trash", role: .destructive) { deleting = file }
                                }
                            }
                    }
                } header: {
                    if !prefix.isEmpty { Text(prefix).textCase(nil) }
                } footer: {
                    VStack(alignment: .leading) {
                        if list.clipped == true { Text("Showing \(list.files.count) of \(list.total ?? list.files.count)") }
                        if let source = list.sourceLine { Text(source) }
                    }
                }
            }
            .overlay {
                if let notice = list.notice {
                    ContentUnavailableView(notice, systemImage: "externaldrive.badge.xmark")
                } else if list.files.isEmpty {
                    ContentUnavailableView("No files", systemImage: "folder")
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Files")
        .refreshable { await load() }
        .toolbar {
            if case .loaded(let list) = state, filesReady, let url = DriveFolderOpen.url(list.folderOpenURL) {
                ToolbarItem(placement: .topBarTrailing) {
                    Link(destination: url) { Label("Open in Drive", systemImage: "arrow.up.right.square") }
                }
            }
            if filesReady, model.gates?.canStorageWrite(project) == true {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu("Add file", systemImage: "plus") {
                        Button("Upload file", systemImage: "square.and.arrow.up") { importing = true }
                        Toggle("Replace files with the same name", isOn: $overwrite)
                    }
                }
            }
        }
        .confirmationDialog("Delete this file?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), titleVisibility: .visible, presenting: deleting) { file in
            Button("Delete", role: .destructive) { if let key = file.key { Task { await delete(key) } } }
        } message: { file in
            Text(file.name ?? file.key ?? "")
        }
        .sheet(isPresented: $previewing) { previewSheet }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item]) { result in
            Task { await upload(result) }
        }
        .quickLookPreview($opened)
        .task { await load() }
    }

    private var parentPrefix: String { prefix.split(separator: "/").dropLast().joined(separator: "/") }

    private var parentName: String { parentPrefix.split(separator: "/").last.map(String.init) ?? "top folder" }

    private func goUp() async {
        // A listing with a trailing slash keeps it, so the key prefix still ends at a folder.
        prefix = parentPrefix.isEmpty ? "" : parentPrefix + (prefix.hasSuffix("/") ? "/" : "")
        await load()
    }

    private func fileRow(_ file: StorageFile) -> some View {
        HStack {
            Label {
                VStack(alignment: .leading, spacing: 2) {
                    Text(file.name ?? file.key ?? "")
                    Text(FilesRowMeta.subtitle(file: file)).font(.caption).foregroundStyle(.secondary)
                }
            } icon: {
                Image(systemName: file.isDir == true ? "folder.fill" : "doc")
            }
            Spacer()
            if file.isDir == true {
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
            }
        }
    }

    private var previewSheet: some View {
        NavigationStack {
            Group {
                if let previewImage {
                    Image(uiImage: previewImage).resizable().scaledToFit()
                } else if let previewPDF {
                    PDFPreview(data: previewPDF).ignoresSafeArea(edges: .bottom)
                } else {
                    ContentUnavailableView(previewNote ?? "No preview for this file.", systemImage: "doc")
                }
            }
            .navigationTitle(shared?.lastPathComponent ?? "Preview")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if let shared {
                    ToolbarItem(placement: .topBarLeading) { ShareLink(item: shared) }
                }
                ToolbarItem(placement: .confirmationAction) { Button("Done") { previewing = false } }
            }
        }
    }

    private var filesReady: Bool {
        if case .loaded(let list) = state { return list.notice == nil }
        return true
    }

    private func load() async {
        state = .loading
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "files"), query: ["prefix": prefix]))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func open(_ file: StorageFile) async {
        if file.isDir == true {
            prefix = file.path ?? prefix
            await load()
            return
        }
        if file.cannotDownload == true {
            message = "\(file.name ?? "This file") cannot be downloaded."
            return
        }
        guard let key = file.key, let client = model.client else { return }
        do {
            previewImage = nil
            previewPDF = nil
            previewNote = nil
            shared = nil
            let previewPath = UserAPI.path("projects", project, "files", "preview")
            do {
                let payload: FileDownload = try await client.get(previewPath, query: ["key": key])
                guard let encoded = payload.content, let data = Data(base64Encoded: encoded) else {
                    throw APIClientError.decoding
                }
                let name = payload.name ?? file.name ?? "download"
                switch payload.previewKind {
                case "image":
                    previewImage = UIImage(data: data)
                case "pdf":
                    previewPDF = data
                default:
                    previewNote = "No preview for this file."
                }
                message = nil
                shared = try DownloadedFile.save(data, name: name)
                previewing = true
                return
            } catch APIClientError.http(415, _) {
                // Falls through to the plain download below.
            }
            let payload: FileDownload = try await client.get(UserAPI.path("projects", project, "files", "download"), query: ["key": key])
            guard let encoded = payload.content, let data = Data(base64Encoded: encoded) else {
                throw APIClientError.decoding
            }
            let name = payload.name ?? file.name ?? "download"
            opened = try DownloadedFile.save(data, name: name)
            message = nil
        } catch {
            message = error.localizedDescription
        }
    }

    private func delete(_ key: String) async {
        _ = try? await model.post(UserAPI.path("projects", project, "files", "delete"), body: ["key": key]) as OKResponse
        await load()
    }

    private func upload(_ result: Result<URL, Error>) async {
        guard case .success(let url) = result else { return }
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        do {
            let data = try Data(contentsOf: url)
            if data.count > UserAPILimit.decodedUploadBytes {
                message = "File exceeds the 50 MiB upload limit."
                return
            }
            let encoded = data.base64EncodedString()
            let key = [prefix, url.lastPathComponent].filter { !$0.isEmpty }.joined(separator: "/")
            let body = FilesUpload.body(key: key, content: encoded, overwrite: overwrite)
            let bodyBytes = (try? JSONSerialization.data(withJSONObject: body).count) ?? Int.max
            if bodyBytes > UserAPILimit.uploadRequestBytes {
                message = "File exceeds the 50 MiB upload limit."
                return
            }
            _ = try await model.post(UserAPI.path("projects", project, "files", "upload"), body: body) as OKResponse
            await load()
        } catch {
            message = error.localizedDescription
        }
    }
}

struct PDFPreview: UIViewRepresentable {
    let data: Data

    func makeUIView(context: Context) -> PDFView {
        let view = PDFView()
        view.autoScales = true
        view.document = PDFDocument(data: data)
        return view
    }

    func updateUIView(_ uiView: PDFView, context: Context) {
        uiView.document = PDFDocument(data: data)
    }
}
