import SwiftUI

/// A question about a pull request. The answer stays on this screen: it is
/// private to the person who asked and never reaches GitHub.
struct PRAskView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let owner: String
    let repo: String
    let number: Int
    @State private var run: LiveRun?
    @State private var question = ""
    @State private var modelName = ""
    @State private var sending = false
    @State private var error: String?

    var body: some View {
        List {
            ForEach(run?.turns ?? []) { turn in
                VStack(alignment: .leading, spacing: 6) {
                    if let prompt = turn.prompt, !prompt.isEmpty {
                        ChatBubble(text: prompt)
                    }
                    if let response = turn.response, !response.isEmpty { MarkdownText(response) }
                    if let failure = turn.error, !failure.isEmpty { Text(failure).foregroundStyle(.red) }
                }
            }
            if let run, run.busy { LiveRunView(run: run) }
            if run?.sessionId == nil {
                Section {
                    if model.gates?.canShip(project) == true {
                        ModelPicker(project: project, kind: .ask, selection: $modelName)
                    }
                } footer: {
                    Text("Read-only. The answer stays on this screen and is not posted to GitHub.")
                }
            }
            if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
        }
        .safeAreaBar(edge: .bottom, spacing: 0) {
            Composer(placeholder: "Ask about this PR…", text: $question, sending: sending) { Task { await ask() } }
        }
        .toolbar(.hidden, for: .tabBar)
        .clearsFloatingTabBar()
        .navigationTitle("Ask about #\(number)")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: run?.busy) {
            repeat {
                await load()
                try? await Task.sleep(for: .seconds(2))
            } while !Task.isCancelled && run?.busy == true
        }
    }

    private func load() async {
        if let next: LiveRun = try? await model.get(UserAPI.path("prs", owner, repo, String(number), "ask")) {
            run = next
        }
    }

    private func ask() async {
        sending = true
        defer { sending = false }
        do {
            var body: [String: Any] = ["prompt": question]
            if !modelName.isEmpty { body["model"] = modelName }
            _ = try await model.post(UserAPI.path("prs", owner, repo, String(number), "ask"), body: body) as StartResult
            question = ""
            error = nil
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
