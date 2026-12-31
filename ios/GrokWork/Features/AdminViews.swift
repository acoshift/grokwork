import SwiftUI

struct ConfigLabeledField: View {
    var title: String
    @Binding var text: String
    var secure = false
    var lines = 1

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title)
                .font(.caption)
                .foregroundStyle(.secondary)
            if secure {
                SecureField(title, text: $text)
                    .accessibilityLabel(title)
            } else {
                TextField(title, text: $text, axis: lines > 1 ? .vertical : .horizontal)
                    .lineLimit(lines > 1 ? lines : 1)
                    .accessibilityLabel(title)
            }
        }
    }
}

private func projectNameFromRemote(_ remote: String) -> String {
    var value = remote.trimmingCharacters(in: .whitespacesAndNewlines)
    while value.hasSuffix("/") { value.removeLast() }
    let last = value.split(whereSeparator: { $0 == "/" || $0 == ":" }).last.map(String.init) ?? ""
    var name = last.hasSuffix(".git") ? String(last.dropLast(4)) : last
    while name.hasPrefix(".") || name.hasPrefix("-") { name.removeFirst() }
    return name
}

private func githubAppCreateURL(owner: String) -> URL? {
    let trimmed = owner.trimmingCharacters(in: .whitespacesAndNewlines)
    let encoded = trimmed.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? trimmed
    let at = trimmed.isEmpty
        ? "https://github.com/settings/apps/new"
        : "https://github.com/organizations/\(encoded)/settings/apps/new"
    var parts = URLComponents(string: at)
    let name = String("Grok Work \(trimmed)".trimmingCharacters(in: .whitespaces).prefix(34))
    parts?.queryItems = [
        URLQueryItem(name: "name", value: name),
        URLQueryItem(name: "url", value: "https://github.com/acoshift/grokwork"),
        URLQueryItem(name: "public", value: "false"),
        URLQueryItem(name: "statuses", value: "write"),
    ]
    return parts?.url
}

struct ConfigView: View {
    @Environment(AppModel.self) private var model
    @State private var state: LoadState<ConfigSnapshot> = .idle
    @State private var tokens: APITokenList?
    @State private var minted: String?
    @State private var label = ""
    @State private var maxTurns = ""
    @State private var timeoutMs = ""
    @State private var maxConcurrentRuns = ""
    @State private var maxConcurrentRunsUser = ""
    @State private var apnsEnabled = false
    @State private var apnsTeamId = ""
    @State private var apnsKeyId = ""
    @State private var apnsBundleId = ""
    @State private var apnsSandbox = false
    @State private var apnsKeyFile = ""
    @State private var apnsKeyFileSet = false
    @State private var summarizeModel = ""
    @State private var reviewModel = ""
    @State private var askModel = ""
    @State private var quickReviewModel = ""
    @State private var userMCP = false
    @State private var modelName = ""
    @State private var notify = "errors"
    @State private var newProject = ""
    @State private var newProjectPath = ""
    @State private var newProjectRemote = ""
    @State private var newProjectBranch = ""
    @State private var newProjectCreateName = ""
    @State private var removeProject = ""
    @State private var githubAppId = ""
    @State private var githubAppKey = ""
    @State private var githubAppKeySet = false
    @State private var githubAppName = ""
    @State private var githubAppURL = ""
    @State private var githubAppPlaces: [JSONValue] = []
    @State private var githubAppChecked = false
    @State private var guild = ""
    @State private var userAPI = false
    @State private var disabledModels = ""
    @State private var worktreeDays = ""
    @State private var terminalDays = ""
    @State private var worktreeDir = ""
    @State private var worktreeDirLoaded = false
    @State private var boardDays = ""
    @State private var boardDigestChannel = ""
    @State private var boardDigestLoaded = false
    @State private var notifyLongMs = ""
    @State private var notifyLongLoaded = false
    @State private var autoFixCI = false
    @State private var autoFixCIMax = ""
    @State private var checksPaused = false
    @State private var checksMaxParallel = ""
    @State private var checksCPUs = ""
    @State private var checksCacheMaxGB = ""
    @State private var checksMinFreeGB = ""
    @State private var grokBin = ""
    @State private var grokBinLoaded = false
    @State private var claudeBin = ""
    @State private var claudeBinLoaded = false
    @State private var agyBin = ""
    @State private var agyBinLoaded = false
    @State private var projectAgentModel = ""
    @State private var autoLight = ""
    @State private var autoStandard = ""
    @State private var autoHard = ""
    @State private var autoClassifierModel = ""
    @State private var autoMaxUsedPercent = ""
    @State private var quickReviewBackupModels = ""
    @State private var reviewBackupModels = ""
    @State private var askBackupModels = ""
    @State private var summarizeBackupModels = ""
    @State private var storageBucket = ""
    @State private var storagePrefix = ""
    @State private var storageFolder = ""
    @State private var storageCredentials = ""
    @State private var storageCredentialsLoaded = false
    @State private var prLink = ""
    @State private var riskyGlobs = ""
    @State private var riskyUseDefault = false
    @State private var resume = false
    @State private var storageBackend = ""
    @State private var skills: SkillList?
    @State private var rateModel = ""
    @State private var rateInput = ""
    @State private var rateOutput = ""
    @State private var rateCacheRead = ""
    @State private var rateCacheWrite = ""
    @State private var draftRates: [String: ModelRate] = [:]
    @State private var message: String?

