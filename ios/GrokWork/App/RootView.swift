import SwiftUI

enum AppTab: Hashable {
    case projects, today, inbox, search, more
}

enum Route: Hashable {
    case project(String)
    case projectSection(String, String)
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
    case sessions
    case history
    case historyDetail(String)
    case reviews
    case account
    case config
    case configProject(String)
    case cherryPick(String, String)
    case start(String)
    case newCase(String)
    case newIssue(String, String, String)
    case projectAgent(String)
}

struct RootView: View {
    @Environment(AppModel.self) private var model
    @State private var tab: AppTab = .projects
    @State private var path: [Route] = []

    var body: some View {
        Group {
            if model.signedIn {
                signedIn
            } else {
                LoginView()
            }
        }
        .onChange(of: model.pendingLink) { _, link in
            guard let link else { return }
            open(link)
            model.pendingLink = nil
        }
        .task {
            if model.signedIn {
                await model.refreshIdentity()
            }
        }
    }

    private var signedIn: some View {
        TabView(selection: $tab) {
            Tab("Projects", systemImage: "square.grid.2x2", value: AppTab.projects) {
                NavigationStack(path: $path) {
                    HomeView()
                        .navigationDestination(for: Route.self, destination: destination)
                }
            }
            Tab("Today", systemImage: "sun.max", value: AppTab.today) {
                NavigationStack {
                    TodayView(project: nil)
                        .navigationDestination(for: Route.self, destination: destination)
                }
            }
            Tab("Inbox", systemImage: "tray", value: AppTab.inbox) {
                NavigationStack {
                    InboxView()
                        .navigationDestination(for: Route.self, destination: destination)
                }
            }
            .badge(model.inboxUnread)
            Tab("More", systemImage: "ellipsis", value: AppTab.more) {
                NavigationStack {
                    MoreView()
                        .navigationDestination(for: Route.self, destination: destination)
                }
            }
            Tab("Search", systemImage: "magnifyingglass", value: AppTab.search, role: .search) {
                NavigationStack {
                    SearchView()
                        .navigationDestination(for: Route.self, destination: destination)
                }
            }
        }
        .focusedSessionAccessory(model.focusedSessionId)
    }

    @ViewBuilder
    private func destination(_ route: Route) -> some View {
        switch route {
        case .project(let p): ProjectHomeView(project: p)
        case .projectSection(let p, let s): ProjectSectionView(project: p, section: s)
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
        case .sessions: SessionsView(project: nil)
        case .history: HistoryView()
        case .historyDetail(let id): HistoryDetailView(threadId: id)
        case .reviews: ReviewsView()
        case .account: AccountView()
        case .config: ConfigView()
        case .configProject(let p): ConfigProjectView(project: p)
        case .cherryPick(let p, let id): CherryPickView(project: p, jobId: id)
        case .start(let p): StartSessionView(project: p)
        case .newCase(let p): NewCaseView(project: p)
        case .newIssue(let p, let owner, let repo): NewIssueView(project: p, owner: owner, repo: repo)
        case .projectAgent(let p): ProjectAgentView(project: p)
        }
    }

    private func open(_ link: DeepLink) {
        tab = .projects
        switch link {
        case .session(let id):
            path = [.session(id)]
        case .caseKey(let key):
            path = [.caseKey(key)]
        case .pr(let o, let r, let n):
            path = [.pr(o, r, n)]
        case .deploy(let p, let id):
            path = [.deploy(p, id)]
        case .projectDeploys(let p):
            path = [.deploys(p)]
        case .inbox:
            tab = .inbox
        case .unknown:
            break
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
                        Text("Focused session").font(.caption2).foregroundStyle(.secondary)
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

struct MoreView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        List {
            Section("Work") {
                RouteRow("Sessions", "bubble.left.and.bubble.right", .sessions)
                RouteRow("Cases", "lifepreserver", .cases(nil))
                RouteRow("Ship", "shippingbox", .ship(nil))
                RouteRow("Reviews", "checkmark.seal", .reviews)
                RouteRow("Deploys", "paperplane", .deploys(nil))
            }
            Section("Activity") {
                RouteRow("History", "clock.arrow.circlepath", .history)
                RouteRow("Spend", "chart.bar", .spend(nil))
                RouteRow("Worktrees", "arrow.triangle.branch", .worktrees(nil))
            }
            Section {
                RouteRow("Account", "person.crop.circle", .account)
                if model.gates?.isAdmin == true {
                    RouteRow("Config", "gearshape", .config)
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("More")
    }
}
