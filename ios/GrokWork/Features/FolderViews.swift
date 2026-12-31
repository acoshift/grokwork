import QuickLook
import SwiftUI
import UniformTypeIdentifiers

/// Files of a project that are in none of its repositories.
struct FolderView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var query = ""
    @State private var showHistory = false
    @State private var importing = false
    @State private var asking = false
    @State private var folder = ""
    @State private var picked: [AttachmentDraft] = []
    @State private var startUpload = false
    @State private var queue: [AttachmentDraft] = []
    @State private var knownFiles: [FolderFile] = []
    @State private var replacing: ReplaceAsk?
    @State private var replaceAccepted = false
    @State private var error: String?
    @State private var state: LoadState<FolderList> = .idle
    @State private var history: LoadState<FolderHistory> = .idle

    private struct ReplaceAsk: Identifiable {
        var draft: AttachmentDraft
        var path: String
        var noHistory: Bool
        var id: String { path }
    }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            FolderBoard(
                project: project,
                list: list,
                query: query,
                showHistory: $showHistory,
                history: history,
                error: error,
                importing: $importing,
                onPick: takePicked,
                onRetryHistory: { Task { await loadHistory() } }
            )
        }
        .clearsFloatingTabBar()
        .navigationTitle("Project files")
        .navigationSubtitle(project)
        .searchable(text: $query, prompt: showHistory ? "Filter changes" : "Filter files")
        .sheet(isPresented: $asking) { uploadSheet }
        .onChange(of: asking) { _, open in
            guard !open, startUpload else { return }
            beginUpload()
        }
        .confirmationDialog("Replace “\(replacing?.path ?? "")”?", isPresented: Binding(get: { replacing != nil }, set: { if !$0 { finishReplaceAsk() } }), titleVisibility: .visible, presenting: replacing) { ask in
            Button("Replace", role: .destructive) {
                replaceAccepted = true
                Task { await confirmReplace(ask) }
            }
            Button("Cancel", role: .cancel) {}
        } message: { ask in
            Text(FolderUpload.replaceMessage(noHistory: ask.noHistory))
        }
        .refreshable { await load() }
        .task { await load() }
        .onChange(of: showHistory) { _, past in
            if past { Task { await loadHistory() } }
        }
    }

    private var uploadSheet: some View {
        FormSheet(
            title: FolderUpload.title(for: picked.map(\.name)),
            confirm: "Upload",
            note: "Empty is the top of the project folder. Each file can be up to 20 MB."
        ) {
            TextField("Folder", text: $folder)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .font(.body.monospaced())
        } submit: {
            startUpload = true
        }
    }

    private func takePicked(_ result: Result<[URL], Error>) {
        guard case .success(let urls) = result else { return }
        let (drafts, problem) = FolderImport.add(urls)
        error = problem
        guard !drafts.isEmpty else { return }
        picked = drafts
        asking = true
    }

    private func beginUpload() {
        startUpload = false
        if case .loaded(let list) = state {
            knownFiles = list.files
        } else {
            knownFiles = []
        }
        queue = picked
        picked = []
        Task { await uploadNext() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "folder")))
        } catch {
            state = .failed(error.localizedDescription)
        }
        if showHistory { await loadHistory() }
    }

    private func loadHistory() async {
        history.begin()
        do {
            history = .loaded(try await model.get(UserAPI.path("projects", project, "folder", "history")))
        } catch {
            history = .failed(error.localizedDescription)
        }
    }

    private func uploadNext() async {
        while let draft = queue.first {
            queue.removeFirst()
            let to = FolderUpload.path(folder: folder, name: draft.name)
            if let old = knownFiles.first(where: { $0.path == to }) {
                replacing = ReplaceAsk(draft: draft, path: to, noHistory: old.noHistory == true)
                return
            }
            await upload(draft, path: to, overwrite: false)
        }
        await load()
    }

    private func confirmReplace(_ ask: ReplaceAsk) async {
        await upload(ask.draft, path: ask.path, overwrite: true)
        await uploadNext()
    }

    /// Closing the dialog without Replace skips that file, as the web does.
    private func finishReplaceAsk() {
        replacing = nil
        if replaceAccepted {
            replaceAccepted = false
            return
        }
        Task { await uploadNext() }
    }

    private func upload(_ draft: AttachmentDraft, path: String, overwrite: Bool) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "folder", "upload"), body: [
                "path": path, "content": draft.data.base64EncodedString(), "overwrite": overwrite,
            ]) as JSONValue
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

