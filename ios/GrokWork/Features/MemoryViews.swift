import SwiftUI

/// Notes that agents keep for later sessions on a project.
struct MemoryView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var trash = false
    @State private var query = ""
    @State private var adding = false
    @State private var state: LoadState<NoteList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            let notes = list.notes.filter { query.isBlank || "\($0.name) \($0.description ?? "")".localizedCaseInsensitiveContains(query) }
            List {
                if list.enabled == false {
                    Label("Memory is off for this project, so agents do not see or change these notes.", systemImage: "pause.circle").foregroundStyle(.secondary)
                }
                ForEach(notes) { note in
                    NavigationLink(value: Route.note(project, note.name, note.deletedAt == nil ? nil : note.revision)) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(note.description?.isEmpty == false ? note.description ?? "" : note.name).lineLimit(3)
                            Text(FactLine.text(facts: [note.name, (note.deletedBy ?? note.updatedBy)?.label, (note.deletedAt ?? note.updatedAt).map { DisplayDate.text($0) }]))
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .overlay {
                if notes.isEmpty {
                    if query.isBlank {
                        ContentUnavailableView(trash ? "No deleted notes" : "No notes yet", systemImage: "brain",
                                               description: Text(trash ? "Deleted notes stay here for 30 days." : "Agents keep notes here for later sessions on this project."))
                    } else {
                        ContentUnavailableView.search(text: query)
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(trash ? "Deleted notes" : "Memory")
        .navigationSubtitle(project)
        .searchable(text: $query, prompt: "Filter notes")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: trash) { Toggle("Deleted notes", isOn: $trash) }
            }
            if model.gates?.canEditNotes(project) == true {
                ToolbarItem(placement: .topBarTrailing) { Button("New note", systemImage: "plus") { adding = true } }
            }
        }
        .sheet(isPresented: $adding) { NoteSheet(project: project, note: nil) { await load() } }
        .task(id: trash) { await load() }
        .autoRefresh(every: 20) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        let asked = trash
        do {
            let list: NoteList = try await model.get(UserAPI.path("projects", project, "memory"), query: asked ? ["trash": "true"] : [:])
            if asked == trash { state = .loaded(list) }
        } catch {
            if !silent, asked == trash, !DiffFileLoad.isCancellation(error) { state = .failed(error.localizedDescription) }
        }
    }
}

struct NoteView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let project: String
    let name: String
    /// The revision of a deleted note.
    let trashed: Int?
    @State private var state: LoadState<Note> = .idle
    @State private var editing = false
    @State private var confirmingDelete = false
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { note in
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    RecordHeader(title: note.description?.isEmpty == false ? note.description ?? "" : name, states: [note.deletedAt == nil ? nil : "deleted"], facts: [name])
                    MarkdownText(note.body ?? "")
                }
                Section {
                    change("Deleted by", note.deletedBy, note.deletedAt)
                    change("Changed by", note.updatedBy, note.updatedAt)
                    change("Written by", note.createdBy, note.createdAt)
                }
            }
            .toolbar {
                if model.gates?.canEditNotes(project) == true {
                    if trashed != nil {
                        ToolbarItem(placement: .topBarTrailing) { Button("Restore") { Task { await act("restore", note) } } }
                    } else {
                        ToolbarItem(placement: .topBarTrailing) { Button("Edit", systemImage: "pencil") { editing = true } }
                        ToolbarItem(placement: .topBarTrailing) { Button("Delete", systemImage: "trash", role: .destructive) { confirmingDelete = true } }
                    }
                }
            }
            .sheet(isPresented: $editing) { NoteSheet(project: project, note: note) { await load() } }
            .confirmationDialog("Delete this note?", isPresented: $confirmingDelete, titleVisibility: .visible) {
                Button("Delete", role: .destructive) { Task { await act("delete", note) } }
            } message: {
                Text("Agents stop seeing it. You can restore it for 30 days.")
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Note")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    @ViewBuilder
    private func change(_ label: String, _ by: NoteBy?, _ at: String?) -> some View {
        if let by, let at, !at.isEmpty {
            let text = "\(by.label), \(DisplayDate.text(at))"
            if let session = by.sessionId, !session.isEmpty {
                NavigationLink(value: Route.session(session)) { LabeledContent(label, value: text) }
            } else {
                LabeledContent(label, value: text)
            }
        }
    }

    private func load() async {
        state.begin()
        do {
            let query = trashed.map { ["trash": "true", "revision": String($0)] } ?? [:]
            state = .loaded(try await model.get(UserAPI.path("projects", project, "memory", name), query: query))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func act(_ action: String, _ note: Note) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "memory", name, action), body: ["revision": note.revision]) as JSONValue
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct NoteSheet: View {
    @Environment(AppModel.self) private var model
    let project: String
    let note: Note?
    let saved: () async -> Void
    @State private var name: String
    @State private var about: String
    @State private var text: String

    init(project: String, note: Note?, saved: @escaping () async -> Void) {
        self.project = project
        self.note = note
        self.saved = saved
        _name = State(initialValue: note?.name ?? "")
        _about = State(initialValue: note?.description ?? "")
        _text = State(initialValue: note?.body ?? "")
    }

    var body: some View {
        FormSheet(
            title: note == nil ? "New note" : "Edit note", confirm: "Save",
            note: "Every later session on this project can read it. Leave out secrets and customer data.",
            disabled: name.isBlank || about.isBlank || text.isBlank
        ) {
            var body: [String: Any] = ["description": about, "body": text]
            if let note { body["revision"] = note.revision }
            do {
                _ = try await model.post(UserAPI.path("projects", project, "memory", name.trimmingCharacters(in: .whitespacesAndNewlines)), body: body) as JSONValue
            } catch APIClientError.http(409, _) where note != nil {
                throw APIClientError.http(409, "This note changed while you were editing. Copy your text, close this, and edit the new version.")
            }
            await saved()
        } fields: {
            if note == nil {
                TextField("Name, such as test-database-setup", text: $name).textInputAutocapitalization(.never).autocorrectionDisabled()
            }
            TextField("About, in one line", text: $about, axis: .vertical)
            TextField("Note", text: $text, axis: .vertical).lineLimit(8...20)
        }
    }
}
