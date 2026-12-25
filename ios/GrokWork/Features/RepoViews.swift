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

    var body: some View {
        VStack {
            CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo)
                .padding(.horizontal)
            TextField("Repo (optional)", text: $repo)
                .textInputAutocapitalization(.never)
                .padding(.horizontal)
            if !refs.isEmpty {
                Picker("Ref", selection: $ref) {
                    ForEach(refs, id: \.self) { item in
                        Text(item).tag(item)
                    }
                }
                .padding(.horizontal)
            } else {
                TextField("Ref", text: $ref)
                    .textInputAutocapitalization(.never)
                    .padding(.horizontal)
                    .onSubmit { page = 1; Task { await load() } }
            }
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                List(list.commits) { commit in
                    HStack {
                        Button {
                            if selected.contains(commit.sha) { selected.remove(commit.sha) }
                            else { selected.insert(commit.sha) }
                        } label: {
                            Image(systemName: selected.contains(commit.sha) ? "checkmark.circle.fill" : "circle")
                        }
                        .accessibilityLabel(selected.contains(commit.sha) ? "Deselect commit" : "Select commit")
                        NavigationLink(value: Route.commit(project, commit.sha, owner, repo)) {
                            VStack(alignment: .leading) {
                                Text(commit.subject ?? commit.sha)
                                Text(commit.shortSha ?? commit.sha).font(.caption.monospaced()).foregroundStyle(.secondary)
                                Text("\(commit.authorName ?? "") \(commit.authorDate ?? "")")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            }
            if model.gates?.canFetch() == true {
                HStack {
                    Button("Fetch") { Task { await fetch() } }
                    if model.gates?.canCherryPick(project) == true {
                        TargetPicker(targets: targets, selection: $target)
                        if forcePushTargets == true {
                            ConfirmButton(title: "Force-push", message: "Force-push the selected commits onto the allowlisted target?") {
                                Task { await forcePush() }
                            }
                            .disabled(target.isEmpty || selected.count != 1)
                            .accessibilityLabel("Force-push selected commits")
                        } else if forcePushTargets == false {
                            Button("Cherry-pick") { Task { await cherryPick() } }
                                .disabled(target.isEmpty || selected.isEmpty)
                                .accessibilityLabel("Cherry-pick selected commits")
                        } else {
                            Button("Cherry-pick") { Task { await cherryPick() } }
                                .disabled(target.isEmpty || selected.isEmpty)
                                .accessibilityLabel("Cherry-pick selected commits")
                            ConfirmButton(title: "Force-push", message: "Force-push the selected commits onto the allowlisted target?") {
                                Task { await forcePush() }
                            }
                            .disabled(target.isEmpty || selected.count != 1)
                            .accessibilityLabel("Force-push selected commits")
                        }
                    }
                }
                .padding()
            }
            HStack {
                Button("Previous") {
                    page = max(1, page - 1)
                    Task { await load() }
                }
                .disabled(page <= 1)
                Text("Page \(page)").font(.caption)
                Button("Next") {
                    page += 1
                    Task { await load() }
                }
                .disabled(!hasNext)
            }
            .padding(.horizontal)
            if let message { Text(message).font(.caption).padding(.horizontal) }
            if let job = openJob {
                Text("Cherry-pick onto \(job.target ?? "") is waiting on a conflict.")
                    .font(.caption)
                    .padding(.horizontal)
                NavigationLink("Resolve", value: Route.cherryPick(project, job.id))
                    .padding(.horizontal)
            } else if let cherryJob {
                NavigationLink("Resolve cherry-pick conflict", value: Route.cherryPick(project, cherryJob))
                    .padding(.horizontal)
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Commits")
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
                message = "Conflict in \(job)"
                // Navigation is handled by the caller presenting CherryPickView.
                cherryJob = job
            } else {
                message = "Cherry-pick finished"
            }
        } catch {
            message = error.localizedDescription
        }
    }

    private func forcePush() async {
        do {
            var body: [String: Any] = ["target": target, "shas": pickedShas]
            RepoQuery.put(&body, owner: owner, repo: repo)
            _ = try await model.post(UserAPI.path("projects", project, "commits", "force-push"), body: body) as OKResponse
            message = "Force-push submitted"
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
                Text(commit.subject ?? sha).font(.title3)
                Text(commit.sha).font(.caption.monospaced())
                Text("\(commit.authorName ?? "") \(commit.authorEmail ?? "")")
                    .font(.caption)
                if let date = commit.authorDate, !date.isEmpty {
                    Text(date).font(.caption).foregroundStyle(.secondary)
                }
                if let adds = commit.totalAdds, let dels = commit.totalDels {
                    Text("+\(adds) −\(dels) · \(commit.files?.count ?? 0) files")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Text(commit.body ?? "")
                NavigationLink("Diff", value: Route.commitDiff(project, sha, owner, repo))
                NavigationLink("Browse code", value: Route.codeAt(project, sha, owner, repo))
                if model.gates?.canStart(project) == true {
                    TextField("Extra instructions", text: $extra, axis: .vertical)
                    if model.gates?.canShip(project) == true {
                        ModelPicker(project: project, kind: .review, selection: $modelName)
                    }
                    Button("Review commit") { Task { await review() } }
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
                    Picker("Branch", selection: $revertTarget) {
                        ForEach(targets) { target in
                            Text(target.label).tag(target.branch)
                        }
                    }
                    ConfirmButton(title: "Revert", message: "Makes a commit that undoes this one on the branch you pick. It does not start an agent, does not force-push, and does not merge a PR.") {
                        Task { await revert() }
                    }
                    .disabled(busy)
                    .accessibilityLabel("Revert commit")
                    Text("Undoes this commit on a branch that has it. It does not start an agent, does not force-push, and does not merge a PR.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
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
                                    Text(file.path)
                                    if file.tooBig == true {
                                        Text("too large").font(.caption).foregroundStyle(.secondary)
                                    } else if file.binary == true {
                                        Text("binary").font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                }
                if model.gates?.canCherryPick(project) == true {
                    TextField("File path", text: $path)
                    TextField("File content", text: $content, axis: .vertical)
                    Button("Save file") { Task { await post("file", ["path": path, "content": content]) } }
                    Button("Ours") { Task { await post("ours", ["path": path]) } }
                    Button("Theirs") { Task { await post("theirs", ["path": path]) } }
                    Button("Suggest") { Task { await post("suggest", ["path": path]) } }
                    Button("Continue") { Task { await post("continue") } }
                    ConfirmButton(title: "Abort", message: "Abort this cherry-pick?") {
                        Task { await post("abort") }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Cherry-pick")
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

    var body: some View {
        VStack {
            CatalogRepoPicker(repos: repos, owner: $owner, repo: $repo)
                .padding(.horizontal)
            if !branches.isEmpty || !tags.isEmpty {
                Picker("Ref", selection: $ref) {
                    ForEach(branches, id: \.self) { item in
                        Text(item).tag(item)
                    }
                    ForEach(tags) { tag in
                        Text(tag.label ?? tag.ref).tag(tag.ref)
                    }
                }
                .padding(.horizontal)
            } else {
                TextField("Ref", text: $ref)
                    .textInputAutocapitalization(.never)
                    .padding(.horizontal)
                    .onSubmit { Task { await load() } }
            }
            Picker("Commit", selection: $commit) {
                Text("Latest").tag("")
                ForEach(commits) { choice in
                    Text("\(choice.short ?? choice.sha) \(choice.subject ?? "")").tag(choice.sha)
                }
            }
            .padding(.horizontal)
            TextField("Path", text: $path)
                .textInputAutocapitalization(.never)
                .padding(.horizontal)
                .onSubmit { Task { await load() } }
            TextField("Open file", text: $query)
                .textInputAutocapitalization(.never)
                .padding(.horizontal)
                .onSubmit { Task { await load() } }
            if model.gates?.canFetch() == true {
                Button("Fetch") { Task { await fetch() } }
            }
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                List {
                    if let note = list.queryNote, !note.isEmpty {
                        Text(note).font(.caption).foregroundStyle(.secondary)
                    } else if let q = list.query, !q.isEmpty {
                        if list.queryClipped == true {
                            Text("Showing \(list.queryShown ?? 0) of \(list.queryTotal ?? 0).")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        } else {
                            Text("\(list.queryTotal ?? list.matches?.count ?? 0) files")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if (list.matches ?? []).isEmpty {
                            Text("No files match.").foregroundStyle(.secondary)
                        }
                        ForEach(list.matches ?? []) { match in
                            Button(match.path ?? match.name ?? "") {
                                Task { await openMatch(match) }
                            }
                        }
                    }
                    if list.clipped == true {
                        Text("Showing \(list.items.count) of \(list.total ?? list.items.count)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else if let total = list.total {
                        Text("\(list.items.count) of \(total)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    ForEach(list.items) { entry in
                        Button {
                            Task { await open(entry) }
                        } label: {
                            HStack {
                                Text(entry.path ?? entry.name ?? "")
                                Spacer()
                                if let meta = entry.meta, !meta.isEmpty {
                                    Text(meta).font(.caption).foregroundStyle(.secondary)
                                } else if let size = entry.size, size >= 0 {
                                    Text("\(size)").font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
            }
            if let file {
                ScrollView {
                    OpaqueCard {
                        Text("File")
                            .font(.caption.weight(.semibold))
                        if let mode = file.mode, !mode.isEmpty {
                            Text("mode \(mode)").font(.caption.monospaced()).foregroundStyle(.secondary)
                        }
                        if let size = file.size {
                            Text("\(size) bytes").font(.caption).foregroundStyle(.secondary)
                        }
                        if !file.blobShort.isEmpty {
                            Text("blob \(file.blobShort)").font(.caption.monospaced()).foregroundStyle(.secondary)
                        }
                        if let commit = file.commit, !commit.isEmpty {
                            NavigationLink("View commit", value: Route.commit(project, commit, owner, repo))
                        }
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
                        Button("Show raw blob") {
                            Task { await loadRaw(file.path ?? path) }
                        }
                    }
                    .padding()
                }
            }
            if let rawBlob {
                ScrollView {
                    OpaqueCard {
                        Text("Raw blob")
                            .font(.caption.weight(.semibold))
                        Text(rawBlobText(rawBlob))
                            .font(.footnote.monospaced())
                            .textSelection(.enabled)
                    }
                    .padding()
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Code")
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

    var body: some View {
        VStack {
            if case .loaded(let list) = state {
                if let source = list.sourceLine {
                    Text(source)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .padding(.horizontal)
                }
                if let notice = list.notice {
                    Text(notice)
                        .font(.headline)
                        .padding(.horizontal)
                }
            }
            if filesReady {
                TextField("Prefix", text: $prefix)
                    .textInputAutocapitalization(.never)
                    .padding(.horizontal)
                    .onSubmit { Task { await load() } }
            }
            if case .loaded(let list) = state, filesReady, let url = DriveFolderOpen.url(list.folderOpenURL) {
                Link("Open in Drive", destination: url)
                    .padding(.horizontal)
            }
            LoadBox(state: state, retry: { Task { await load() } }) { list in
                if list.notice != nil {
                    Spacer()
                } else {
                    List {
                        if list.clipped == true {
                            Text("Showing \(list.files.count) of \(list.total ?? list.files.count)")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        ForEach(list.files) { file in
                            HStack {
                                Button {
                                    Task { await open(file) }
                                } label: {
                                    VStack(alignment: .leading) {
                                        Text(file.name ?? file.key ?? "")
                                        Text(FilesRowMeta.subtitle(file: file))
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                }
                                if let url = DriveFolderOpen.url(file.openURL) {
                                    Link("Open in Drive", destination: url)
                                        .font(.caption)
                                }
                            }
                            .swipeActions {
                                if model.gates?.canStorageWrite(project) == true, let key = file.key {
                                    Button("Delete", role: .destructive) {
                                        Task { await delete(key) }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            if filesReady, model.gates?.canStorageWrite(project) == true {
                Toggle("Overwrite if exists", isOn: $overwrite)
                    .padding(.horizontal)
                Button("Upload") { importing = true }
                    .padding()
                Text("Upload uses POST /api/user/v1/projects/{project}/files/upload. The upload body may hold a 50 MiB file, including base64. Ordinary JSON writes stay at 1 MiB.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal)
            }
            if let message { Text(message).font(.caption) }
            if let shared {
                HStack {
                    Button("Open \(shared.lastPathComponent)") { opened = shared }
                    ShareLink("Share", item: shared)
                }
                .font(.caption)
            }
            if let previewImage {
                Image(uiImage: previewImage).resizable().scaledToFit().frame(maxHeight: 240)
            } else if let previewPDF {
                PDFPreview(data: previewPDF).frame(maxHeight: 320)
            } else if let previewNote {
                Text(previewNote).font(.caption).foregroundStyle(.secondary)
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Files")
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item]) { result in
            Task { await upload(result) }
        }
        .quickLookPreview($opened)
        .task { await load() }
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
            previewImage = nil
            previewPDF = nil
            previewNote = "Cannot download"
            message = "Cannot download"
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
                return
            } catch APIClientError.http(415, _) {
                previewNote = "This file type cannot be previewed."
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
                message = "Upload body is \(bodyBytes) bytes. The user API rejects an upload body larger than a 50 MiB file."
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