/// The loaded project-files board: Files / History, the list, and Upload.
private struct FolderBoard: View {
    let project: String
    let list: FolderList
    let query: String
    @Binding var showHistory: Bool
    let history: LoadState<FolderHistory>
    let error: String?
    @Binding var importing: Bool
    let onPick: (Result<[URL], Error>) -> Void
    let onRetryHistory: () -> Void

    var body: some View {
        List {
            if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            Section { FolderShowPicker(showHistory: $showHistory) }
            if showHistory {
                FolderHistorySection(project: project, query: query, history: history, retry: onRetryHistory)
            } else {
                FolderFilesSection(project: project, list: list, query: query)
            }
        }
        .overlay { FolderEmptyOverlay(list: list, query: query, showHistory: showHistory, history: history) }
        .toolbar {
            if list.canWrite == true {
                ToolbarItem(placement: .topBarTrailing) { Button("Upload", systemImage: "plus") { importing = true } }
            }
        }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true, onCompletion: onPick)
    }
}

private struct FolderShowPicker: View {
    @Binding var showHistory: Bool

    var body: some View {
        Picker("Show", selection: $showHistory) {
            Text("Files").tag(false)
            Text("History").tag(true)
        }
        .pickerStyle(.segmented)
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }
}

private struct FolderFilesSection: View {
    let project: String
    let list: FolderList
    let query: String

    var body: some View {
        Section {
            ForEach(visible) { file in
                NavigationLink(value: Route.folderFile(project, file.path)) {
                    FolderFileRow(file: file)
                }
            }
        } footer: {
            if list.truncated == true { Text("Showing the first \(list.files.count) files.") }
        }
    }

    private var visible: [FolderFile] {
        list.files.filter { query.isBlank || $0.path.localizedCaseInsensitiveContains(query) }
    }
}

private struct FolderFileRow: View {
    let file: FolderFile

    var body: some View {
        Label {
            VStack(alignment: .leading, spacing: 3) {
                Text(file.path).lineLimit(2).truncationMode(.middle)
                Text(FactLine.text(facts: [file.size.map { Int64($0).formatted(.byteCount(style: .file)) }, file.at.map { DisplayDate.text($0) }]))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        } icon: {
            Image(systemName: "doc")
        }
    }
}

private struct FolderHistorySection: View {
    let project: String
    let query: String
    let history: LoadState<FolderHistory>
    let retry: () -> Void

    var body: some View {
        switch history {
        case .idle, .loading:
            Section { ProgressView() }
        case .failed(let message):
            Section {
                Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                Button("Try Again", action: retry)
            }
        case .loaded(let past):
            Section {
                ForEach(visible(past)) { change in
                    NavigationLink(value: Route.folderChange(project, change.id)) {
                        RecordRow(title: change.filesTitle, facts: [change.by, change.at.map { DisplayDate.text($0) }])
                    }
                }
            }
        }
    }

    private func visible(_ past: FolderHistory) -> [FolderChange] {
        past.changes.filter { change in
            query.isBlank
                || change.filesTitle.localizedCaseInsensitiveContains(query)
                || change.by.localizedCaseInsensitiveContains(query)
                || change.files.contains { $0.path.localizedCaseInsensitiveContains(query) }
        }
    }
}

private struct FolderEmptyOverlay: View {
    let list: FolderList
    let query: String
    let showHistory: Bool
    let history: LoadState<FolderHistory>

    var body: some View {
        if showHistory {
            if case .loaded(let past) = history, past.changes.isEmpty {
                ContentUnavailableView("No changes", systemImage: "clock.arrow.circlepath", description: Text("Changes show here once a session or a person makes one."))
            }
        } else if visibleFiles.isEmpty {
            if query.isBlank {
                ContentUnavailableView("No project files", systemImage: "doc.on.doc", description: Text("Files here are in none of the repositories, such as a design spec. Every session of this project can read them."))
            } else {
                ContentUnavailableView.search(text: query)
            }
        }
    }

    private var visibleFiles: [FolderFile] {
        list.files.filter { query.isBlank || $0.path.localizedCaseInsensitiveContains(query) }
    }
}

/// Reads every picked project file. The web allows 50 MB together; the history
/// keeps a file only up to 20 MB, and the host refuses a larger one.
enum FolderImport {
    static let together = 50 << 20

