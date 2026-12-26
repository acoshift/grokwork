import QuickLook
import SwiftUI

/// Files of a project that are in none of its repositories.
struct FolderView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var query = ""
    @State private var importing = false
    @State private var replacing: AttachmentDraft?
    @State private var error: String?
    @State private var state: LoadState<FolderList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            let files = list.files.filter { query.isBlank || $0.path.localizedCaseInsensitiveContains(query) }
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    ForEach(files) { file in
                        NavigationLink(value: Route.folderFile(project, file.path)) {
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
                } footer: {
                    if list.truncated == true { Text("Showing the first \(list.files.count) files.") }
                }
            }
            .overlay {
                if files.isEmpty {
                    if query.isBlank {
                        ContentUnavailableView("No project files", systemImage: "doc.on.doc", description: Text("Files here are in none of the repositories, such as a design spec. Every session of this project can read them."))
                    } else {
                        ContentUnavailableView.search(text: query)
                    }
                }
            }
            .toolbar {
                if list.canWrite == true {
                    ToolbarItem(placement: .topBarTrailing) { Button("Upload", systemImage: "plus") { importing = true } }
                }
            }
            .fileImporter(isPresented: $importing, allowedContentTypes: [.item]) { result in
                guard case .success(let url) = result else { return }
                let (drafts, problem) = AttachmentImport.add([url], to: [])
                error = problem
                guard let draft = drafts.first else { return }
                if list.files.contains(where: { $0.path == draft.name }) {
                    replacing = draft
                } else {
                    Task { await upload(draft, overwrite: false) }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Project files")
        .navigationSubtitle(project)
        .searchable(text: $query, prompt: "Filter files")
        .confirmationDialog("Replace “\(replacing?.name ?? "")”?", isPresented: Binding(get: { replacing != nil }, set: { if !$0 { replacing = nil } }), titleVisibility: .visible, presenting: replacing) { draft in
            Button("Replace", role: .destructive) { Task { await upload(draft, overwrite: true) } }
        } message: { _ in
            Text("Sessions see the new file at once.")
        }
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        state.begin()
        do {
            state = .loaded(try await model.get(UserAPI.path("projects", project, "folder")))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func upload(_ draft: AttachmentDraft, overwrite: Bool) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "folder", "upload"), body: [
                "path": draft.name, "content": draft.data.base64EncodedString(), "overwrite": overwrite,
            ]) as JSONValue
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
        await load()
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
            let file: FolderBody = try await model.get(UserAPI.path("projects", project, "folder", "file"), query: ["path": path])
            changes = await past?.changes ?? []
            // The route that lists files says who may change them: web admins.
            canWrite = model.gates?.isAdmin == true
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
