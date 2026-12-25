import QuickLook
import SafariServices
import SwiftUI

// MARK: Refresh

private struct AutoRefresh: ViewModifier {
    @Environment(\.scenePhase) private var scenePhase
    let seconds: Double
    let action: () async -> Void

    func body(content: Content) -> some View {
        content.task(id: scenePhase) {
            guard scenePhase == .active else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(seconds))
                if Task.isCancelled { return }
                await action()
            }
        }
    }
}

extension View {
    /// Repeats a silent reload while the screen is visible and the app is in
    /// front. The web gets the same effect from its event stream.
    func autoRefresh(every seconds: Double, _ action: @escaping () async -> Void) -> some View {
        modifier(AutoRefresh(seconds: seconds, action: action))
    }
}

// MARK: Downloads

enum DownloadedFile {
    /// Writes the bytes to a folder of their own, so two files with one name do
    /// not replace each other. The name comes from the server and may not climb
    /// out of that folder.
    static func save(_ data: Data, name: String) throws -> URL {
        let folder = FileManager.default.temporaryDirectory
            .appendingPathComponent("downloads", isDirectory: true)
            .appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let url = folder.appendingPathComponent(safeName(name))
        try data.write(to: url)
        return url
    }

    static func safeName(_ name: String) -> String {
        let last = name.split(whereSeparator: { $0 == "/" || $0 == "\\" || $0 == "\0" }).last.map(String.init) ?? ""
        return last.isEmpty || last == "." || last == ".." ? "download" : last
    }
}

// MARK: Models

struct ModelCatalog: Decodable, Hashable {
    struct Group: Decodable, Hashable, Identifiable {
        var agent: String
        var label: String
        var models: [Choice]
        var id: String { agent }
    }
    struct Choice: Decodable, Hashable, Identifiable {
        var value: String
        var label: String
        var limits: String?
        var id: String { value }
    }
    struct Default: Decodable, Hashable {
        var label: String?
        var limits: String?
    }
    var groups: [Group]
    var defaults: [String: Default]?

    func limits(for value: String, kind: ModelPicker.Kind) -> String {
        if value.isEmpty { return defaults?[kind.rawValue]?.limits ?? "" }
        return groups.flatMap(\.models).first { $0.value == value }?.limits ?? ""
    }

    func defaultLabel(_ kind: ModelPicker.Kind) -> String {
        let label = defaults?[kind.rawValue]?.label ?? ""
        return label.isEmpty ? "Default" : "Default (\(label))"
    }
}

/// The web's model dropdown. A host without the models route gets the free text
/// field instead.
struct ModelPicker: View {
    enum Kind: String { case task, review, ask }

    @Environment(AppModel.self) private var model
    let project: String
    var kind: Kind = .task
    @Binding var selection: String
    @State private var catalog: ModelCatalog?
    @State private var unavailable = false

    var body: some View {
        Group {
            if let catalog {
                Picker("Model", selection: $selection) {
                    Text(catalog.defaultLabel(kind)).tag("")
                    ForEach(catalog.groups) { group in
                        Section(group.label) {
                            ForEach(group.models) { Text($0.label).tag($0.value) }
                        }
                    }
                }
                let limits = catalog.limits(for: selection, kind: kind)
                if !limits.isEmpty {
                    Text(limits).font(.caption).foregroundStyle(.secondary)
                }
            } else if unavailable {
                TextField("Model (optional)", text: $selection)
                    .textInputAutocapitalization(.never)
            } else {
                LabeledContent("Model") { ProgressView() }
            }
        }
        .task(id: project) {
            do {
                catalog = try await model.get(UserAPI.path("projects", project, "models"))
            } catch {
                if !DiffFileLoad.isCancellation(error) { unavailable = true }
            }
        }
    }
}

// MARK: Branch targets

/// Picks one allowed branch. `nil` targets mean an older host that does not
/// send the list, so the branch is typed.
struct TargetPicker: View {
    let targets: [String]?
    @Binding var selection: String

    var body: some View {
        if let targets {
            if targets.isEmpty {
                Text("No target branches").font(.caption).foregroundStyle(.secondary)
            } else {
                Picker("Target branch", selection: $selection) {
                    Text("Choose").tag("")
                    ForEach(targets, id: \.self) { Text($0).tag($0) }
                }
            }
        } else {
            TextField("Target branch", text: $selection)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
        }
    }
}

// MARK: Live run

struct LiveRun: Decodable, Hashable {
    var sessionId: String?
    var running: Bool?
    var queueLen: Int?
    var elapsed: String?
    var activity: String?
    var prompt: String?
    var liveText: String?
    var turns: [Turn]?

    var busy: Bool { running == true || (queueLen ?? 0) > 0 }
}

struct LiveRunView: View {
    let run: LiveRun

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            MetaRow {
                StatusChip(text: run.running == true ? "running" : "queued")
                if let elapsed = run.elapsed, !elapsed.isEmpty {
                    Text(elapsed).font(.caption).foregroundStyle(.secondary)
                }
                if let queue = run.queueLen, queue > 0 {
                    Text("\(queue) queued").font(.caption).foregroundStyle(.secondary)
                }
            }
            if let activity = run.activity, !activity.isEmpty {
                Text(activity).font(.caption).foregroundStyle(.secondary)
            }
            if let prompt = run.prompt, !prompt.isEmpty {
                Text(prompt).font(.subheadline).lineLimit(6)
            }
            if let live = run.liveText, !live.isEmpty {
                MarkdownText(live)
            }
        }
    }
}

// MARK: Host pages

struct WebPage: Identifiable {
    let url: URL
    var id: URL { url }
}

/// A page of the host that needs a real web sign-in, shown without leaving the
/// app. The app cannot read the page and does not hand it the login token.
struct InAppBrowser: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController {
        SFSafariViewController(url: url)
    }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}
