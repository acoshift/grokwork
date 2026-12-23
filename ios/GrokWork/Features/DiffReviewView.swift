import SwiftUI

enum DiffKind: Hashable {
    case session(String)
    case pr(String, String, Int)
    case commit(String, String)
}

struct DiffReviewView: View {
    @Environment(AppModel.self) private var model
    let kind: DiffKind
    @State private var state: LoadState<DiffIndex> = .idle
    @State private var opened: Set<String> = []

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { index in
            List {
                ForEach(index.files) { file in
                    VStack(alignment: .leading, spacing: 8) {
                        Button {
                            if opened.contains(file.path) {
                                opened.remove(file.path)
                            } else {
                                opened.insert(file.path)
                            }
                        } label: {
                            HStack {
                                Text(file.path).font(.subheadline.monospaced())
                                if file.generated == true {
                                    Text("generated")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                                Spacer()
                                Text("+\(file.adds ?? 0) −\(file.dels ?? 0)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        if file.gated && !opened.contains(file.path) {
                            Text(gateReason(file))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if opened.contains(file.path) {
                            DiffFilePane(kind: kind, path: file.path, oldPath: file.oldPath)
                        }
                    }
                }
                Color.clear
                    .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                    .accessibilityHidden(true)
            }
        }
        .navigationTitle("Diff")
        .task { await load() }
    }

    private func gateReason(_ file: DiffFile) -> String {
        if file.generated == true { return "Generated file — tap to load" }
        if file.binary == true { return "Binary file — tap to load" }
        if file.status == "deleted" || file.status == "D" { return "Deleted file — tap to load" }
        if file.changed > 500 { return "Large file — tap to load" }
        return "Generated file — tap to load"
    }

    private func load() async {
        state = .loading
        do {
            let index: DiffIndex
            switch kind {
            case .session(let id):
                index = try await model.get(UserAPI.path("sessions", id, "diff"))
            case .pr(let o, let r, let n):
                index = try await model.get(UserAPI.path("prs", o, r, String(n), "diff"))
            case .commit(let p, let sha):
                index = try await model.get(UserAPI.path("projects", p, "commits", sha, "diff"))
            }
            opened = Set(index.files.filter { !$0.gated }.map(\.path))
            state = .loaded(index)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct DiffFilePane: View {
    @Environment(AppModel.self) private var model
    let kind: DiffKind
    let path: String
    let oldPath: String?
    @State private var bodyText: DiffFileBody?
    @State private var error: String?

    var body: some View {
        Group {
            if let error {
                Text(error).foregroundStyle(.red)
            } else if let bodyText {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array((bodyText.hunks ?? []).enumerated()), id: \.offset) { _, hunk in
                        Text(hunk.header ?? "")
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                        ForEach(Array((hunk.lines ?? []).enumerated()), id: \.offset) { _, line in
                            Text(line.text ?? "")
                                .font(.caption.monospaced())
                                .foregroundStyle(color(line.kind))
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                    if bodyText.truncated == true {
                        Text("Truncated").font(.caption).foregroundStyle(.secondary)
                    }
                }
                .padding(8)
                .background(Theme.card)
                .accessibilityElement(children: .contain)
            } else {
                ProgressView()
            }
        }
        .task { await load() }
    }

    private func color(_ kind: String?) -> Color {
        switch kind {
        case "add": return .green
        case "del": return .red
        default: return .primary
        }
    }

    private func load() async {
        do {
            var query = ["path": path]
            if let oldPath { query["old"] = oldPath }
            switch kind {
            case .session(let id):
                bodyText = try await model.get(UserAPI.path("sessions", id, "diff"), query: query)
            case .pr(let o, let r, let n):
                bodyText = try await model.get(UserAPI.path("prs", o, r, String(n), "diff"), query: query)
            case .commit(let p, let sha):
                bodyText = try await model.get(UserAPI.path("projects", p, "commits", sha, "diff"), query: query)
            }
        } catch {
            self.error = error.localizedDescription
        }
    }
}
