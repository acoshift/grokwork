import SwiftUI

enum DiffKind: Hashable {
    case session(String)
    case pr(String, String, Int)
    case commit(String, String, String, String)
}

struct DiffReviewView: View {
    @Environment(AppModel.self) private var model
    let kind: DiffKind
    @State private var state: LoadState<DiffIndex> = .idle
    @State private var opened: Set<String> = []
    @State private var viewed: Set<String> = []
    @State private var filter = ""

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { index in
            List {
                ForEach(DiffViewed.filtered(index.files, by: filter)) { file in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(spacing: 12) {
                            Button {
                                if opened.contains(file.path) {
                                    opened.remove(file.path)
                                } else {
                                    opened.insert(file.path)
                                }
                            } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: "chevron.right")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(.tertiary)
                                        .rotationEffect(.degrees(opened.contains(file.path) ? 90 : 0))
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(file.path.split(separator: "/").last.map(String.init) ?? file.path)
                                            .foregroundStyle(isViewed(file) ? .secondary : .primary)
                                        Text(file.path)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                            .truncationMode(.head)
                                    }
                                    Spacer(minLength: 4)
                                    if file.generated == true { StatusChip(text: "generated") }
                                    Text("\(Text("+\(file.adds ?? 0)").foregroundStyle(.green)) \(Text("−\(file.dels ?? 0)").foregroundStyle(.red))")
                                        .font(.caption.monospacedDigit())
                                }
                                .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            Button {
                                toggleViewed(file)
                            } label: {
                                Image(systemName: isViewed(file) ? "checkmark.circle.fill" : "circle")
                                    .font(.title3)
                                    .foregroundStyle(isViewed(file) ? Color.green : Color(.tertiaryLabel))
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(isViewed(file) ? "Mark \(file.path) not viewed" : "Mark \(file.path) viewed")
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
            }
            .listStyle(.plain)
            .overlay {
                if index.files.isEmpty {
                    ContentUnavailableView("No changes", systemImage: "plus.forwardslash.minus")
                } else if DiffViewed.filtered(index.files, by: filter).isEmpty {
                    ContentUnavailableView.search(text: filter)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Changes")
        .navigationSubtitle(viewedSummary)
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $filter, prompt: "Filter files")
        .textInputAutocapitalization(.never)
        .autocorrectionDisabled()
        .task { await load() }
    }

    private var viewedSummary: String {
        guard case .loaded(let index) = state, !index.files.isEmpty else { return "" }
        return "\(index.files.filter(isViewed).count) of \(index.files.count) viewed"
    }

    private func isViewed(_ file: DiffFile) -> Bool {
        viewed.contains(DiffViewed.mark(file))
    }

    private func toggleViewed(_ file: DiffFile) {
        let mark = DiffViewed.mark(file)
        if viewed.remove(mark) == nil {
            viewed.insert(mark)
            opened.remove(file.path)
        } else {
            opened.insert(file.path)
        }
        DiffViewed.save(viewed, for: kind)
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
            case .commit(let p, let sha, let owner, let repo):
                index = try await model.get(UserAPI.path("projects", p, "commits", sha, "diff"), query: RepoQuery.build(owner: owner, repo: repo))
            }
            viewed = DiffViewed.load(kind)
            opened = Set(index.files.filter { !$0.gated && !isViewed($0) }.map(\.path))
            state = .loaded(index)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

enum DiffFileLoad {
    /// A cancelled file request is not a load failure and must not stick as
    /// a red "cancelled" label after the row leaves the screen.
    static func isCancellation(_ error: Error) -> Bool {
        if error is CancellationError { return true }
        if let url = error as? URLError, url.code == .cancelled { return true }
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled { return true }
        if case APIClientError.transport(let message) = error {
            let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            return trimmed == "cancelled" || trimmed == "canceled"
        }
        return false
    }
}

struct DiffFilePane: View {
    @Environment(AppModel.self) private var model
    let kind: DiffKind
    let path: String
    let oldPath: String?
    @State private var bodyText: DiffFileBody?
    @State private var error: String?
    @State private var inFlight = false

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
                        ForEach(Array(hunk.numbered.enumerated()), id: \.offset) { _, line in
                            HStack(alignment: .firstTextBaseline, spacing: 6) {
                                Text(line.old.map(String.init) ?? "")
                                    .frame(width: 34, alignment: .trailing)
                                    .foregroundStyle(.tertiary)
                                Text(line.new.map(String.init) ?? "")
                                    .frame(width: 34, alignment: .trailing)
                                    .foregroundStyle(.tertiary)
                                Text(line.text ?? "")
                                    .foregroundStyle(color(line.kind))
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .font(.caption2.monospaced())
                        }
                    }
                    if bodyText.truncated == true {
                        Text("Truncated").font(.caption).foregroundStyle(.secondary)
                    }
                }
                .padding(8)
                .background(Theme.card, in: .rect(cornerRadius: 10))
                .accessibilityElement(children: .contain)
            } else {
                ProgressView()
            }
        }
        .onAppear { startLoadIfNeeded() }
    }

    private func color(_ kind: String?) -> Color {
        switch kind {
        case "add": return .green
        case "del": return .red
        default: return .primary
        }
    }

    private func startLoadIfNeeded() {
        guard bodyText == nil, error == nil, !inFlight else { return }
        inFlight = true
        Task {
            await load()
            inFlight = false
        }
    }

    private func load() async {
        do {
            var query = ["path": path]
            if let oldPath { query["old"] = oldPath }
            let loaded: DiffFileBody
            switch kind {
            case .session(let id):
                loaded = try await model.get(UserAPI.path("sessions", id, "diff"), query: query)
            case .pr(let o, let r, let n):
                loaded = try await model.get(UserAPI.path("prs", o, r, String(n), "diff"), query: query)
            case .commit(let p, let sha, let owner, let repo):
                for (key, value) in RepoQuery.build(owner: owner, repo: repo) { query[key] = value }
                loaded = try await model.get(UserAPI.path("projects", p, "commits", sha, "diff"), query: query)
            }
            bodyText = loaded
            error = nil
        } catch {
            if DiffFileLoad.isCancellation(error) || Task.isCancelled {
                return
            }
            self.error = error.localizedDescription
        }
    }
}