    static func add(_ urls: [URL]) -> ([AttachmentDraft], String?) {
        var next: [AttachmentDraft] = []
        var problem: String?
        for url in urls {
            let accessed = url.startAccessingSecurityScopedResource()
            defer { if accessed { url.stopAccessingSecurityScopedResource() } }
            do {
                let data = try Data(contentsOf: url)
                next.append(AttachmentDraft(name: url.lastPathComponent, data: data))
            } catch {
                problem = error.localizedDescription
            }
        }
        if next.reduce(0, { $0 + $1.data.count }) > together {
            return ([], "Attachments can be up to 50 MB together.")
        }
        return (next, problem)
    }
}

/// One recorded change of the project files, file by file.
struct FolderChangeView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let id: String
    @State private var state: LoadState<FolderHistory> = .idle
    @State private var canWrite = false
    @State private var diffs: [String: String] = [:]
    @State private var restoring: FolderChange.File?
    @State private var error: String?

    private let shown = 20

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { past in
            if let change = past.changes.first(where: { $0.id == id }) {
                FolderChangeRecord(
                    change: change,
                    canWrite: canWrite,
                    diffs: diffs,
                    error: error,
                    shown: shown,
                    onOpenSession: { session in model.pendingRoute = .session(session) },
                    onRestore: { restoring = $0 }
                )
            } else {
                ContentUnavailableView("This change is not in the latest history", systemImage: "clock.arrow.circlepath")
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Change")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Restore “\(restoring?.path ?? "")”?", isPresented: Binding(get: { restoring != nil }, set: { if !$0 { restoring = nil } }), titleVisibility: .visible, presenting: restoring) { file in
            Button("Restore") { Task { await restore(file) } }
        } message: { _ in
            Text("The version from before this change replaces the file for every session. Today’s version stays in the history.")
        }
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            async let folder: FolderList = model.get(UserAPI.path("projects", project, "folder"))
            let past: FolderHistory = try await model.get(UserAPI.path("projects", project, "folder", "history"))
            canWrite = (try? await folder)?.canWrite == true
            state = .loaded(past)
            if let change = past.changes.first(where: { $0.id == id }) {
                await loadDiffs(change)
            }
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func loadDiffs(_ change: FolderChange) async {
        for file in change.files.prefix(shown) {
            do {
                let result: FolderDiffText = try await model.get(UserAPI.path("projects", project, "folder", "diff"), query: ["id": change.id, "path": file.path])
                let text = result.diff ?? ""
                diffs[file.path] = (text.isBlank ? "This file has no text to compare." : text) + (result.clipped == true ? "\nOnly the start is shown." : "")
            } catch {
                diffs[file.path] = error.localizedDescription
            }
        }
    }

    private func restore(_ file: FolderChange.File) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "folder", "restore"), body: [
                "path": file.path, "id": id, "before": true,
            ]) as JSONValue
            error = nil
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct FolderChangeRecord: View {
    let change: FolderChange
    let canWrite: Bool
    let diffs: [String: String]
    let error: String?
    let shown: Int
    let onOpenSession: (String) -> Void
    let onRestore: (FolderChange.File) -> Void

    var body: some View {
        List {
            if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            Section {
                RecordRow(title: change.files.count == 1 ? "1 file" : "\(change.files.count) files", facts: [change.by, change.at.map { DisplayDate.text($0) }])
                if let session = change.sessionId, !session.isEmpty {
                    Button("Open the session", systemImage: "bubble.left.and.bubble.right") { onOpenSession(session) }
                }
            }
            ForEach(change.files.prefix(shown)) { file in
                FolderChangeFileSection(file: file, canWrite: canWrite, diff: diffs[file.path], onRestore: { onRestore(file) })
            }
            if change.files.count > shown {
                Text("And \(change.files.count - shown) more.").foregroundStyle(.secondary)
            }
        }
    }
}

private struct FolderChangeFileSection: View {
    let file: FolderChange.File
    let canWrite: Bool
    let diff: String?
    let onRestore: () -> Void

    var body: some View {
        Section {
            HStack {
                Text(file.path).font(.body.monospaced()).textSelection(.enabled)
                Spacer()
                Text(file.status ?? "").foregroundStyle(.secondary)
            }
            if canWrite && file.status != "added" {
                Button("Restore the version before", action: onRestore)
            }
            if let diff {
                ScrollView(.horizontal) {
                    Text(diff).font(.footnote.monospaced()).textSelection(.enabled).fixedSize(horizontal: true, vertical: false)
                }
            } else {
                ProgressView()
            }
        }
    }
}

