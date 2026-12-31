import SwiftUI

enum Route: Hashable {
    case project(String)
    case session(String)
    case sessionDiff(String)
    case cases(String?)
    case caseKey(String)
    case issues(String)
    case issue(String, Int, String, String)
    case linear(String)
    case linearIssue(String, String)
    case clickup(String)
    case clickupTask(String, String)
    case errors(String)
    case error(String, String, String, String, String)
    case ship(String?)
    case oldPulls(String?)
    case pr(String, String, Int)
    case prDiff(String, String, Int)
    case prAsk(String, String, String, Int)
    case commits(String)
    case commit(String, String, String, String)
    case commitDiff(String, String, String, String)
    case code(String)
    case codeAt(String, String, String, String)
    case deploys(String?)
    case deploy(String, String)
    case actions(String)
    case actionRun(String, Int, String, String)
    case files(String)
    case worktrees(String?)
    case spend(String?)
    case today(String)
    case sessions(String?)
    case reviews
    case account
    case config
    case configProject(String)
    case cherryPick(String, String)
    case projectAgent(String)
    case memory(String)
    case schedules(String)
    case schedule(String, String)
    case note(String, String, Int?)
    case folder(String)
    case folderFile(String, String)
    case folderChange(String, String)
    case checks(String)
    case checkRun(String, String)
    case checksFile(String)
}

struct RootView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.horizontalSizeClass) private var width
    @State private var router = Router()

    var body: some View {
        Group {
            if model.signedIn {
                signedIn
            } else if let failure = model.restoreFailure {
                ContentUnavailableView {
                    Label("Could not reach your host", systemImage: "wifi.exclamationmark")
                } description: {
                    Text(failure)
                } actions: {
                    Button("Try Again") { model.restore() }.buttonStyle(.borderedProminent)
                    Button("Use another host") { model.forgetHost() }
                }
            } else if model.restoring {
                ProgressView().controlSize(.large).frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                LoginView()
            }
        }
        .environment(router)
        .onChange(of: model.pendingLink) { _, link in
            guard let link else { return }
            router.open(link)
            model.pendingLink = nil
        }
        .onChange(of: model.pendingRoute) { _, route in
            guard let route else { return }
            router.open(route)
            model.pendingRoute = nil
        }
        .onChange(of: model.signedIn) { _, signedIn in
            // The next person starts from their own home, not from this path.
            if !signedIn { router.tab = .home; router.paths = [:]; router.composing = nil }
        }
        .task {
            if model.signedIn {
                await model.refreshIdentity()
            }
        }
    }

    private var signedIn: some View {
        TabView(selection: $router.tab) {
            Tab("Home", systemImage: "house", value: AppTab.home) { stack(.home) { HomeView() } }
            Tab("Sessions", systemImage: "bubble.left.and.bubble.right", value: AppTab.sessions) { stack(.sessions) { SessionsView(project: nil) } }
            Tab("Projects", systemImage: "square.grid.2x2", value: AppTab.projects) { stack(.projects) { ProjectsView() } }
            Tab("Inbox", systemImage: "tray", value: AppTab.inbox) { stack(.inbox) { InboxView() } }
                .badge(model.inboxUnread)
            Tab("Search", systemImage: "magnifyingglass", value: AppTab.search, role: .search) { stack(.search) { SearchView() } }
        }
        .focusedSessionAccessory(router.showsActionBar ? nil : model.focusedSessionId)
        .sheet(item: $router.composing) { StartSessionView(draft: $0) }
        .alert("That did not work", isPresented: Binding(get: { model.refusal != nil }, set: { if !$0 { model.refusal = nil } })) {
            Button("OK") {}
        } message: {
            Text(model.refusal ?? "")
        }
    }

    private func stack(_ tab: AppTab, @ViewBuilder root: () -> some View) -> some View {
        NavigationStack(path: router.path(tab)) {
            root().navigationDestination(for: Route.self) { route in
                destination(route)
                    // A wide screen has its tabs at the top, clear of the actions.
                    .toolbar(route.hasActionBar && width == .compact ? .hidden : .automatic, for: .tabBar)
            }
        }
    }

    @ViewBuilder
    private func destination(_ route: Route) -> some View {
        switch route {
        case .project(let p): ProjectHomeView(project: p)
        case .today(let p): TodayView(project: p)
        case .session(let id): SessionDetailView(sessionId: id)
        case .sessionDiff(let id): DiffReviewView(kind: .session(id))
        case .cases(let p): CasesView(project: p)
        case .caseKey(let key): CaseDetailView(key: key, sessionId: nil)
        case .issues(let p): IssuesView(project: p)
        case .issue(let p, let n, let owner, let repo): IssueDetailView(project: p, number: n, owner: owner, repo: repo)
        case .linear(let p): LinearView(project: p)
        case .linearIssue(let p, let id): LinearDetailView(project: p, identifier: id)
        case .clickup(let p): ClickUpView(project: p)
        case .clickupTask(let p, let id): ClickUpDetailView(project: p, taskId: id)
        case .errors(let p): ErrorsView(project: p)
        case .error(let p, let src, let id, let location, let name): ErrorDetailView(project: p, src: src, errorId: id, location: location, name: name)
        case .ship(let p): ShipView(project: p)
        case .oldPulls(let p): ShipView(project: p, show: "old")
        case .pr(let o, let r, let n): PRDetailView(owner: o, repo: r, number: n)
        case .prAsk(let p, let o, let r, let n): PRAskView(project: p, owner: o, repo: r, number: n)
        case .prDiff(let o, let r, let n): DiffReviewView(kind: .pr(o, r, n))
        case .commits(let p): CommitsView(project: p)
        case .commit(let p, let sha, let owner, let repo): CommitDetailView(project: p, sha: sha, owner: owner, repo: repo)
        case .commitDiff(let p, let sha, let owner, let repo): DiffReviewView(kind: .commit(p, sha, owner, repo))
        case .code(let p): CodeView(project: p)
        case .codeAt(let p, let sha, let owner, let repo): CodeView(project: p, owner: owner, repo: repo, commit: sha)
        case .deploys(let p): DeploysView(project: p)
        case .deploy(let p, let id): DeployDetailView(project: p, runId: id)
        case .actions(let p): ActionsView(project: p)
        case .actionRun(let p, let id, let owner, let repo): ActionRunView(project: p, runId: id, owner: owner, repo: repo)
        case .files(let p): FilesView(project: p)
        case .worktrees(let p): WorktreesView(project: p)
        case .spend(let p): SpendView(project: p)
        case .sessions(let p): SessionsView(project: p)
        case .reviews: ReviewsView()
        case .account: AccountView()
        case .config: ConfigView()
        case .configProject(let p): ConfigProjectView(project: p)
        case .cherryPick(let p, let id): CherryPickView(project: p, jobId: id)
        case .projectAgent(let p): ProjectAgentView(project: p)
        case .memory(let p): MemoryView(project: p)
        case .schedules(let p): SchedulesView(project: p)
        case .schedule(let p, let id): ScheduleView(project: p, id: id)
        case .note(let p, let name, let trashed): NoteView(project: p, name: name, trashed: trashed)
        case .folder(let p): FolderView(project: p)
        case .folderFile(let p, let path): FolderFileView(project: p, path: path)
        case .folderChange(let p, let id): FolderChangeView(project: p, id: id)
        case .checks(let p): ChecksBoardView(project: p)
        case .checkRun(let p, let id): ChecksRunView(project: p, runId: id)
        case .checksFile(let p): ChecksFileView(project: p)
        }
    }
}