/// Files marked viewed, kept on this phone only. A mark carries the file's
/// change counts, so a file that changed again shows as not viewed.
enum DiffViewed {
    static func mark(_ file: DiffFile) -> String {
        "\(file.path)|\(file.adds ?? 0)|\(file.dels ?? 0)"
    }

    static func key(_ kind: DiffKind) -> String {
        switch kind {
        case .session(let id): return "gw-viewed:session:\(id)"
        case .pr(let owner, let repo, let number): return "gw-viewed:pr:\(owner)/\(repo)#\(number)"
        case .commit(_, let sha, _, _): return "gw-viewed:commit:\(sha)"
        }
    }

    static func load(_ kind: DiffKind, from store: UserDefaults = .standard) -> Set<String> {
        Set(store.stringArray(forKey: key(kind)) ?? [])
    }

    static func save(_ marks: Set<String>, for kind: DiffKind, in store: UserDefaults = .standard) {
        if marks.isEmpty {
            store.removeObject(forKey: key(kind))
        } else {
            store.set(marks.sorted(), forKey: key(kind))
        }
    }

    static func filtered(_ files: [DiffFile], by text: String) -> [DiffFile] {
        let needle = text.trimmingCharacters(in: .whitespaces)
        return needle.isEmpty ? files : files.filter { $0.path.localizedCaseInsensitiveContains(needle) }
    }
}

extension DiffHunk {
    /// Lines with old and new numbers counted from the hunk header. A live PR
    /// diff sends lines without them.
    var numbered: [DiffLine] {
        let starts = (header ?? "").split(separator: " ").dropFirst().prefix(2).map { part in
            Int(part.dropFirst().prefix { $0 != "," })
        }
        guard (header ?? "").hasPrefix("@@"), starts.count == 2, var old = starts[0], var new = starts[1] else {
            return lines ?? []
        }
        return (lines ?? []).map { line in
            var line = line
            line.old = nil
            line.new = nil
            switch line.kind {
            case "add":
                line.new = new
                new += 1
            case "del":
                line.old = old
                old += 1
            case "meta":
                break
            default:
                line.old = old
                line.new = new
                old += 1
                new += 1
            }
            return line
        }
    }
}

enum CodeColor {
    static func text(_ rows: [[[String]]]) -> AttributedString {
        var out = AttributedString()
        for (index, row) in rows.enumerated() {
            if index > 0 { out += AttributedString("\n") }
            for token in row where token.count == 2 {
                var part = AttributedString(token[1])
                part.foregroundColor = color(token[0])
                out += part
            }
        }
        return out
    }

    private static func color(_ name: String) -> Color? {
        switch name {
        case "kw": return .purple
        case "str": return .green
        case "com": return .secondary
        case "num": return .orange
        case "typ": return .teal
        default: return nil
        }
    }
}
