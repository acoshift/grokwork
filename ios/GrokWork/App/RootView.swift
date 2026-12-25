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
            NavigationStack(path: $path) {
                HomeView()
                    .navigationDestination(for: Route.self, destination: destination)
            }
            .tabItem { Label("Projects", systemImage: "square.grid.2x2") }
            .tag(AppTab.projects)

            NavigationStack {
                TodayView(project: nil)
                    .navigationDestination(for: Route.self, destination: destination)
            }
            .tabItem { Label("Today", systemImage: "sun.max") }
            .tag(AppTab.today)

            NavigationStack {
                InboxView()
                    .navigationDestination(for: Route.self, destination: destination)
            }
            .tabItem { Label("Inbox", systemImage: "tray") }
            .badge(model.inboxUnread)
            .tag(AppTab.inbox)

            NavigationStack {
                SearchView()
                    .navigationDestination(for: Route.self, destination: destination)
            }
            .tabItem { Label("Search", systemImage: "magnifyingglass") }
            .tag(AppTab.search)

            NavigationStack {
                MoreView()
                    .navigationDestination(for: Route.self, destination: destination)
            }
            .tabItem { Label("More", systemImage: "ellipsis.circle") }
            .tag(AppTab.more)
        }
        .overlay(alignment: .bottom) {
            if let id = model.focusedSessionId {
                FocusBanner(sessionId: id)
                    .padding(.bottom, 56)
            }
        }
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

struct FocusBanner: View {
    @Environment(AppModel.self) private var model
    var sessionId: String

    var body: some View {
        GlassChrome {
            HStack {
                VStack(alignment: .leading) {
                    Text("Focused session")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Text(SessionTitle.banner(goal: model.focusedGoal, caseKey: model.focusedCaseKey, fallback: sessionId))
                        .font(.caption)
                        .lineLimit(1)
                }
                Spacer()
                NavigationLink("Open", value: Route.session(sessionId))
                    .accessibilityLabel("Open focused session")
                Button("Unfocus") {
                    Task { await model.unfocus() }
                }
                .buttonStyle(.glass)
                .accessibilityLabel("Unfocus session")
            }
        }
        .padding(.horizontal)
    }
}

struct MoreView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        List {
            NavigationLink("Sessions", value: Route.sessions)
            NavigationLink("Cases", value: Route.cases(nil))
            NavigationLink("Ship", value: Route.ship(nil))
            NavigationLink("Reviews", value: Route.reviews)
            NavigationLink("Deploys", value: Route.deploys(nil))
            NavigationLink("Worktrees", value: Route.worktrees(nil))
            NavigationLink("Spend", value: Route.spend(nil))
            NavigationLink("History", value: Route.history)
            NavigationLink("Account", value: Route.account)
            if model.gates?.isAdmin == true {
                NavigationLink("Config", value: Route.config)
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("More")
    }
}