private extension View {
    @ViewBuilder
    func focusedSessionAccessory(_ sessionId: String?) -> some View {
        if #available(iOS 26.1, *) {
            tabViewBottomAccessory(isEnabled: sessionId != nil) {
                if let sessionId { FocusBanner(sessionId: sessionId) }
            }
        } else {
            overlay(alignment: .bottom) {
                if let sessionId {
                    FocusBanner(sessionId: sessionId)
                        .padding(.vertical, 8)
                        .glassEffect(.regular, in: .capsule)
                        .padding(.horizontal)
                        .padding(.bottom, 56)
                }
            }
        }
    }
}

struct FocusBanner: View {
    @Environment(AppModel.self) private var model
    var sessionId: String

    var body: some View {
        HStack(spacing: 12) {
            Button {
                model.pendingLink = .session(sessionId)
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "scope").foregroundStyle(.tint)
                    VStack(alignment: .leading, spacing: 0) {
                        Text("Following").font(.caption2).foregroundStyle(.secondary)
                        Text(SessionTitle.banner(goal: model.focusedGoal, caseKey: model.focusedCaseKey, fallback: sessionId))
                            .font(.subheadline)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 0)
                }
                .contentShape(.rect)
            }
            .accessibilityLabel("Open focused session")
            Button {
                Task { await model.unfocus() }
            } label: {
                Image(systemName: "xmark").font(.body.weight(.semibold)).foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .contentShape(.rect)
            }
            .accessibilityLabel("Unfocus session")
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 16)
        // The system gives this bar a fixed height.
        .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    }
}

/// A list row that opens a screen, with its icon.
struct RouteRow: View {
    let title: String
    let icon: String
    let route: Route

    init(_ title: String, _ icon: String, _ route: Route) {
        self.title = title
        self.icon = icon
        self.route = route
    }

    var body: some View {
        NavigationLink(value: route) { Label(title, systemImage: icon) }
    }
}
