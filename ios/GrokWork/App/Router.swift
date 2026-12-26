import SwiftUI

enum AppTab: Hashable, CaseIterable {
    case home, sessions, projects, inbox, search
}

/// Where the person is. Each tab keeps its own path, so opening a row from the
/// inbox or a search leads back to that inbox or search.
@MainActor
@Observable
final class Router {
    var tab: AppTab = .home
    var paths: [AppTab: [Route]] = [:]
    var composing: SessionDraft?

    func path(_ tab: AppTab) -> Binding<[Route]> {
        Binding(get: { self.paths[tab] ?? [] }, set: { self.paths[tab] = $0 })
    }

    func open(_ route: Route) {
        paths[tab] = RoutePath.opening(route, on: paths[tab] ?? [])
    }

    func open(_ link: DeepLink) {
        if link == .inbox {
            tab = .inbox
            paths[.inbox] = []
        } else if let route = Route(link) {
            open(route)
        }
    }

    /// The screen in front has its own bar at the bottom.
    var showsActionBar: Bool { paths[tab]?.last?.hasActionBar == true }
}

/// What the new-session sheet opens with. No project means the person picks one.
struct SessionDraft: Identifiable, Hashable {
    var project: String?
    var id: String { project ?? "" }
}

enum RoutePath {
    /// Going to a screen that is already open goes back to it, so two screens
    /// that link to each other do not pile up.
    static func opening(_ route: Route, on path: [Route]) -> [Route] {
        if let at = path.firstIndex(of: route) { return Array(path[...at]) }
        return path + [route]
    }
}

extension Route {
    init?(_ link: DeepLink) {
        switch link {
        case .session(let id): self = .session(id)
        case .caseKey(let key): self = .caseKey(key)
        case .pr(let owner, let repo, let number): self = .pr(owner, repo, number)
        case .deploy(let project, let id): self = .deploy(project, id)
        case .projectDeploys(let project): self = .deploys(project)
        case .inbox, .unknown: return nil
        }
    }

    /// Screens that trade the tab bar for their own actions.
    var hasActionBar: Bool {
        switch self {
        case .session, .pr, .prAsk, .caseKey, .issue, .linearIssue, .clickupTask, .error, .projectAgent: true
        default: false
        }
    }
}
