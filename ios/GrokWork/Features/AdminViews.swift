import SwiftUI

struct ConfigView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<ConfigSnapshot> = .idle
    @State private var tokens: APITokenList?
    @State private var minted: String?
    @State private var label = ""
    @State private var maxTurns = ""
    @State private var timeoutMs = ""
    @State private var userMCP = false
    @State private var agent = ""
    @State private var modelName = ""
    @State private var notify = "errors"
    @State private var newProject = ""
    @State private var newProjectPath = ""
    @State private var removeProject = ""
    @State private var guild = ""
    @State private var message: String?

    var body: some View {
        Group {
            if model.gates?.isAdmin != true {
                ContentUnavailableView("Admin only", systemImage: "lock")
            } else {
                LoadBox(state: state, retry: { Task { await load() } }) { snap in
                    Form {
                        Section("Host") {
                            LabeledContent("Agent", value: snap.agent ?? "—")
                            LabeledContent("Model", value: snap.model ?? "—")
                            LabeledContent("Notify", value: snap.notifyOnDone ?? "—")
                            LabeledContent("Public URL", value: snap.webPublicBaseURL ?? "—")
                            TextField("Max turns", text: $maxTurns)
                            TextField("Timeout ms", text: $timeoutMs)
                            Button("Save run limits") { Task { await saveRun() } }
                            Toggle("User MCP", isOn: $userMCP)
                            Button("Save user MCP") { Task { await saveUserMCP() } }
                            TextField("Agent", text: $agent)
                            TextField("Model", text: $modelName)
                            Button("Save agent") { Task { await saveAgent() } }
                            TextField("Notify on done", text: $notify)
                            Button("Save notify") { Task { await saveNotify() } }
                            TextField("Discord guild id", text: $guild)
                            Button("Save guild") { Task { await saveGuild() } }
                        }
                        Section("Projects") {
                            ForEach(snap.projects ?? [], id: \.self) { project in
                                if let name = project["name"]?.string {
                                    NavigationLink(name, value: Route.configProject(name))
                                }
                            }
                            TextField("New project name", text: $newProject)
                            TextField("Checkout path", text: $newProjectPath)
                            Button("Add project") { Task { await addProject() } }
                            TextField("Remove project", text: $removeProject)
                            ConfirmButton(title: "Remove project", message: "Remove this project from grokwork?") {
                                Task { await deleteProject() }
                            }
                        }
                        Section("API tokens") {
                            ForEach(tokens?.tokens ?? []) { token in
                                HStack {
                                    Text(token.label ?? token.id)
                                    Spacer()
                                    ConfirmButton(title: "Revoke", message: "Revoke this machine token?") {
                                        Task { await revoke(token.id) }
                                    }
                                }
                            }
                            TextField("Label", text: $label)
                            Button("Mint token") { Task { await mint() } }
                            if let minted {
                                Text(minted).font(.footnote.monospaced()).textSelection(.enabled)
                                Text("Copy this secret now. It is shown once.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        if let message { Text(message).foregroundStyle(.secondary) }
                    }
                }
            }
        }
        .navigationTitle("Config")
        .task { await load() }
    }

    private func load() async {
        guard model.gates?.isAdmin == true else { return }
        state = .loading
        do {
            let snap: ConfigSnapshot = try await model.get(UserAPI.path("config"))
            userMCP = snap.userMCPEnabled ?? false
            agent = snap.agent ?? ""
            modelName = snap.model ?? ""
            notify = snap.notifyOnDone ?? "errors"
            state = .loaded(snap)
            tokens = try? await model.get(UserAPI.path("config", "api-tokens"))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func saveRun() async {
        var body: [String: Any] = [:]
        if let n = Int(maxTurns) { body["maxTurns"] = n }
        if let n = Int(timeoutMs) { body["timeoutMs"] = n }
        _ = try? await model.post(UserAPI.path("config", "run"), body: body) as OKResponse
        await load()
    }

    private func saveUserMCP() async {
        _ = try? await model.post(UserAPI.path("config", "user-mcp"), body: ["enabled": userMCP]) as OKResponse
        await load()
    }

    private func saveAgent() async {
        _ = try? await model.post(UserAPI.path("config", "agent"), body: ["agent": agent, "model": modelName]) as OKResponse
        await load()
    }

    private func saveNotify() async {
        _ = try? await model.post(UserAPI.path("config", "notify"), body: ["notifyOnDone": notify]) as OKResponse
        await load()
    }

    private func saveGuild() async {
        _ = try? await model.post(UserAPI.path("config", "guild"), body: ["discordGuildId": guild]) as OKResponse
        await load()
    }

    private func addProject() async {
        _ = try? await model.post(UserAPI.path("config", "project-add"), body: ["name": newProject, "path": newProjectPath]) as OKResponse
        await load()
    }

    private func deleteProject() async {
        _ = try? await model.post(UserAPI.path("config", "project-remove"), body: ["name": removeProject]) as OKResponse
        await load()
    }

    private func mint() async {
        do {
            let result: APITokenMint = try await model.post(UserAPI.path("config", "api-tokens"), body: ["label": label])
            minted = result.secret ?? result.token
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func revoke(_ id: String) async {
        _ = try? await model.post(UserAPI.path("config", "api-tokens", "revoke"), body: ["id": id]) as OKResponse
        await load()
    }
}

struct ConfigProjectView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<JSONValue> = .idle
    @State private var memberId = ""
    @State private var teamKey = ""
    @State private var teamLabel = ""
    @State private var teamCaps = "builder"
    @State private var channelId = ""
    @State private var defaultMode = ""
    @State private var caseKey = ""
    @State private var primaryBranch = ""
    @State private var cherryTargets = ""
    @State private var disabled = false
    @State private var direct = false
    @State private var safeTeam = false
    @State private var message: String?
    @State private var githubRepo = ""
    @State private var linearEnabled = false
    @State private var linearTeam = ""
    @State private var linearKey = ""
    @State private var clickUpEnabled = false
    @State private var clickUpKey = ""
    @State private var figmaEnabled = false
    @State private var figmaKey = ""
    @State private var fetchMinutes = ""
    @State private var agentMCP = false
    @State private var deployEnabled = false
    @State private var slaSeverity = "high"
    @State private var slaFirst = ""
    @State private var slaResolve = ""
    @State private var capUser = ""
    @State private var capTemplate = "builder"

    var body: some View {
        Group {
            if model.gates?.isAdmin != true {
                ContentUnavailableView("Admin only", systemImage: "lock")
            } else {
                LoadBox(state: state, retry: { Task { await load() } }) { snap in
                    Form {
                        Section("Current") {
                            Text(snap.display).font(.footnote.monospaced())
                        }
                        Section("Members") {
                            TextField("Actor id", text: $memberId)
                            Button("Add member") { Task { await post("project-members-add", ["id": memberId]) } }
                            Button("Remove member") { Task { await post("project-members-remove", ["id": memberId]) } }
                            TextField("Capability user id", text: $capUser)
                            TextField("Capability template", text: $capTemplate)
                            Button("Set capability") { Task { await post("project-capability-user", ["id": capUser, "template": capTemplate]) } }
                            Button("Remove capability") { Task { await post("project-capability-user-remove", ["id": capUser]) } }
                        }
                        Section("Teams") {
                            TextField("Team key", text: $teamKey)
                            TextField("Label", text: $teamLabel)
                            TextField("Capabilities", text: $teamCaps)
                            Button("Save team") { Task { await post("project-team-set", ["key": teamKey, "label": teamLabel, "capabilities": teamCaps]) } }
                            Button("Add team member") { Task { await post("project-team-member-add", ["key": teamKey, "id": memberId]) } }
                            Button("Remove team member") { Task { await post("project-team-member-remove", ["key": teamKey, "id": memberId]) } }
                            ConfirmButton(title: "Remove team", message: "Remove this team and every grant it carried?") {
                                Task { await post("project-team-remove", ["key": teamKey]) }
                            }
                        }
                        Section("Workflow") {
                            Toggle("Disabled", isOn: $disabled)
                            Button("Save disabled") { Task { await post("project-disabled", ["disabled": disabled]) } }
                            Toggle("Direct to primary", isOn: $direct)
                            Button("Save ship mode") { Task { await post("project-ship", ["directToPrimary": direct]) } }
                            Toggle("Safe team", isOn: $safeTeam)
                            Button("Save safe team") { Task { await post("project-safe-team", ["safeTeamMode": safeTeam]) } }
                            TextField("Default mode", text: $defaultMode)
                            Button("Save mode") { Task { await post("project-mode", ["defaultMode": defaultMode]) } }
                            TextField("Case key prefix", text: $caseKey)
                            Button("Save case key") { Task { await post("project-case-key", ["caseKey": caseKey]) } }
                            TextField("Primary branch", text: $primaryBranch)
                            Button("Save primary branch") { Task { await post("project-primary-branch", ["primaryBranch": primaryBranch]) } }
                            TextField("Cherry-pick targets", text: $cherryTargets)
                            Button("Save cherry-pick targets") {
                                Task {
                                    let targets = cherryTargets.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
                                    await post("project-cherry-pick-targets", ["targets": targets])
                                }
                            }
                        }
                        Section("Channel") {
                            TextField("Discord channel id", text: $channelId)
                            Button("Map channel") { Task { await postGlobal("channel-add", ["channelId": channelId, "project": project]) } }
                            Button("Remove channel") { Task { await postGlobal("channel-remove", ["channelId": channelId]) } }
                        }
                        Section("Integrations") {
                            Text("Secrets never round-trip. Leave a secret field empty to keep the current value.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            TextField("GitHub owner/repo", text: $githubRepo)
                            Button("Save GitHub") {
                                Task {
                                    let parts = githubRepo.split(separator: "/").map(String.init)
                                    guard parts.count == 2 else { return }
                                    await post("project-github", ["repos": [["owner": parts[0], "repo": parts[1]]]])
                                }
                            }
                            Toggle("Linear enabled", isOn: $linearEnabled)
                            TextField("Linear team key", text: $linearTeam)
                            SecureField("Linear API key", text: $linearKey)
                            Button("Save Linear") { Task { await post("project-linear", ["enabled": linearEnabled, "teamKey": linearTeam, "apiKey": linearKey]) } }
                            Toggle("ClickUp enabled", isOn: $clickUpEnabled)
                            SecureField("ClickUp API key", text: $clickUpKey)
                            Button("Save ClickUp") { Task { await post("project-clickup", ["enabled": clickUpEnabled, "apiKey": clickUpKey]) } }
                            Toggle("Figma enabled", isOn: $figmaEnabled)
                            SecureField("Figma API key", text: $figmaKey)
                            Button("Save Figma") { Task { await post("project-figma", ["enabled": figmaEnabled, "apiKey": figmaKey]) } }
                            TextField("Fetch interval minutes", text: $fetchMinutes)
                            Button("Save fetch") { Task { await post("project-fetch", ["repoFetchIntervalMinutes": Int(fetchMinutes) ?? 0]) } }
                            Toggle("Agent MCP always", isOn: $agentMCP)
                            Button("Save agent MCP") { Task { await post("project-agent-mcp", ["enabled": agentMCP]) } }
                            Toggle("Deploy enabled", isOn: $deployEnabled)
                            Button("Save deploy") { Task { await post("project-deploy-enabled", ["enabled": deployEnabled]) } }
                            TextField("SLA severity", text: $slaSeverity)
                            TextField("First response minutes", text: $slaFirst)
                            TextField("Resolution minutes", text: $slaResolve)
                            Button("Save SLA") {
                                Task {
                                    await post("project-sla", ["sla": [slaSeverity: [
                                        "firstResponseMinutes": Int(slaFirst) ?? 0,
                                        "resolutionMinutes": Int(slaResolve) ?? 0,
                                    ]]])
                                }
                            }
                            Button("Save verify") { Task { await post("project-verify", [:]) } }
                        }
                        if let message { Text(message) }
                    }
                }
            }
        }
        .navigationTitle(project)
        .task { await load() }
    }

    private func load() async {
        guard model.gates?.isAdmin == true else { return }
        state = .loading
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            let snap = try await client.getJSON(UserAPI.path("config"), query: ["project": project])
            if let item = snap["projects"]?.array?.first {
                disabled = item["disabled"]?.bool ?? false
                direct = item["directToPrimary"]?.bool ?? false
                safeTeam = item["safeTeamMode"]?.bool ?? false
                defaultMode = item["defaultMode"]?.string ?? ""
                caseKey = item["caseKey"]?.string ?? ""
                primaryBranch = item["primaryBranch"]?.string ?? ""
            }
            state = .loaded(snap)
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func post(_ suffix: String, _ body: [String: Any]) async {
        var payload = body
        payload["project"] = project
        do {
            _ = try await model.post(UserAPI.path("config", suffix), body: payload) as OKResponse
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func postGlobal(_ suffix: String, _ body: [String: Any]) async {
        do {
            _ = try await model.post(UserAPI.path("config", suffix), body: body) as OKResponse
            await load()
        } catch {
            message = error.localizedDescription
        }
    }
}