struct FolderFileView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let project: String
    let path: String
    @State private var state: LoadState<FolderBody> = .idle
    @State private var changes: [FolderChange] = []
    @State private var canWrite = false
    @State private var opened: URL?
    @State private var confirmingDelete = false
    @State private var restoring: FolderChange?
    @State private var diff: FolderDiff?
    @State private var error: String?

    private struct FolderDiff: Identifiable {
        let id: String
        let text: String
    }

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { file in
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    if let text = file.text {
                        if path.lowercased().hasSuffix(".md") || path.lowercased().hasSuffix(".markdown") {
                            MarkdownText(text)
                        } else {
                            ScrollView(.horizontal) {
                                Text(text).font(.footnote.monospaced()).textSelection(.enabled).fixedSize(horizontal: true, vertical: false)
                            }
                        }
                    } else {
                        Button("Open the file", systemImage: "doc.viewfinder") { preview(file) }
                    }
                } header: {
                    Text(path).textCase(nil)
                }
                Section {
                    ForEach(Array(changes.enumerated()), id: \.element.id) { index, change in
                        Button { Task { await show(change) } } label: {
                            RecordRow(title: change.by, facts: [change.at.map { DisplayDate.text($0) }])
                        }
                        .tint(.primary)
                        .swipeActions {
                            if canRestore(change, index) { Button("Restore") { restoring = change } }
                        }
                        .contextMenu {
                            if canRestore(change, index) { Button("Restore this version", systemImage: "arrow.uturn.backward") { restoring = change } }
                            if let session = change.sessionId, !session.isEmpty {
                                Button("Open the session", systemImage: "bubble.left.and.bubble.right") { model.pendingRoute = .session(session) }
                            }
                        }
                    }
                } header: {
                    Text("History")
                } footer: {
                    if changes.isEmpty { Text("No change is recorded yet. A file over 20 MB has no history.") }
                }
            }
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) { Button("Open", systemImage: "square.and.arrow.down") { preview(file) } }
                if canWrite {
                    ToolbarItem(placement: .topBarTrailing) { Button("Delete", systemImage: "trash", role: .destructive) { confirmingDelete = true } }
                }
            }
            .confirmationDialog("Delete this file?", isPresented: $confirmingDelete, titleVisibility: .visible) {
                Button("Delete", role: .destructive) { Task { await act("delete", ["path": path], leaving: true) } }
            } message: {
                Text((file.size ?? 0) > 20 << 20 ? "Sessions stop seeing it at once. It is too large for the history, so this can’t be undone." : "Sessions stop seeing it at once. You can restore it from the history.")
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(path.split(separator: "/").last.map(String.init) ?? path)
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Restore this version?", isPresented: Binding(get: { restoring != nil }, set: { if !$0 { restoring = nil } }), titleVisibility: .visible, presenting: restoring) { change in
            Button("Restore") { Task { await act("restore", ["path": path, "id": change.id], leaving: false) } }
        } message: { _ in
            Text("It replaces the file for every session. Today’s version stays in the history.")
        }
        .sheet(item: $diff) { diff in
            NavigationStack {
                ScrollView([.horizontal, .vertical]) {
                    Text(diff.text).font(.footnote.monospaced()).textSelection(.enabled).padding()
                }
                .navigationTitle("Changes")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { self.diff = nil } } }
            }
        }
        .quickLookPreview($opened)
        .refreshable { await load() }
        .task { await load() }
    }

    /// The newest change is the file as it is now.
    private func canRestore(_ change: FolderChange, _ index: Int) -> Bool {
        canWrite && index > 0 && !change.deleted(path)
    }

    private func preview(_ file: FolderBody) {
        guard let data = Data(base64Encoded: file.content) else { return }
        do {
            opened = try DownloadedFile.save(data, name: file.name)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func load() async {
        state.begin()
        do {
            async let past: FolderHistory? = try? model.get(UserAPI.path("projects", project, "folder", "history"), query: ["path": path])
            async let folder: FolderList? = try? model.get(UserAPI.path("projects", project, "folder"))
            let file: FolderBody = try await model.get(UserAPI.path("projects", project, "folder", "file"), query: ["path": path])
            changes = await past?.changes ?? []
            // The route that lists files says who may change them: web admins.
            canWrite = await folder?.canWrite == true
            state = .loaded(file)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func show(_ change: FolderChange) async {
        do {
            let result: FolderDiffText = try await model.get(UserAPI.path("projects", project, "folder", "diff"), query: ["id": change.id, "path": path])
            let text = result.diff ?? ""
            diff = FolderDiff(id: change.id, text: (text.isBlank ? "No text to compare." : text) + (result.clipped == true ? "\n…" : ""))
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func act(_ action: String, _ body: [String: Any], leaving: Bool) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "folder", action), body: body) as JSONValue
            if leaving { dismiss() } else { await load() }
        } catch {
            self.error = error.localizedDescription
        }
    }
}