    var body: some View {
        Group {
            if model.gates?.isAdmin != true {
                ContentUnavailableView("Admin only", systemImage: "lock")
            } else {
                LoadBox(state: state, retry: { Task { await load() } }) { snap in
                    Form {
                        Section("Overview") {
                            LabeledContent("Model", value: snap.model ?? "—")
                            LabeledContent("Summarize model", value: snap.summarizeModel ?? "—")
                            LabeledContent("Review model", value: snap.reviewModel ?? "—")
                            LabeledContent("Ask model", value: snap.askModel ?? "—")
                            LabeledContent("Quick review model", value: snap.quickReviewModel ?? "—")
                            LabeledContent("Notify", value: snap.notifyOnDone ?? "—")
                            LabeledContent("Public URL", value: snap.webPublicBaseURL ?? "—")
                            LabeledContent("Max concurrent runs", value: snap.maxConcurrentRuns.map(String.init) ?? "—")
                            LabeledContent("Max concurrent runs per user", value: snap.maxConcurrentRunsUser.map(String.init) ?? "—")
                        }
                        Section("Run limits") {
                            ConfigLabeledField(title: "Max turns", text: $maxTurns)
                            ConfigLabeledField(title: "Timeout ms", text: $timeoutMs)
                            ConfigLabeledField(title: "Max concurrent runs (0 = unlimited)", text: $maxConcurrentRuns)
                            ConfigLabeledField(title: "Max concurrent runs per user (0 = unlimited)", text: $maxConcurrentRunsUser)
                            Button("Save run limits") { Task { await saveRun() } }
                                .accessibilityLabel("Save run limits")
                        }
                        Section("User MCP") {
                            Toggle("User MCP", isOn: $userMCP)
                            Button("Save user MCP") { Task { await saveUserMCP() } }
                        }
                        Section {
                            ConfigLabeledField(title: "Tasks", text: $modelName)
                            Text("Required. New sessions run on this model unless a person picks another, and it decides whether they use Grok, Claude, or Gemini. Auto picks a model for each session, by how hard the task is and how much of each plan is left.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            if modelName == "auto" {
                                ConfigLabeledField(title: "Auto: standard tasks", text: $autoStandard, lines: 3)
                                Text("Required. The first model whose plan has room is used. Work that Auto doesn’t judge, such as reviews with no model of their own, uses the first one.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                                ConfigLabeledField(title: "Auto: light tasks", text: $autoLight, lines: 3)
                                Text("Questions and small, obvious changes. Empty uses the standard models.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                                ConfigLabeledField(title: "Auto: hard tasks", text: $autoHard, lines: 3)
                                Text("Unclear causes, design, security, races, data migrations. Empty uses the standard models.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                                ConfigLabeledField(title: "Auto: model that judges the task", text: $autoClassifierModel)
                                Text("A small, fast one is enough. Default is the session titles model, then the first standard model, which are also its backups. If none answers, the task counts as standard.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                                ConfigLabeledField(title: "Auto: pass over a plan that is this full (%)", text: $autoMaxUsedPercent)
                                Text("If every plan is fuller, the one with the most left is used. Auto never goes past 100%, even if the plan can go on for extra money. It uses a Gemini model only while the Antigravity CLI reports plan limits.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                            }
                            ConfigLabeledField(title: "Quick reviews", text: $quickReviewModel)
                            Text("Looks at every pull request in projects that turn quick reviews on. Choose a small, fast, cheap one: it runs again on each new commit.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            ConfigLabeledField(title: "Quick reviews: backup", text: $quickReviewBackupModels, lines: 3)
                            Text("Used in this order while the model above is over its limit or its provider is down. The Tasks models are never used.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            ConfigLabeledField(title: "Deep reviews", text: $reviewModel)
                            Text("Reviews that a person starts, for code that must not go wrong. Choose a strong model with high effort.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            ConfigLabeledField(title: "Deep reviews: backup", text: $reviewBackupModels, lines: 3)
                            Text("Used in this order for new work while the model above is over its limit or its provider is down. The Tasks models come last.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            ConfigLabeledField(title: "Questions on a pull request", text: $askModel)
                            ConfigLabeledField(title: "Questions on a pull request: backup", text: $askBackupModels, lines: 3)
                            Text("Used in this order for new work while the model above is over its limit or its provider is down. The Tasks models come last. The review models come before those.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            ConfigLabeledField(title: "Project agent", text: $projectAgentModel)
                            if (snap.projectAgentRuns ?? "").hasPrefix("grok") {
                                Text("Chats run on Grok now. Grok can’t attach one tool server alone, so a chat also reaches every server in the host’s Grok login. A Claude model keeps chats to Grok Work’s own tools.")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                            }
                            ConfigLabeledField(title: "Session titles", text: $summarizeModel)
                            ConfigLabeledField(title: "Session titles: backup", text: $summarizeBackupModels, lines: 3)
                            Text("Used in this order for new work while the model above is over its limit or its provider is down. The Tasks models come last.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            ConfigLabeledField(title: "Grok program", text: $grokBin)
                            ConfigLabeledField(title: "Claude program", text: $claudeBin)
                            ConfigLabeledField(title: "Gemini program", text: $agyBin)
                            Text("The Antigravity CLI, agy. It uses the account and plan it is signed in to on this server, and everyone here shares them.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            Button("Save agent") { Task { await saveAgent() } }
                                .accessibilityLabel("Save agent and models")
                        } header: {
                            Text("Agent and models")
                        } footer: {
                            Text("A session keeps the agent and model it began with. The project agent’s chat is the exception: it moves on its next message.")
                        }
                        Section {
                            ForEach(snap.quotas ?? []) { quota in
                                VStack(alignment: .leading, spacing: 4) {
                                    HStack {
                                        Text(quota.title)
                                        Spacer()
                                        if let status = quota.status {
                                            Text(status).foregroundStyle(.red)
                                        }
                                    }
                                    ForEach(quotaLimitLines(quota), id: \.self) { line in
                                        Text(line).font(.footnote).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        } header: {
                            Text("Plan limits")
                        } footer: {
                            Text("Claude reports its limits as it runs. Grok is asked every 5 minutes while a model setting uses it, and Gemini while its CLI is installed and one of its models is on. Gemini has no limits to show when it is paid by use.")
                        }
                        Section("Notifications") {
                            Picker("Notify when done", selection: $notify) {
                                Text("Never").tag("never")
                                Text("Errors only").tag("errors")
                                Text("Always").tag("always")
                                Text("Long runs only").tag("long_only")
                            }
                            ConfigLabeledField(title: "Notify long threshold ms", text: $notifyLongMs)
                            Button("Save notify") { Task { await saveNotify() } }
                        }
                        Section("Discord") {
                            ConfigLabeledField(title: "Discord guild id", text: $guild)
                            Button("Save guild") { Task { await saveGuild() } }
                            if let invite = DiscordInvite.resolve(inviteURL: snap.inviteURL, clientId: snap.clientId, permissions: snap.invitePermissions) {
                                Text(invite.absoluteString)
                                    .font(.footnote.monospaced())
                                    .textSelection(.enabled)
                                if let clientId = snap.clientId, !clientId.isEmpty {
                                    LabeledContent("Client ID", value: clientId)
                                }
                                Link("Open / re-authorize", destination: invite)
                                    .accessibilityLabel("Open Discord bot invite or re-authorize")
                            } else {
                                Text(snap.inviteError?.isEmpty == false ? snap.inviteError! : "Config GET did not return a Discord invite URL.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        Section("User API") {
                            Toggle("User API", isOn: $userAPI)
                            Button("Save user API") { Task { await postHost("user-api", ["enabled": userAPI]) } }
                        }
                        Section("Disabled models") {
                            ConfigLabeledField(title: "Disabled models", text: $disabledModels)
                            Button("Save disabled models") {
                                Task {
                                    let models = disabledModels.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
                                    await postHost("models", ["disabled": models])
                                }
                            }
                        }
                        Section("Worktrees") {
                            ConfigLabeledField(title: "Worktree idle TTL days", text: $worktreeDays)
                            ConfigLabeledField(title: "Terminal session TTL days", text: $terminalDays)
                            ConfigLabeledField(title: "Worktree folder", text: $worktreeDir)
                            Button("Save worktrees") {
                                Task {
                                    await postHost("worktrees", ConfigFieldSave.worktrees(
                                        idleDays: Int(worktreeDays) ?? 0,
                                        terminalDays: Int(terminalDays) ?? 0,
                                        worktreeDir: worktreeDir,
                                        dirLoaded: worktreeDirLoaded
                                    ))
                                }
                            }
                        }
                        Section("Board") {
                            ConfigLabeledField(title: "Board stale days", text: $boardDays)
                            ConfigLabeledField(title: "Board digest channel", text: $boardDigestChannel)
                            Button("Save board") {
                                Task {
                                    await postHost("board", ConfigFieldSave.board(
                                        staleDays: Int(boardDays) ?? 0,
                                        digestChannel: boardDigestChannel,
                                        channelLoaded: boardDigestLoaded
                                    ))
                                }
                            }
                        }
                        Section("CI") {
                            Toggle("Auto-fix CI", isOn: $autoFixCI)
                            ConfigLabeledField(title: "Auto-fix CI max", text: $autoFixCIMax)
                            Button("Save CI triage") {
                                Task { await postHost("ci", ["autoFixCI": autoFixCI, "autoFixCIMax": Int(autoFixCIMax) ?? 1]) }
                            }
                        }
                        Section {
                            Toggle("Pause checks", isOn: $checksPaused)
                            ConfigLabeledField(title: "Checks at once", text: $checksMaxParallel)
                            ConfigLabeledField(title: "Processor cores for all of them", text: $checksCPUs)
                            ConfigLabeledField(title: "Largest build cache (GB)", text: $checksCacheMaxGB)
                            ConfigLabeledField(title: "Start none below this much free disk space (GB)", text: $checksMinFreeGB)
                            Button("Save checks") {
                                Task {
                                    var body: [String: Any] = ["paused": checksPaused]
                                    if let n = Int(checksMaxParallel) { body["maxParallel"] = n }
                                    if let n = Int(checksCPUs) { body["cpus"] = n }
                                    if let n = Int(checksCacheMaxGB) { body["cacheMaxGB"] = n }
                                    if let n = Int(checksMinFreeGB) { body["minFreeGB"] = n }
                                    await postHost("checks", body)
                                }
                            }
                        } header: {
                            Text("Checks on this server")
                        } footer: {
                            Text("For the projects that run their checks here. Checks run with low priority, so other work on this machine goes first. Checks that run now go on. New ones wait.")
                        }
                        Section {
                            if githubAppKeySet {
                                LabeledContent("App", value: githubAppName.isEmpty ? "Set up" : githubAppName)
                                LabeledContent("App ID", value: githubAppId.isEmpty ? "—" : githubAppId)
                                if let dest = URL(string: githubAppURL), githubAppURL.hasPrefix("https://github.com/") {
                                    Link("Open on GitHub", destination: dest)
                                    if let install = URL(string: githubAppURL + "/installations/new") {
                                        Link("Install it on GitHub", destination: install)
                                    }
                                }
                            } else {
                                Text("Not set up. Results come from the server’s gh login.")
                                    .foregroundStyle(.secondary)
                            }
                            ConfigLabeledField(title: "App ID", text: $githubAppId)
                            ConfigLabeledField(title: githubAppKeySet ? "Private key (blank keeps the stored key)" : "Private key", text: $githubAppKey, secure: true)
                            if let form = githubAppCreateURL(owner: "") {
                                Link("Create the app on GitHub", destination: form)
                            }
                            Button("Save GitHub App") { Task { await saveGitHubApp() } }
                                .disabled(githubAppId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || (githubAppKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !githubAppKeySet))
                            if githubAppKeySet {
                                Button("Check GitHub App") { Task { await checkGitHubApp() } }
                                ConfirmButton(title: "Remove GitHub App", message: "Its key is removed from Grok Work, and results come from the gh login again. The app stays on GitHub.") {
                                    Task { await clearGitHubApp() }
                                }
                            }
                            ForEach(Array(githubAppPlaces.enumerated()), id: \.offset) { _, place in
                                LabeledContent("\(place["owner"]?.string ?? "")/\(place["repo"]?.string ?? "")", value: place["ok"]?.bool == true ? "installed" : (place["error"]?.string ?? "not ready"))
                            }
                            if githubAppChecked && githubAppPlaces.isEmpty {
                                Text("No project reports its results to GitHub yet.")
                                    .foregroundStyle(.secondary)
                            }
                        } header: {
                            Text("GitHub App")
                        } footer: {
                            Text("GitHub shows the name and logo of the app that sends a result. Without one, results come from the server’s gh login. Projects can use an app of their own. The key is never shown again.")
                        }
                        Section("PR links") {
                            ConfigLabeledField(title: "Discord PR link", text: $prLink)
                            Button("Save PR links") { Task { await postHost("pr-links", ["discordPRLink": prLink]) } }
                        }
                        Section("Risky paths") {
                            ConfigLabeledField(title: "Risky path globs", text: $riskyGlobs)
                            Toggle("Use default risky paths", isOn: $riskyUseDefault)
                            Button("Save risky paths") { Task { await postHost("risky", ["globs": riskyGlobs, "useDefault": riskyUseDefault]) } }
                        }
                        Section("Resume") {
                            Toggle("Resume active runs", isOn: $resume)
                            Button("Save resume") { Task { await postHost("resume", ["enabled": resume]) } }
                        }
                        Section("Storage") {
                            ConfigLabeledField(title: "Global storage backend", text: $storageBackend)
                            ConfigLabeledField(title: "Global storage bucket", text: $storageBucket)
                            ConfigLabeledField(title: "Global storage prefix", text: $storagePrefix)
                            ConfigLabeledField(title: "Global storage folder id", text: $storageFolder)
                            ConfigLabeledField(title: "Global storage credentials file", text: $storageCredentials, secure: true)
                            Button("Save global storage") { Task { await saveGlobalStorage() } }
                        }
                        Section("APNs") {
                            Toggle("APNs enabled", isOn: $apnsEnabled)
                            ConfigLabeledField(title: "Team id", text: $apnsTeamId)
                            ConfigLabeledField(title: "Key id", text: $apnsKeyId)
                            ConfigLabeledField(title: "Bundle id", text: $apnsBundleId)
                            Toggle("Sandbox", isOn: $apnsSandbox)
                            if apnsKeyFileSet {
                                Text("An APNs key file is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            ConfigLabeledField(title: "Key file path (blank keeps the current path)", text: $apnsKeyFile, secure: true)
                            Button("Save APNs") { Task { await saveAPNs() } }
                                .accessibilityLabel("Save APNs")
                        }
                        if model.gates?.canEditModelRates() == true {
                            Section("Model rates") {
                                if draftRates.isEmpty {
                                    Text("No model rates").foregroundStyle(.secondary)
                                } else {
                                    ForEach(draftRates.keys.sorted(), id: \.self) { name in
                                        VStack(alignment: .leading) {
                                            Text(name).font(.headline)
                                            Text(rateSummary(draftRates[name]))
                                                .font(.caption)
                                                .foregroundStyle(.secondary)
                                        }
                                    }
                                }
                                ConfigLabeledField(title: "Model", text: $rateModel)
                                ConfigLabeledField(title: "Input per MTok", text: $rateInput)
                                ConfigLabeledField(title: "Output per MTok", text: $rateOutput)
                                ConfigLabeledField(title: "Cache read per MTok", text: $rateCacheRead)
                                ConfigLabeledField(title: "Cache write per MTok", text: $rateCacheWrite)
                                Button("Add or replace rate") { addRate() }
                                Button("Save model rates") { Task { await saveRates() } }
                                Button("Fill official model rates") { Task { await fillOfficialRates() } }
                                    .accessibilityLabel("Fill official model rates")
                                ConfirmButton(title: "Clear model rates", message: "Clear the spend price table?") {
                                    Task { await clearRates() }
                                }
                            }
                        }
                        Section("Skills") {
                            if let rows = skills?.skills, !rows.isEmpty {
                                ForEach(rows) { skill in
                                    VStack(alignment: .leading) {
                                        Text(skill.name)
                                        Text("\(skill.source ?? "") \(skill.description ?? "")")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                }
                            } else {
                                Text("No skills loaded")
                            }
                        }
                        Section("Projects") {
                            ForEach(snap.projects ?? [], id: \.self) { project in
                                if let name = project["name"]?.string {
                                    NavigationLink(name, value: Route.configProject(name))
                                }
                            }
                            ConfigLabeledField(title: "Git repository", text: $newProjectRemote)
                            if !newProjectRemote.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                ConfigLabeledField(title: "Branch (empty uses the default)", text: $newProjectBranch)
                            }
                            ConfigLabeledField(title: "Name", text: $newProjectCreateName)
                            Button("Create project") { Task { await createProject() } }
                                .disabled(createdProjectName.isEmpty)
                            ConfigLabeledField(title: "New project name", text: $newProject)
                            ConfigLabeledField(title: "Checkout path", text: $newProjectPath)
                            Button("Add project") { Task { await addProject() } }
                            ConfigLabeledField(title: "Remove project", text: $removeProject)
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
                            ConfigLabeledField(title: "Label", text: $label)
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
        .clearsFloatingTabBar()
        .navigationTitle("Config")
        .task { await load() }
    }

    private func load() async {
        guard model.gates?.isAdmin == true else { return }
        state.begin()
        do {
            let snap: ConfigSnapshot = try await model.get(UserAPI.path("config"))
            userMCP = snap.userMCPEnabled ?? false
            userAPI = snap.userAPIEnabled ?? false
            modelName = snap.model ?? ""
            notify = snap.notifyOnDone ?? "errors"
            guild = snap.discordGuildID ?? ""
            if let n = snap.maxTurns { maxTurns = String(n) }
            if let n = snap.timeoutMs { timeoutMs = String(n) }
            if let n = snap.maxConcurrentRuns { maxConcurrentRuns = String(n) }
            if let n = snap.maxConcurrentRunsUser { maxConcurrentRunsUser = String(n) }
            apnsEnabled = snap.apns?.enabled ?? false
            apnsTeamId = snap.apns?.teamId ?? ""
            apnsKeyId = snap.apns?.keyId ?? ""
            apnsBundleId = snap.apns?.bundleId ?? ""
            apnsSandbox = snap.apns?.sandbox ?? false
            apnsKeyFileSet = snap.apns?.keyFileSet ?? false
            apnsKeyFile = ""
            summarizeModel = snap.summarizeModel ?? ""
            reviewModel = snap.reviewModel ?? ""
            askModel = snap.askModel ?? ""
            quickReviewModel = snap.quickReviewModel ?? ""
            if let n = snap.worktreeIdleTTLDays { worktreeDays = String(n) }
            if let n = snap.terminalSessionTTLDays { terminalDays = String(n) }
            if let dir = snap.worktreeDir {
                worktreeDirLoaded = true
                worktreeDir = dir
            } else {
                worktreeDirLoaded = false
                worktreeDir = ""
            }
            if let n = snap.boardStaleDays { boardDays = String(n) }
            if let channel = snap.boardDigestChannel {
                boardDigestLoaded = true
                boardDigestChannel = channel
            } else {
                boardDigestLoaded = false
                boardDigestChannel = ""
            }
            if let n = snap.notifyOnDoneLongMs {
                notifyLongLoaded = true
                notifyLongMs = String(n)
            } else {
                notifyLongLoaded = false
                notifyLongMs = ""
            }
            autoFixCI = snap.autoFixCI ?? false
            if let n = snap.autoFixCIMax { autoFixCIMax = String(n) }
            checksPaused = snap.checks?.paused ?? false
            if let n = snap.checks?.maxParallel { checksMaxParallel = String(n) }
            if let n = snap.checks?.cpus { checksCPUs = String(n) }
            if let n = snap.checks?.cacheMaxGB { checksCacheMaxGB = String(n) }
            if let n = snap.checks?.minFreeGB { checksMinFreeGB = String(n) }
            if let bin = snap.grokBin {
                grokBinLoaded = true
                grokBin = bin
            } else {
                grokBinLoaded = false
                grokBin = ""
            }
            if let bin = snap.claudeBin {
                claudeBinLoaded = true
                claudeBin = bin
            } else {
                claudeBinLoaded = false
                claudeBin = ""
            }
            if let bin = snap.agyBin {
                agyBinLoaded = true
                agyBin = bin
            } else {
                agyBinLoaded = false
                agyBin = ""
            }
            projectAgentModel = snap.projectAgentModel ?? ""
            autoLight = (snap.autoModel?.light ?? []).joined(separator: "\n")
            autoStandard = (snap.autoModel?.standard ?? []).joined(separator: "\n")
            autoHard = (snap.autoModel?.hard ?? []).joined(separator: "\n")
            autoClassifierModel = snap.autoModel?.classifierModel ?? ""
            autoMaxUsedPercent = snap.autoModel?.maxUsedPercent.map(String.init) ?? ""
            quickReviewBackupModels = (snap.quickReviewBackupModels ?? []).joined(separator: "\n")
            reviewBackupModels = (snap.reviewBackupModels ?? []).joined(separator: "\n")
            askBackupModels = (snap.askBackupModels ?? []).joined(separator: "\n")
            summarizeBackupModels = (snap.summarizeBackupModels ?? []).joined(separator: "\n")
            prLink = snap.discordPRLink ?? ""
            storageBackend = snap.storage?.backend ?? ""
            storageBucket = snap.storage?.bucket ?? ""
            storagePrefix = snap.storage?.prefix ?? ""
            storageFolder = snap.storage?.folderId ?? ""
            if let creds = snap.storage?.credentialsFile {
                storageCredentialsLoaded = true
                storageCredentials = creds
            } else {
                storageCredentialsLoaded = false
                storageCredentials = ""
            }
            githubAppId = snap.githubApp?.appId ?? ""
            githubAppKeySet = snap.githubApp?.keySet ?? false
            githubAppName = snap.githubApp?.name ?? ""
            githubAppURL = snap.githubApp?.url ?? ""
            githubAppKey = ""
            draftRates = snap.modelRates ?? [:]
            disabledModels = (snap.disabledModels ?? []).joined(separator: ", ")
            resume = snap.resumeActiveRuns ?? false
            riskyGlobs = snap.riskyPathGlobs ?? ""
            riskyUseDefault = snap.riskyPathUseDefault ?? false
            state = .loaded(snap)
            tokens = try? await model.get(UserAPI.path("config", "api-tokens"))
            skills = try? await model.get(UserAPI.path("config", "skills"))
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    private func saveRun() async {
        var body: [String: Any] = [:]
        if let n = Int(maxTurns) { body["maxTurns"] = n }
        if let n = Int(timeoutMs) { body["timeoutMs"] = n }
        body["maxConcurrentRuns"] = concurrentLimit(maxConcurrentRuns)
        body["maxConcurrentRunsUser"] = concurrentLimit(maxConcurrentRunsUser)
        await model.send(UserAPI.path("config", "run"), body: body)
        await load()
    }

    private func concurrentLimit(_ raw: String) -> Int {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return 0 }
        return Int(trimmed) ?? 0
    }

    private func saveAPNs() async {
        var body: [String: Any] = [
            "enabled": apnsEnabled,
            "teamId": apnsTeamId,
            "keyId": apnsKeyId,
            "bundleId": apnsBundleId,
            "sandbox": apnsSandbox,
        ]
        let keyFile = apnsKeyFile.trimmingCharacters(in: .whitespacesAndNewlines)
        if !keyFile.isEmpty { body["keyFile"] = keyFile }
        await postHost("apns", body)
        apnsKeyFile = ""
    }

    private func saveUserMCP() async {
        await model.send(UserAPI.path("config", "user-mcp"), body: ["enabled": userMCP])
        await load()
    }

    private func quotaLimitLines(_ quota: ConfigQuota) -> [String] {
        var out: [String] = []
        if quota.signedOut == true {
            out.append("Run “agy login” on the server, as the user that runs Grok Work. After a sign-in over SSH, see “Gemini models” in the README.")
        }
        let windows = quota.windows ?? []
        if windows.isEmpty {
            out.append("Use not known yet")
        } else {
            for window in windows {
                let name: String = switch window.name {
                case "five_hour": "5 hours"
                case "seven_day": "7 days"
                case "weekly": "Week"
                case "monthly": "Month"
                default: window.name ?? ""
                }
                let used = window.usedPercent ?? 0
                let shown = used == used.rounded() ? String(Int(used)) : String(format: "%.1f", used)
                var line = "\(name): \(shown)% used"
                if let resets = window.resetsAt, !resets.isEmpty {
                    line += ", resets \(DisplayDate.exact(resets))"
                }
                out.append(line)
            }
        }
        if let until = quota.blockedUntil, !until.isEmpty, !windows.contains(where: { $0.resetsAt == until }) {
            out.append("Refused until \(DisplayDate.exact(until))")
        }
        if let observed = quota.observedAt, !observed.isEmpty {
            out.append("Read \(DisplayDate.text(observed))")
        }
        return out
    }

    private func saveAgent() async {
        if modelName == "auto", let refusal = ConfigFieldSave.autoMaxUsedRefusal(autoMaxUsedPercent) {
            model.refusal = refusal
            return
        }
        await model.send(UserAPI.path("config", "agent"), body: ConfigFieldSave.agent(
            model: modelName,
            summarizeModel: summarizeModel,
            reviewModel: reviewModel,
            askModel: askModel,
            quickReviewModel: quickReviewModel,
            grokBin: grokBin,
            grokBinLoaded: grokBinLoaded,
            claudeBin: claudeBin,
            claudeBinLoaded: claudeBinLoaded,
            projectAgentModel: projectAgentModel,
            agyBin: agyBin,
            agyBinLoaded: agyBinLoaded,
            autoLight: autoLight,
            autoStandard: autoStandard,
            autoHard: autoHard,
            autoClassifierModel: autoClassifierModel,
            autoMaxUsedPercent: autoMaxUsedPercent,
            quickReviewBackupModels: quickReviewBackupModels,
            reviewBackupModels: reviewBackupModels,
            askBackupModels: askBackupModels,
            summarizeBackupModels: summarizeBackupModels
        ))
        await load()
    }

    private func saveNotify() async {
        await model.send(UserAPI.path("config", "notify"), body: ConfigFieldSave.notify(
            mode: notify, longMs: notifyLongMs, longLoaded: notifyLongLoaded
        ))
        await load()
    }

    private func saveGuild() async {
        await model.send(UserAPI.path("config", "guild"), body: ["discordGuildId": guild])
        await load()
    }

    private var createdProjectName: String {
        let typed = newProjectCreateName.trimmingCharacters(in: .whitespacesAndNewlines)
        if !typed.isEmpty { return typed }
        return projectNameFromRemote(newProjectRemote)
    }

    private func createProject() async {
        let remote = newProjectRemote.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            _ = try await model.post(UserAPI.path("config", "project-create"), body: [
                "name": createdProjectName,
                "remote": remote,
                "branch": remote.isEmpty ? "" : newProjectBranch.trimmingCharacters(in: .whitespacesAndNewlines),
            ]) as OKResponse
            newProjectRemote = ""
            newProjectBranch = ""
            newProjectCreateName = ""
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func addProject() async {
        await model.send(UserAPI.path("config", "project-add"), body: ["name": newProject, "path": newProjectPath])
        await load()
    }

    private func saveGitHubApp() async {
        var body: [String: Any] = ["appId": githubAppId.trimmingCharacters(in: .whitespacesAndNewlines)]
        let key = githubAppKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if !key.isEmpty { body["privateKey"] = key }
        do {
            _ = try await model.post(UserAPI.path("config", "github-app"), body: body) as OKResponse
            githubAppKey = ""
            githubAppPlaces = []
            githubAppChecked = false
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func clearGitHubApp() async {
        await postHost("github-app", ["clear": true])
        githubAppPlaces = []
        githubAppChecked = false
    }

    private func checkGitHubApp() async {
        do {
            let got: JSONValue = try await model.post(UserAPI.path("config", "github-app-check"), body: [:])
            githubAppPlaces = got["repos"]?.array ?? []
            githubAppChecked = true
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func deleteProject() async {
        await model.send(UserAPI.path("config", "project-remove"), body: ["name": removeProject])
        await load()
    }

    private func rateSummary(_ rate: ModelRate?) -> String {
        guard let rate else { return "—" }
        func part(_ label: String, _ value: Double?) -> String {
            guard let value else { return "\(label) unset" }
            return "\(label) \(value)"
        }
        return [
            part("in", rate.inputPerMTok),
            part("out", rate.outputPerMTok),
            part("cache read", rate.cacheReadPerMTok),
            part("cache write", rate.cacheWritePerMTok),
        ].joined(separator: " · ")
    }

    private func addRate() {
        let name = rateModel.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        draftRates[name] = ModelRate(
            inputPerMTok: Double(rateInput),
            outputPerMTok: Double(rateOutput),
            cacheReadPerMTok: Double(rateCacheRead),
            cacheWritePerMTok: Double(rateCacheWrite)
        )
        rateModel = ""
        rateInput = ""
        rateOutput = ""
        rateCacheRead = ""
        rateCacheWrite = ""
    }

    private func saveRates() async {
        var rates: [String: Any] = [:]
        for (name, rate) in draftRates {
            var row: [String: Any] = [:]
            if let v = rate.inputPerMTok { row["inputPerMTok"] = v }
            if let v = rate.outputPerMTok { row["outputPerMTok"] = v }
            if let v = rate.cacheReadPerMTok { row["cacheReadPerMTok"] = v }
            if let v = rate.cacheWritePerMTok { row["cacheWritePerMTok"] = v }
            rates[name] = row
        }
        await postHost("model-rates", ["rates": rates])
    }

    private func clearRates() async {
        draftRates = [:]
        await postHost("model-rates", ["rates": [String: Any]()])
    }

    private func fillOfficialRates() async {
        await model.send(UserAPI.path("config", "model-rates", "official"))
        await load()
    }

    private func saveGlobalStorage() async {
        await postHost("storage", ConfigFieldSave.storage(
            backend: storageBackend,
            bucket: storageBucket,
            prefix: storagePrefix,
            folderId: storageFolder,
            credentialsFile: storageCredentials,
            credentialsLoaded: storageCredentialsLoaded
        ))
    }

    private func postHost(_ action: String, _ body: [String: Any]) async {
        await model.send(UserAPI.path("config", action), body: body)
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
        await model.send(UserAPI.path("config", "api-tokens", "revoke"), body: ["id": id])
        await load()
    }
}

struct ConfigProjectView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<JSONValue> = .idle
    @State private var memberId = ""
    @State private var memberTemplate = ""
    @State private var teamKey = ""
    @State private var teamLabel = ""
    @State private var teamLabelLoaded = false
    @State private var teamCaps = "builder"
    @State private var teamCapsLoaded = false
    @State private var channelId = ""
    @State private var preferredChannelId = ""
    @State private var projectGuildId = ""
    @State private var mappedChannels: [String] = []
    @State private var defaultMode = ""
    @State private var caseKey = ""
    @State private var primaryBranch = ""
    @State private var cherryTargets = ""
    @State private var memberIds: [String] = []
    @State private var allowedUserIds: [String] = []
    @State private var forcePushTargets = false
    @State private var safeTeamDefaultTemplate = ""
    @State private var safeTeamTemplateLoaded = false
    @State private var preferGrokOrigin = false
    @State private var grokOriginRepo = ""
    @State private var grokOriginStatus: GrokOriginStatus?
    @State private var grokOriginChecking = false
    @State private var projectStorageBucket = ""
    @State private var projectStoragePrefix = ""
    @State private var projectStorageFolder = ""
    @State private var projectStorageCredentials = ""
    @State private var projectStorageCredentialsLoaded = false
    @State private var gcpCredentials = ""
    @State private var gcpCredentialsLoaded = false
    @State private var deployEnvRows: [JSONValue] = []
    @State private var deployRequireCapability = ""
    @State private var deployAllowedRefs = ""
    @State private var deployStepTimeout = ""
    @State private var actionsBranches = ""
    @State private var actionsBranchesLoaded: [String] = []
    @State private var actionsRuleRows: [JSONValue] = []
    @State private var deployVarSecret = true
    @State private var deployVarSecretLoaded = false
    @State private var disabled = false
    @State private var direct = false
    @State private var safeTeam = false
    @State private var message: String?
    @State private var githubRepo = ""
    @State private var githubRepos: [String] = []
    @State private var clickUpWorkspaceId = ""
    @State private var clickUpListId = ""
    @State private var clickUpCustomIdPrefix = ""
    @State private var clickUpPrefixLoaded = false
    @State private var figmaAccountLabel = ""
    @State private var linearEnabled = false
    @State private var linearTeam = ""
    @State private var linearKey = ""
    @State private var linearKeySet = false
    @State private var clickUpEnabled = false
    @State private var clickUpKey = ""
    @State private var clickUpKeySet = false
    @State private var figmaEnabled = false
    @State private var figmaKey = ""
    @State private var figmaKeySet = false
    @State private var fetchMinutes = ""
    @State private var agentMCP = false
    @State private var quickReview = false
    @State private var sensitivePaths = ""
    @State private var retestBeforeMerge = false
    @State private var deployEnabled = false
    @State private var slaSeverity = "high"
    @State private var slaFirst = ""
    @State private var slaResolve = ""
    @State private var capUser = ""
    @State private var capTemplate = "builder"
    @State private var capTemplateLoaded = false
    @State private var gcpEnabled = false
    @State private var gcpProject = ""
    @State private var gcpProjectNumber = ""
    @State private var gcpService = ""
    @State private var sentryEnabled = false
    @State private var sentryOrg = ""
    @State private var sentryProject = ""
    @State private var sentryBaseURL = ""
    @State private var sentryToken = ""
    @State private var sentryTokenSet = false
    @State private var deploysErrors = false
    @State private var deploysProject = ""
    @State private var deploysLocation = ""
    @State private var deploysDeployment = ""
    @State private var deploysToken = ""
    @State private var deploysTokenSet = false
    @State private var errorWatch = false
    @State private var errorWatchLimit = 5
    @State private var storageSource = ""
    @State private var globalStorageConfigured = false
    @State private var generateMessage: String?
    @State private var storageBackend = ""
    @State private var deployEnv = ""
    @State private var deployVarKey = ""
    @State private var deployVarValue = ""
    @State private var actionsRepo = ""
    @State private var actionsWorkflow = ""
    @State private var checksEnabled = false
    @State private var checksReport = false
    @State private var memoryEnabled = true
    @State private var claudeToken = ""
    @State private var claudeTokenSet = false
    @State private var repoFolder = false
    @State private var repoWorktrees = false
    @State private var showsRepositories = false
    @State private var folderRepos: [JSONValue] = []
    @State private var addRepoRemote = ""
    @State private var addRepoBranch = ""
    @State private var githubAppMode = "default"
    @State private var githubAppUses = ""
    @State private var githubAppProblem = ""
    @State private var githubAppId = ""
    @State private var githubAppKey = ""
    @State private var githubAppKeySet = false
    @State private var githubAppName = ""
    @State private var githubAppURL = ""
    @State private var githubAppPlaces: [JSONValue] = []
    @State private var githubAppChecked = false
    @State private var slaRows: [JSONValue] = []
    @State private var teamRows: [JSONValue] = []
    @State private var capabilityRows: [JSONValue] = []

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
                        if showsRepositories {
                            Section {
                                if folderRepos.isEmpty {
                                    Text("No repository yet. Sessions can start once there is one.")
                                        .foregroundStyle(.secondary)
                                }
                                ForEach(Array(folderRepos.enumerated()), id: \.offset) { _, repo in
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(repo["name"]?.string ?? "")
                                            .font(.body.monospaced())
                                        Text(repo["error"]?.string ?? repo["remote"]?.string ?? "")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                        if let state = repo["state"]?.string, state != "ready" {
                                            Text(state == "failed" ? "clone failed" : state)
                                                .font(.caption)
                                                .foregroundStyle(.secondary)
                                        }
                                        if repo["state"]?.string == "failed" {
                                            Button("Retry") {
                                                Task {
                                                    await post("project-repo-add", [
                                                        "remote": repo["spec"]?.string ?? "",
                                                        "branch": repo["branch"]?.string ?? "",
                                                    ])
                                                }
                                            }
                                        }
                                        if repo["state"]?.string != "cloning" {
                                            ConfirmButton(
                                                title: "Remove repository",
                                                message: repo["state"]?.string == "failed"
                                                    ? "Remove this failed clone from the list?"
                                                    : "Its folder is moved away on the server, and nothing is deleted. Sessions that use it must be finished first."
                                            ) {
                                                Task { await post("project-repo-remove", ["repo": repo["name"]?.string ?? ""]) }
                                            }
                                        }
                                    }
                                }
                                ConfigLabeledField(title: "Git repository", text: $addRepoRemote)
                                ConfigLabeledField(title: "Branch (empty uses the default)", text: $addRepoBranch)
                                Button("Add repository") { Task { await addProjectRepo() } }
                                    .disabled(addRepoRemote.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                                Button("Refresh repositories") { Task { await load() } }
                            } header: {
                                Text("Repositories")
                            } footer: {
                                Text("One session can change several of them. Cloned with the server’s own Git login.")
                            }
                        }
                        if !capabilityRows.isEmpty {
                            Section("Capability by user") {
                                ForEach(Array(capabilityRows.enumerated()), id: \.offset) { _, row in
                                    Button {
                                        capUser = row["id"]?.string ?? ""
                                        fillCapabilityTemplate()
                                    } label: {
                                        Text("\(row["id"]?.string ?? "") · \(row["template"]?.string ?? "")")
                                    }
                                    .accessibilityLabel("Load capability for \(row["id"]?.string ?? "")")
                                }
                            }
                        }
                        Section("Members") {
                            if memberIds.isEmpty && allowedUserIds.isEmpty {
                                Text("No members").foregroundStyle(.secondary)
                            }
                            ForEach(memberIds, id: \.self) { id in
                                Text(id).font(.footnote.monospaced())
                                    .accessibilityLabel("Member \(id)")
                            }
                            if !allowedUserIds.isEmpty {
                                Text("Allowed user ids")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                ForEach(allowedUserIds, id: \.self) { id in
                                    Text(id).font(.footnote.monospaced())
                                        .accessibilityLabel("Allowed user \(id)")
                                }
                            }
                            TextField("Actor id", text: $memberId)
                                .accessibilityLabel("Actor id")
                            TextField("Role template (optional)", text: $memberTemplate)
                                .textInputAutocapitalization(.never)
                                .accessibilityLabel("Role template")
                            Button("Add member") { Task { await post("project-members-add", ConfigFieldSave.addMember(id: memberId, template: memberTemplate)) } }
                                .accessibilityLabel("Add member")
                            Button("Remove member") { Task { await post("project-members-remove", ["id": memberId]) } }
                                .accessibilityLabel("Remove member")
                            TextField("Capability user id", text: $capUser)
                                .accessibilityLabel("Capability user id")
                                .onChange(of: capUser) { _, _ in fillCapabilityTemplate() }
                            TextField("Capability template", text: $capTemplate)
                                .accessibilityLabel("Capability template")
                            Button("Set capability") {
                                Task {
                                    if !capTemplateLoaded { fillCapabilityTemplate() }
                                    var body: [String: Any] = ["id": capUser]
                                    ConfigFieldSave.put(&body, key: "template", value: capTemplate, loaded: capTemplateLoaded)
                                    await post("project-capability-user", body)
                                }
                            }
                            Button("Remove capability") { Task { await post("project-capability-user-remove", ["id": capUser]) } }
                        }
                        Section("Teams") {
                            ForEach(Array(teamRows.enumerated()), id: \.offset) { _, row in
                                Button {
                                    fillTeam(row)
                                } label: {
                                    VStack(alignment: .leading) {
                                        Text(row["label"]?.string ?? row["key"]?.string ?? "Team")
                                        Text("\(row["key"]?.string ?? "") · \(row["capabilities"]?.string ?? "")")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                        Text((row["members"]?.array ?? []).compactMap(\.string).joined(separator: ", "))
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                }
                                .accessibilityLabel("Load team \(row["key"]?.string ?? "")")
                            }
                            TextField("Team key", text: $teamKey)
                                .accessibilityLabel("Team key")
                                .onChange(of: teamKey) { _, _ in fillTeamIfMatched() }
                            TextField("Label", text: $teamLabel)
                                .accessibilityLabel("Label")
                            TextField("Capabilities", text: $teamCaps)
                                .accessibilityLabel("Capabilities")
                            Button("Save team") { Task { await saveTeam() } }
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
                            TextField("Safe team default template", text: $safeTeamDefaultTemplate)
                                .accessibilityLabel("Safe team default template")
                            Button("Save safe team") {
                                Task {
                                    var body: [String: Any] = ["safeTeamMode": safeTeam]
                                    ConfigFieldSave.put(&body, key: "safeTeamDefaultTemplate", value: safeTeamDefaultTemplate, loaded: safeTeamTemplateLoaded)
                                    await post("project-safe-team", body)
                                }
                            }
                            TextField("Default mode", text: $defaultMode)
                                .accessibilityLabel("Default mode")
                            Button("Save mode") { Task { await post("project-mode", ["defaultMode": defaultMode]) } }
                            TextField("Case key prefix", text: $caseKey)
                                .accessibilityLabel("Case key prefix")
                            Button("Save case key") { Task { await post("project-case-key", ["caseKey": caseKey]) } }
                            Toggle("Let agents use project memory", isOn: $memoryEnabled)
                            Button("Save memory") { Task { await post("project-memory", ["enabled": memoryEnabled]) } }
                            TextField("Primary branch", text: $primaryBranch)
                                .accessibilityLabel("Primary branch")
                            Button("Save primary branch") { Task { await post("project-primary-branch", ["primaryBranch": primaryBranch]) } }
                            TextField("Cherry-pick targets", text: $cherryTargets)
                                .accessibilityLabel("Cherry-pick targets")
                            Button("Save cherry-pick targets") {
                                Task {
                                    let targets = cherryTargets.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
                                    await post("project-cherry-pick-targets", ["targets": targets, "forcePush": forcePushTargets])
                                }
                            }
                            Toggle("Force-push targets", isOn: $forcePushTargets)
                        }
                        Section {
                            Toggle("Run checks for pull requests", isOn: $checksEnabled)
                            if checksEnabled {
                                Toggle("Report results to GitHub", isOn: $checksReport)
                            }
                            Button("Save checks") {
                                Task { await post("project-checks", ["enabled": checksEnabled, "report": checksEnabled && checksReport]) }
                            }
                            NavigationLink(value: Route.checksFile(project)) {
                                Label("Checks file", systemImage: "doc.text")
                            }
                            NavigationLink(value: Route.checks(project)) {
                                Label("Check runs", systemImage: "checkmark.circle")
                            }
                            if !githubAppProblem.isEmpty {
                                Text("The last result came from the gh login. \(githubAppProblem)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            LabeledContent("GitHub App", value: projectGitHubAppLabel)
                            if githubAppMode == "own", !githubAppId.isEmpty {
                                LabeledContent("App ID", value: githubAppId)
                            }
                            if githubAppKeySet, let dest = URL(string: githubAppURL), githubAppURL.hasPrefix("https://github.com/") {
                                Link("Open on GitHub", destination: dest)
                                if let install = URL(string: githubAppURL + "/installations/new") {
                                    Link("Install it on GitHub", destination: install)
                                }
                            }
                            ConfigLabeledField(title: "App ID", text: $githubAppId)
                            ConfigLabeledField(title: githubAppKeySet ? "Private key (blank keeps the stored key)" : "Private key", text: $githubAppKey, secure: true)
                            if let form = githubAppCreateURL(owner: githubRepos.first?.split(separator: "/").first.map(String.init) ?? "") {
                                Link("Create the app on GitHub", destination: form)
                            }
                            Button("Use its own app") { Task { await saveProjectGitHubApp() } }
                                .disabled(githubAppId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || (githubAppKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !githubAppKeySet))
                            if githubAppMode != "default" {
                                ConfirmButton(title: "Use the app of all projects", message: githubAppMode == "own" ? "The key of this project’s own app is removed from Grok Work." : "This project will use the app of all projects.") {
                                    Task { await post("project-github-app", ["mode": "default"]) }
                                }
                            }
                            if githubAppMode != "off" {
                                ConfirmButton(title: "Use no app", message: githubAppMode == "own" ? "The key of this project’s own app is removed from Grok Work." : "Results come from the server’s gh login.") {
                                    Task { await post("project-github-app", ["mode": "off"]) }
                                }
                            }
                            if githubAppKeySet || !githubAppUses.isEmpty {
                                Button("Check GitHub App") { Task { await checkProjectGitHubApp() } }
                            }
                            ForEach(Array(githubAppPlaces.enumerated()), id: \.offset) { _, place in
                                LabeledContent("\(place["owner"]?.string ?? "")/\(place["repo"]?.string ?? "")", value: place["ok"]?.bool == true ? "installed" : (place["error"]?.string ?? "not ready"))
                            }
                            if githubAppChecked && githubAppPlaces.isEmpty {
                                Text("This project has no repository on GitHub.")
                                    .foregroundStyle(.secondary)
                            }
                        } header: {
                            Text("Checks")
                        } footer: {
                            Text("Runs the checks on this server, for each new commit of a pull request. Without reporting, results show only in Grok Work and block nothing. Checks run the code of the pull request on this server with Grok Work’s own user, so turn it on only where you trust everyone who can push. Pull requests from forks never run.")
                        }
                        Section("Channel") {
                            if mappedChannels.isEmpty {
                                Text("No channels mapped").foregroundStyle(.secondary)
                            }
                            ForEach(mappedChannels, id: \.self) { id in
                                Button(id) { preferredChannelId = id }
                                    .font(.footnote.monospaced())
                                    .accessibilityLabel("Use mapped channel \(id) as preferred")
                            }
                            TextField("Discord channel id", text: $channelId)
                                .accessibilityLabel("Discord channel id")
                            Button("Map channel") { Task { await postGlobal("channel-add", ["channelId": channelId, "project": project]) } }
                            Button("Remove channel") { Task { await postGlobal("channel-remove", ["channelId": channelId]) } }
                            TextField("Preferred channel", text: $preferredChannelId)
                                .accessibilityLabel("Preferred channel")
                                .textInputAutocapitalization(.never)
                            TextField("Discord guild ID", text: $projectGuildId)
                                .accessibilityLabel("Discord guild ID")
                                .textInputAutocapitalization(.never)
                            Button("Save Discord") {
                                Task {
                                    await post("project-discord", SecretConfigSave.discord(
                                        channelId: preferredChannelId,
                                        guildId: projectGuildId
                                    ))
                                }
                            }
                            .accessibilityLabel("Save Discord")
                        }
                        Section("Integrations") {
                            Text("Secrets never round-trip. Leave a secret field empty to keep the current value.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            ForEach(githubRepos, id: \.self) { repo in
                                HStack {
                                    Text(repo).font(.footnote.monospaced())
                                    Spacer()
                                    Button("Remove") {
                                        githubRepos.removeAll { $0 == repo }
                                    }
                                    .accessibilityLabel("Remove GitHub repo \(repo)")
                                }
                            }
                            TextField("GitHub owner/repo", text: $githubRepo)
                                .accessibilityLabel("GitHub owner/repo")
                                .textInputAutocapitalization(.never)
                            Button("Add GitHub repo") { addGitHubRepo() }
                                .accessibilityLabel("Add GitHub repo")
                            Button("Save GitHub") { Task { await saveGitHub() } }
                                .accessibilityLabel("Save GitHub repos")
                            Toggle("Linear enabled", isOn: $linearEnabled)
                            TextField("Linear team key", text: $linearTeam)
                                .accessibilityLabel("Linear team key")
                            if linearKeySet {
                                Text("A Linear API key is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            SecureField("Linear API key", text: $linearKey)
                                .accessibilityLabel("Linear API key")
                            Button("Save Linear") {
                                Task {
                                    await post("project-linear", SecretConfigSave.linear(
                                        enabled: linearEnabled, teamKey: linearTeam, apiKey: linearKey
                                    ))
                                    linearKey = ""
                                }
                            }
                            if linearKeySet {
                                ConfirmButton(title: "Clear stored Linear key", message: "Clear the stored Linear API key?") {
                                    Task {
                                        await post("project-linear", SecretConfigSave.linear(
                                            enabled: linearEnabled, teamKey: linearTeam, apiKey: "", clearApiKey: true
                                        ))
                                        linearKey = ""
                                    }
                                }
                            }
                            Toggle("ClickUp enabled", isOn: $clickUpEnabled)
                            TextField("ClickUp workspace id", text: $clickUpWorkspaceId)
                                .accessibilityLabel("ClickUp workspace id")
                                .textInputAutocapitalization(.never)
                            TextField("ClickUp list id", text: $clickUpListId)
                                .accessibilityLabel("ClickUp list id")
                                .textInputAutocapitalization(.never)
                            TextField("ClickUp custom id prefix", text: $clickUpCustomIdPrefix)
                                .accessibilityLabel("ClickUp custom id prefix")
                                .textInputAutocapitalization(.characters)
                            if !clickUpPrefixLoaded {
                                Text("Config GET has not returned the stored ClickUp custom id prefix. A blank field is omitted on save.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            if clickUpKeySet {
                                Text("A ClickUp API key is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            SecureField("ClickUp API key", text: $clickUpKey)
                                .accessibilityLabel("ClickUp API key")
                            Button("Save ClickUp") {
                                Task {
                                    await post("project-clickup", ClickUpConfigSave.body(
                                        enabled: clickUpEnabled,
                                        workspaceId: clickUpWorkspaceId,
                                        listId: clickUpListId,
                                        customIdPrefix: clickUpCustomIdPrefix,
                                        prefixLoaded: clickUpPrefixLoaded,
                                        apiKey: clickUpKey
                                    ))
                                    clickUpKey = ""
                                }
                            }
                            if clickUpKeySet {
                                ConfirmButton(title: "Clear stored ClickUp key", message: "Clear the stored ClickUp API key?") {
                                    Task {
                                        await post("project-clickup", ClickUpConfigSave.body(
                                            enabled: clickUpEnabled,
                                            workspaceId: clickUpWorkspaceId,
                                            listId: clickUpListId,
                                            customIdPrefix: clickUpCustomIdPrefix,
                                            prefixLoaded: clickUpPrefixLoaded,
                                            apiKey: "",
                                            clearApiKey: true
                                        ))
                                        clickUpKey = ""
                                    }
                                }
                            }
                            Toggle("Figma enabled", isOn: $figmaEnabled)
                            TextField("Figma account label", text: $figmaAccountLabel)
                                .accessibilityLabel("Figma account label")
                            if figmaKeySet {
                                Text("A Figma token is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            SecureField("Figma API key", text: $figmaKey)
                                .accessibilityLabel("Figma API key")
                            Button("Save Figma") {
                                Task {
                                    await post("project-figma", SecretConfigSave.figma(
                                        enabled: figmaEnabled, accountLabel: figmaAccountLabel, apiKey: figmaKey
                                    ))
                                    figmaKey = ""
                                }
                            }
                            if figmaKeySet {
                                ConfirmButton(title: "Clear stored Figma token", message: "Clear the stored Figma token?") {
                                    Task {
                                        await post("project-figma", SecretConfigSave.figma(
                                            enabled: figmaEnabled, accountLabel: figmaAccountLabel, apiKey: "", clearApiKey: true
                                        ))
                                        figmaKey = ""
                                    }
                                }
                            }
                            if claudeTokenSet {
                                Text("A Claude token is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            SecureField("Claude token", text: $claudeToken)
                                .accessibilityLabel("Claude token")
                            Button("Save Claude token") {
                                Task {
                                    await post("project-claude", ["token": claudeToken])
                                    claudeToken = ""
                                }
                            }
                            .disabled(claudeToken.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                            if claudeTokenSet {
                                ConfirmButton(title: "Clear stored Claude token", message: "Claude runs in this project will use the account signed in on the server.") {
                                    Task {
                                        await post("project-claude", ["clearToken": true])
                                        claudeToken = ""
                                    }
                                }
                            }
                            if repoFolder {
                                Toggle("Give sessions their own worktrees", isOn: $repoWorktrees)
                                Button("Save several repositories") { Task { await post("project-repo-worktrees", ["enabled": repoWorktrees]) } }
                            }
                            TextField("Fetch interval minutes", text: $fetchMinutes)
                                .accessibilityLabel("Fetch interval minutes")
                            Toggle("Prefer Grok origin", isOn: $preferGrokOrigin)
                            TextField("Grok origin repo", text: $grokOriginRepo)
                                .accessibilityLabel("Grok origin repo")
                                .textInputAutocapitalization(.never)
                            grokOriginStatusRow
                            Button("Save fetch") {
                                Task {
                                    await post("project-fetch", [
                                        "repoFetchIntervalMinutes": Int(fetchMinutes) ?? 0,
                                        "preferGrokOrigin": preferGrokOrigin,
                                        "grokOriginRepo": grokOriginRepo,
                                    ])
                                }
                            }
                            Toggle("Test again before each merge", isOn: $retestBeforeMerge)
                            Button("Save merge queue") { Task { await post("project-merge", ["retestBeforeMerge": retestBeforeMerge]) } }
                            Toggle("Quick review of every pull request", isOn: $quickReview)
                            TextField("Sensitive paths, one per line", text: $sensitivePaths, axis: .vertical)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button("Save quick review") {
                                Task { await post("project-quick-review", ["enabled": quickReview, "sensitivePaths": sensitivePaths.split(separator: "\n").map(String.init)]) }
                            }
                            Toggle("Agent MCP always", isOn: $agentMCP)
                            Button("Save agent MCP") { Task { await post("project-agent-mcp", ["enabled": agentMCP]) } }
                            Toggle("Deploy enabled", isOn: $deployEnabled)
                            Button("Save deploy") { Task { await post("project-deploy-enabled", ["enabled": deployEnabled]) } }
                            ForEach(Array(slaRows.enumerated()), id: \.offset) { _, row in
                                Text("\(row["severity"]?.string ?? "") · first \(row["firstResponse"]?.string ?? "—") · resolve \(row["resolution"]?.string ?? "—")")
                                    .font(.caption)
                            }
                            TextField("SLA severity", text: $slaSeverity)
                                .accessibilityLabel("SLA severity")
                                .onChange(of: slaSeverity) { _, _ in fillSLAIfMatched() }
                            TextField("First response minutes", text: $slaFirst)
                                .accessibilityLabel("First response minutes")
                            TextField("Resolution minutes", text: $slaResolve)
                                .accessibilityLabel("Resolution minutes")
                            Button("Save SLA") {
                                Task { await saveSLA() }
                            }
                        }
                        Section("Errors and storage") {
                            Toggle("GCP errors", isOn: $gcpEnabled)
                            TextField("GCP project id", text: $gcpProject)
                                .accessibilityLabel("GCP project id")
                            TextField("GCP project number", text: $gcpProjectNumber)
                                .accessibilityLabel("GCP project number")
                            TextField("GCP service", text: $gcpService)
                                .accessibilityLabel("GCP service")
                            SecureField("GCP credentials file", text: $gcpCredentials)
                                .accessibilityLabel("GCP credentials file")
                            Button("Save GCP errors") {
                                Task {
                                    await post("project-errors-gcp", ConfigFieldSave.gcp(
                                        enabled: gcpEnabled,
                                        projectId: gcpProject,
                                        projectNumber: gcpProjectNumber,
                                        service: gcpService,
                                        credentialsFile: gcpCredentials,
                                        credentialsLoaded: gcpCredentialsLoaded
                                    ))
                                }
                            }
                            Toggle("Sentry", isOn: $sentryEnabled)
                            TextField("Sentry org", text: $sentryOrg)
                                .accessibilityLabel("Sentry org")
                            TextField("Sentry project", text: $sentryProject)
                                .accessibilityLabel("Sentry project")
                            TextField("Sentry base URL", text: $sentryBaseURL)
                                .accessibilityLabel("Sentry base URL")
                                .textInputAutocapitalization(.never)
                            if sentryTokenSet {
                                Text("A Sentry auth token is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            SecureField("Sentry auth token", text: $sentryToken)
                                .accessibilityLabel("Sentry auth token")
                            Button("Save Sentry") {
                                Task {
                                    await post("project-errors-sentry", SecretConfigSave.sentry(
                                        enabled: sentryEnabled,
                                        org: sentryOrg,
                                        sentryProject: sentryProject,
                                        baseURL: sentryBaseURL,
                                        authToken: sentryToken
                                    ))
                                    sentryToken = ""
                                }
                            }
                            if sentryTokenSet {
                                ConfirmButton(title: "Clear stored Sentry token", message: "Clear the stored Sentry auth token?") {
                                    Task {
                                        await post("project-errors-sentry", SecretConfigSave.sentry(
                                            enabled: sentryEnabled,
                                            org: sentryOrg,
                                            sentryProject: sentryProject,
                                            baseURL: sentryBaseURL,
                                            authToken: "",
                                            clearToken: true
                                        ))
                                        sentryToken = ""
                                    }
                                }
                            }
                            Toggle("Deploy errors", isOn: $deploysErrors)
                            TextField("Deploys project", text: $deploysProject)
                                .accessibilityLabel("Deploys project")
                                .textInputAutocapitalization(.never)
                            TextField("Location", text: $deploysLocation)
                                .accessibilityLabel("Location")
                                .textInputAutocapitalization(.never)
                            TextField("Deployment", text: $deploysDeployment)
                                .accessibilityLabel("Deployment")
                                .textInputAutocapitalization(.never)
                            if deploysTokenSet {
                                Text("A deploys.app token is stored.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            SecureField("Deploys API token", text: $deploysToken)
                                .accessibilityLabel("Deploys API token")
                            Button("Save deploy errors") {
                                Task {
                                    await post("project-errors-deploys", SecretConfigSave.deploys(
                                        enabled: deploysErrors,
                                        deploysProject: deploysProject,
                                        location: deploysLocation,
                                        deployment: deploysDeployment,
                                        apiToken: deploysToken
                                    ))
                                    deploysToken = ""
                                }
                            }
                            if deploysTokenSet {
                                ConfirmButton(title: "Clear stored deploys token", message: "Clear the stored deploys.app API token?") {
                                    Task {
                                        await post("project-errors-deploys", SecretConfigSave.deploys(
                                            enabled: deploysErrors,
                                            deploysProject: deploysProject,
                                            location: deploysLocation,
                                            deployment: deploysDeployment,
                                            apiToken: "",
                                            clearToken: true
                                        ))
                                        deploysToken = ""
                                    }
                                }
                            }
                            if model.gates?.canAdminConfig() == true {
                                Button("Generate deploys token") {
                                    Task { await generateDeploysToken() }
                                }
                            }
                            if let generateMessage {
                                Text(generateMessage).font(.caption)
                            }
                            Toggle("Investigate new errors", isOn: $errorWatch)
                            Stepper("At most \(errorWatchLimit) in 24 hours", value: $errorWatchLimit, in: 1...50)
                            Button("Save error watch") {
                                Task {
                                    await post("project-errors-watch", ["enabled": errorWatch, "dailyLimit": errorWatchLimit])
                                }
                            }
                            if !storageSource.isEmpty {
                                Text("Storage: \(storageSource)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            TextField("Storage backend", text: $storageBackend)
                                .accessibilityLabel("Storage backend")
                            TextField("Storage bucket", text: $projectStorageBucket)
                                .accessibilityLabel("Storage bucket")
                            TextField("Storage prefix", text: $projectStoragePrefix)
                                .accessibilityLabel("Storage prefix")
                            TextField("Storage folder id", text: $projectStorageFolder)
                                .accessibilityLabel("Storage folder id")
                            SecureField("Storage credentials file", text: $projectStorageCredentials)
                                .accessibilityLabel("Storage credentials file")
                            Button("Save project storage") { Task { await saveProjectStorage() } }
                            if storageSource == "disabled" {
                                Button(globalStorageConfigured ? "Re-enable inheritance" : "Clear disable") {
                                    Task { await post("project-storage", SecretConfigSave.storageAction("clear")) }
                                }
                                .accessibilityLabel(globalStorageConfigured ? "Re-enable inheritance" : "Clear disable")
                            } else if storageSource == "global" {
                                ConfirmButton(title: "Disable for this project", message: "Turn Files off for this project even if a global default is set?") {
                                    Task { await post("project-storage", SecretConfigSave.storageAction("disable")) }
                                }
                            }
                            if storageSource == "override" {
                                ConfirmButton(
                                    title: globalStorageConfigured ? "Clear override (use global)" : "Unlink storage",
                                    message: globalStorageConfigured
                                        ? "Clear this override and re-inherit the global default under an isolated path?"
                                        : "Unlink storage for this project? The Files page will turn off."
                                ) {
                                    Task { await post("project-storage", SecretConfigSave.storageAction("clear")) }
                                }
                            }
                        }
                        Section("Deploy policy and Actions") {
                            ForEach(Array(deployEnvRows.enumerated()), id: \.offset) { _, row in
                                Button {
                                    fillDeployEnv(row)
                                } label: {
                                    Text("\(row["name"]?.string ?? "") · timeout \(row["stepTimeoutMaxMs"]?.string ?? "—")")
                                        .font(.caption)
                                }
                                .accessibilityLabel("Load deploy environment \(row["name"]?.string ?? "")")
                            }
                            TextField("Environment", text: $deployEnv)
                                .accessibilityLabel("Environment")
                                .onChange(of: deployEnv) { _, _ in
                                    if let row = ConfigFieldSave.deployEnvRow(deployEnvRows, env: deployEnv) {
                                        fillDeployEnv(row)
                                    }
                                    fillDeployVarSecret()
                                }
                            TextField("Require capability", text: $deployRequireCapability)
                                .accessibilityLabel("Require capability")
                            TextField("Allowed refs", text: $deployAllowedRefs)
                                .accessibilityLabel("Allowed refs")
                            TextField("Step timeout max ms", text: $deployStepTimeout)
                                .accessibilityLabel("Step timeout max ms")
                            Button("Save environment") { Task { await saveDeployEnv() } }
                            Button("Remove environment") { Task { await post("project-deploy-env-remove", ["env": deployEnv]) } }
                            if let keys = ConfigFieldSave.deployEnvRow(deployEnvRows, env: deployEnv)?["keys"]?.array, !keys.isEmpty {
                                ForEach(Array(keys.enumerated()), id: \.offset) { _, key in
                                    Button {
                                        deployVarKey = key["key"]?.string ?? ""
                                        fillDeployVarSecret()
                                    } label: {
                                        Text("\(key["key"]?.string ?? "") · \(key["secret"]?.bool == true ? "redacted" : "plain")")
                                            .font(.caption)
                                    }
                                    .accessibilityLabel("Load deploy variable \(key["key"]?.string ?? "")")
                                }
                            }
                            TextField("Var key", text: $deployVarKey)
                                .accessibilityLabel("Var key")
                                .onChange(of: deployVarKey) { _, _ in fillDeployVarSecret() }
                            SecureField("Var value", text: $deployVarValue)
                                .accessibilityLabel("Var value")
                            Toggle("Redact var", isOn: $deployVarSecret)
                            Button("Save var") {
                                Task {
                                    await post("project-deploy-var", ConfigFieldSave.deployVar(
                                        env: deployEnv, key: deployVarKey, value: deployVarValue, secret: deployVarSecret
                                    ))
                                }
                            }
                            Button("Remove var") { Task { await post("project-deploy-var-remove", ["env": deployEnv, "key": deployVarKey]) } }
                            ForEach(Array(actionsRuleRows.enumerated()), id: \.offset) { _, rule in
                                Button {
                                    fillActionsRule(rule)
                                } label: {
                                    Text("\(rule["workflow"]?.string ?? "") · \(ConfigFieldSave.branchText(rule))")
                                        .font(.caption)
                                }
                                .accessibilityLabel("Load Actions rule \(rule["workflow"]?.string ?? "")")
                            }
                            TextField("Actions repo", text: $actionsRepo)
                                .accessibilityLabel("Actions repo")
                            TextField("Actions workflow", text: $actionsWorkflow)
                                .accessibilityLabel("Actions workflow")
                                .onChange(of: actionsWorkflow) { _, _ in fillActionsRuleIfMatched() }
                            TextField("Actions branches", text: $actionsBranches)
                                .accessibilityLabel("Actions branches")
                            Button("Save Actions rule") {
                                Task {
                                    await post("project-actions-rule", ConfigFieldSave.actionsRule(
                                        repo: actionsRepo,
                                        workflow: actionsWorkflow,
                                        branchesText: actionsBranches,
                                        loadedBranches: actionsBranchesLoaded
                                    ))
                                }
                            }
                            Button("Remove Actions rule") { Task { await post("project-actions-rule-remove", ["repo": actionsRepo, "workflow": actionsWorkflow]) } }
                        }
                        if let message { Text(message) }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project)
        .task { await load() }
    }

    private func load() async {
        guard model.gates?.isAdmin == true else { return }
        state.begin()
        do {
            guard let client = model.client else { throw APIClientError.signedOut }
            let snap = try await client.getJSON(UserAPI.path("config"), query: ["project": project])
            mappedChannels = SecretConfigSave.mappedChannels(snap["channels"]?.array ?? [], project: project)
            globalStorageConfigured = snap["storage"]?["configured"]?.bool ?? false
            if let item = snap["projects"]?.array?.first {
                disabled = item["disabled"]?.bool ?? false
                direct = item["directToPrimary"]?.bool ?? false
                safeTeam = item["safeTeamMode"]?.bool ?? false
                defaultMode = item["defaultMode"]?.string ?? ""
                caseKey = item["caseKey"]?.string ?? ""
                primaryBranch = item["primaryBranch"]?.string ?? ""
                cherryTargets = item["cherryPickTargets"]?.display ?? ""
                memberIds = (item["memberIds"]?.array ?? []).compactMap(\.string)
                allowedUserIds = (item["allowedUserIds"]?.array ?? []).compactMap(\.string)
                forcePushTargets = item["forcePushTargets"]?.bool ?? false
                if let tpl = item["safeTeamDefaultTemplate"] {
                    safeTeamTemplateLoaded = true
                    safeTeamDefaultTemplate = tpl.string ?? ""
                } else {
                    safeTeamTemplateLoaded = false
                    safeTeamDefaultTemplate = ""
                }
                preferGrokOrigin = item["preferGrokOrigin"]?.bool ?? false
                grokOriginRepo = item["grokOriginRepo"]?.string ?? ""
                agentMCP = item["agentMCPAlways"]?.bool ?? false
                quickReview = item["quickReview"]?.bool ?? false
                sensitivePaths = (item["sensitivePaths"]?.array ?? []).compactMap(\.string).joined(separator: "\n")
                retestBeforeMerge = item["retestBeforeMerge"]?.bool ?? false
                checksEnabled = item["checksEnabled"]?.bool ?? false
                checksReport = item["checksReport"]?.bool ?? false
                memoryEnabled = item["memoryEnabled"]?.bool ?? true
                claudeTokenSet = item["claudeTokenSet"]?.bool ?? false
                claudeToken = ""
                repoFolder = item["repoFolder"]?.bool ?? false
                repoWorktrees = item["repoWorktrees"]?.bool ?? false
                // Config GET sets repositories only for a folder Grok Work made.
                // repoFolder is true only for a folder a person made.
                showsRepositories = item["repositories"]?.array != nil
                folderRepos = item["repositories"]?.array ?? []
                githubAppMode = item["githubApp"]?["mode"]?.string ?? "default"
                githubAppUses = item["githubApp"]?["uses"]?.string ?? ""
                githubAppProblem = item["githubApp"]?["problem"]?.string ?? ""
                githubAppId = item["githubApp"]?["appId"]?.string ?? ""
                githubAppKeySet = item["githubApp"]?["keySet"]?.bool ?? false
                githubAppName = item["githubApp"]?["name"]?.string ?? ""
                githubAppURL = item["githubApp"]?["url"]?.string ?? ""
                githubAppKey = ""
                projectStorageBucket = item["storageBucket"]?.string ?? ""
                projectStoragePrefix = item["storagePrefix"]?.string ?? ""
                projectStorageFolder = item["storageDriveFolderId"]?.string ?? ""
                if let creds = ConfigFieldSave.credentialPath(item, keys: ["storageCredentialsFile", "credentialsFile"]) {
                    projectStorageCredentialsLoaded = true
                    projectStorageCredentials = creds
                } else {
                    projectStorageCredentialsLoaded = false
                    projectStorageCredentials = ""
                }
                if let creds = ConfigFieldSave.credentialPath(item, keys: ["gcpCredentialsFile"]) {
                    gcpCredentialsLoaded = true
                    gcpCredentials = creds
                } else {
                    gcpCredentialsLoaded = false
                    gcpCredentials = ""
                }
                deployEnvRows = item["deployEnvs"]?.array ?? []
                if deployEnv.isEmpty, let first = deployEnvRows.first {
                    fillDeployEnv(first)
                } else if let row = ConfigFieldSave.deployEnvRow(deployEnvRows, env: deployEnv) {
                    fillDeployEnv(row)
                }
                fillDeployVarSecret()
                actionsRuleRows = ConfigFieldSave.actionsRules(from: item)
                if actionsWorkflow.isEmpty, let first = actionsRuleRows.first {
                    fillActionsRule(first)
                } else {
                    fillActionsRuleIfMatched()
                }
                linearEnabled = item["linearEnabled"]?.bool ?? false
                linearTeam = item["linearTeamKey"]?.string ?? ""
                linearKeySet = item["linearAPIKeySet"]?.bool ?? false
                clickUpEnabled = item["clickUpEnabled"]?.bool ?? false
                clickUpKeySet = item["clickUpAPIKeySet"]?.bool ?? false
                clickUpWorkspaceId = item["clickUpWorkspaceId"]?.string ?? ""
                clickUpListId = item["clickUpListId"]?.string ?? ""
                if let loaded = item["clickUpCustomIdPrefix"] ?? item["customIdPrefix"] {
                    clickUpPrefixLoaded = true
                    clickUpCustomIdPrefix = loaded.string ?? ""
                } else {
                    clickUpPrefixLoaded = false
                    clickUpCustomIdPrefix = ""
                }
                figmaEnabled = item["figmaEnabled"]?.bool ?? false
                figmaAccountLabel = item["figmaAccountLabel"]?.string ?? ""
                figmaKeySet = item["figmaAPIKeySet"]?.bool ?? false
                githubRepos = (item["githubRepos"]?.array ?? []).compactMap { repo in
                    let owner = repo["owner"]?.string ?? ""
                    let name = repo["repo"]?.string ?? ""
                    if owner.isEmpty || name.isEmpty { return nil }
                    return "\(owner)/\(name)"
                }
                githubRepo = ""
                if let n = item["repoFetchIntervalMinutes"]?.int { fetchMinutes = String(n) }
                deployEnabled = item["deployEnabled"]?.bool ?? false
                gcpEnabled = item["gcpErrorsEnabled"]?.bool ?? false
                gcpProject = item["gcpProjectId"]?.string ?? ""
                gcpProjectNumber = item["gcpProjectNumber"]?.string ?? ""
                gcpService = item["gcpService"]?.string ?? ""
                sentryEnabled = item["sentryEnabled"]?.bool ?? false
                sentryOrg = item["sentryOrg"]?.string ?? ""
                sentryProject = item["sentryProject"]?.string ?? ""
                sentryBaseURL = item["sentryBaseURL"]?.string ?? ""
                sentryTokenSet = item["sentryAuthTokenSet"]?.bool ?? false
                deploysErrors = item["deploysErrorsEnabled"]?.bool ?? false
                deploysProject = item["deploysErrorsProject"]?.string ?? ""
                deploysLocation = item["deploysErrorsLocation"]?.string ?? ""
                deploysDeployment = item["deploysErrorsDeployment"]?.string ?? ""
                deploysTokenSet = item["deploysAPITokenSet"]?.bool ?? false
                errorWatch = item["errorWatchEnabled"]?.bool ?? false
                errorWatchLimit = item["errorWatchLimit"]?.int ?? 5
                storageBackend = item["storageBackend"]?.string ?? ""
                storageSource = item["storageSource"]?.string ?? ""
                preferredChannelId = item["discordChannelID"]?.string ?? ""
                projectGuildId = item["discordGuildID"]?.string ?? ""
                slaRows = item["sla"]?.array ?? []
                if let first = slaRows.first(where: { ($0["firstResponse"]?.string ?? "").isEmpty == false || ($0["resolution"]?.string ?? "").isEmpty == false }) ?? slaRows.first {
                    slaSeverity = first["severity"]?.string ?? slaSeverity
                    slaFirst = first["firstResponse"]?.string ?? ""
                    slaResolve = first["resolution"]?.string ?? ""
                }
                teamRows = item["teams"]?.array ?? []
                if teamKey.isEmpty, let first = teamRows.first {
                    fillTeam(first)
                } else {
                    fillTeamIfMatched()
                }
                capabilityRows = item["capabilityByUser"]?.array ?? []
                fillCapabilityTemplate()
            }
            state = .loaded(snap)
            await probeGrokOrigin()
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    @ViewBuilder
    private var grokOriginStatusRow: some View {
        if grokOriginChecking {
            Text("Grok Origin: checking")
                .font(.caption)
                .foregroundStyle(.secondary)
        } else if let status = grokOriginStatus {
            VStack(alignment: .leading, spacing: 4) {
                Text("Grok Origin: \(status.displayLabel)")
                    .font(.caption)
                    .foregroundStyle(status.state == "failed" ? Color.red : Color.secondary)
                if status.state == "failed", let detail = status.detail, !detail.isEmpty {
                    Text(detail).font(.caption2).foregroundStyle(.secondary)
                }
            }
            .accessibilityElement(children: .combine)
        }
    }

    private func probeGrokOrigin() async {
        grokOriginChecking = true
        defer { grokOriginChecking = false }
        do {
            grokOriginStatus = try await model.get(UserAPI.path("config", "projects", project, "grok-origin"))
        } catch {
            grokOriginStatus = GrokOriginStatus(state: "failed", label: "not connected", detail: error.localizedDescription)
        }
    }

    private func saveTeam() async {
        if !teamLabelLoaded && !teamCapsLoaded {
            fillTeamIfMatched()
        }
        await post("project-team-set", ConfigFieldSave.team(
            key: teamKey,
            label: teamLabel,
            labelLoaded: teamLabelLoaded,
            capabilities: teamCaps,
            capabilitiesLoaded: teamCapsLoaded
        ))
    }

    private func fillTeam(_ row: JSONValue) {
        teamKey = row["key"]?.string ?? teamKey
        if let label = row["label"] {
            teamLabelLoaded = true
            teamLabel = label.string ?? ""
        } else {
            teamLabelLoaded = false
            teamLabel = ""
        }
        if let caps = row["capabilities"] {
            teamCapsLoaded = true
            teamCaps = caps.string ?? ""
        } else {
            teamCapsLoaded = false
            teamCaps = ""
        }
    }

    private func fillTeamIfMatched() {
        if let row = ConfigFieldSave.teamRow(teamRows, key: teamKey) {
            fillTeam(row)
        } else if teamLabelLoaded || teamCapsLoaded {
            teamLabelLoaded = false
            teamCapsLoaded = false
            teamLabel = ""
            teamCaps = "builder"
        }
    }

    private func fillCapabilityTemplate() {
        if let template = ConfigFieldSave.capabilityTemplate(capabilityRows, id: capUser) {
            capTemplateLoaded = true
            capTemplate = template
        } else if capTemplateLoaded {
            capTemplateLoaded = false
            capTemplate = "builder"
        }
    }

    private func fillSLAIfMatched() {
        guard let row = ConfigFieldSave.slaRow(slaRows, severity: slaSeverity) else { return }
        slaFirst = row["firstResponse"]?.string ?? ""
        slaResolve = row["resolution"]?.string ?? ""
    }

    private func saveSLA() async {
        var sla: [String: Any] = [:]
        for row in slaRows {
            let severity = row["severity"]?.string ?? ""
            guard !severity.isEmpty else { continue }
            var target: [String: Any] = [:]
            if severity == slaSeverity {
                if let n = Int(slaFirst) { target["firstResponseMinutes"] = n }
                if let n = Int(slaResolve) { target["resolutionMinutes"] = n }
            } else {
                if let n = row["firstResponse"]?.int ?? Int(row["firstResponse"]?.string ?? "") { target["firstResponseMinutes"] = n }
                if let n = row["resolution"]?.int ?? Int(row["resolution"]?.string ?? "") { target["resolutionMinutes"] = n }
            }
            sla[severity] = target
        }
        if sla[slaSeverity] == nil {
            sla[slaSeverity] = [
                "firstResponseMinutes": Int(slaFirst) ?? 0,
                "resolutionMinutes": Int(slaResolve) ?? 0,
            ]
        }
        await post("project-sla", ["sla": sla])
    }

    private func saveProjectStorage() async {
        await post("project-storage", ConfigFieldSave.storage(
            backend: storageBackend,
            bucket: projectStorageBucket,
            prefix: projectStoragePrefix,
            folderId: projectStorageFolder,
            credentialsFile: projectStorageCredentials,
            credentialsLoaded: projectStorageCredentialsLoaded
        ))
    }

    private func saveDeployEnv() async {
        let row = ConfigFieldSave.deployEnvRow(deployEnvRows, env: deployEnv)
        if let row {
            if deployRequireCapability.isEmpty { deployRequireCapability = row["requireCapability"]?.string ?? "" }
            if deployAllowedRefs.isEmpty { deployAllowedRefs = row["allowedRefs"]?.string ?? "" }
        }
        let refs = deployAllowedRefs.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        await post("project-deploy-env", ConfigFieldSave.deployEnv(
            env: deployEnv,
            requireCapability: deployRequireCapability,
            allowedRefs: refs,
            stepTimeout: deployStepTimeout,
            loadedTimeoutMs: row?["stepTimeoutMaxMs"]?.int
        ))
    }

    private func fillDeployEnv(_ row: JSONValue) {
        deployEnv = row["name"]?.string ?? deployEnv
        deployRequireCapability = row["requireCapability"]?.string ?? ""
        deployAllowedRefs = row["allowedRefs"]?.string ?? ""
        if let n = row["stepTimeoutMaxMs"]?.int {
            deployStepTimeout = String(n)
        } else {
            deployStepTimeout = ""
        }
        fillDeployVarSecret()
    }

    private func fillDeployVarSecret() {
        if let secret = ConfigFieldSave.deployVarSecret(rows: deployEnvRows, env: deployEnv, key: deployVarKey) {
            deployVarSecret = secret
            deployVarSecretLoaded = true
        } else {
            deployVarSecret = true
            deployVarSecretLoaded = false
        }
    }

    private func fillActionsRule(_ rule: JSONValue) {
        actionsRepo = rule["repo"]?.string ?? ""
        actionsWorkflow = rule["workflow"]?.string ?? ""
        actionsBranches = ConfigFieldSave.branchText(rule)
        actionsBranchesLoaded = ConfigFieldSave.branches(from: actionsBranches)
    }

    private func fillActionsRuleIfMatched() {
        let workflow = actionsWorkflow.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !workflow.isEmpty else { return }
        if let rule = actionsRuleRows.first(where: {
            ($0["workflow"]?.string ?? "") == workflow && (($0["repo"]?.string ?? "").isEmpty || ($0["repo"]?.string ?? "") == actionsRepo)
        }) {
            fillActionsRule(rule)
        }
    }

    private func generateDeploysToken() async {
        guard model.gates?.canAdminConfig() == true else { return }
        do {
            let result: JSONValue = try await model.post(UserAPI.path("config", "project-errors-deploys-generate-token"), body: [
                "project": project,
                "enabled": deploysErrors,
                "deploysProject": deploysProject,
                "location": deploysLocation,
                "deployment": deploysDeployment,
            ])
            deploysTokenSet = result["deploysAPITokenSet"]?.bool ?? true
            if let expiry = result["expiresAt"]?.string, !expiry.isEmpty {
                generateMessage = "Deploys token stored. Expires \(expiry)."
            } else {
                generateMessage = "Deploys token stored."
            }
            await load()
        } catch {
            generateMessage = error.localizedDescription
        }
    }

    private func addGitHubRepo() {
        let value = githubRepo.trimmingCharacters(in: .whitespacesAndNewlines)
        let parts = value.split(separator: "/").map(String.init)
        guard parts.count == 2, !parts[0].isEmpty, !parts[1].isEmpty else { return }
        let repo = "\(parts[0])/\(parts[1])"
        if !githubRepos.contains(repo) { githubRepos.append(repo) }
        githubRepo = ""
    }

    private func saveGitHub() async {
        addGitHubRepo()
        let repos = githubRepos.compactMap { value -> [String: String]? in
            let parts = value.split(separator: "/").map(String.init)
            guard parts.count == 2 else { return nil }
            return ["owner": parts[0], "repo": parts[1]]
        }
        await post("project-github", ["repos": repos])
    }

    private var projectGitHubAppLabel: String {
        if githubAppMode == "own" { return githubAppName.isEmpty ? "Its own app" : githubAppName }
        if githubAppMode == "off" { return "No app" }
        return githubAppUses.isEmpty ? "No app is set up" : githubAppUses
    }

    private func saveProjectGitHubApp() async {
        var body: [String: Any] = [
            "mode": "own",
            "appId": githubAppId.trimmingCharacters(in: .whitespacesAndNewlines),
        ]
        let key = githubAppKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if !key.isEmpty { body["privateKey"] = key }
        body["project"] = project
        do {
            _ = try await model.post(UserAPI.path("config", "project-github-app"), body: body) as OKResponse
            githubAppKey = ""
            githubAppPlaces = []
            githubAppChecked = false
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func checkProjectGitHubApp() async {
        do {
            let got: JSONValue = try await model.post(UserAPI.path("config", "github-app-check"), body: ["project": project])
            githubAppPlaces = got["repos"]?.array ?? []
            githubAppChecked = true
            await load()
        } catch {
            message = error.localizedDescription
        }
    }

    private func addProjectRepo() async {
        do {
            _ = try await model.post(UserAPI.path("config", "project-repo-add"), body: [
                "project": project,
                "remote": addRepoRemote.trimmingCharacters(in: .whitespacesAndNewlines),
                "branch": addRepoBranch.trimmingCharacters(in: .whitespacesAndNewlines),
            ]) as OKResponse
            addRepoRemote = ""
            addRepoBranch = ""
            await load()
        } catch {
            message = error.localizedDescription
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
