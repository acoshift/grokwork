import Foundation

enum DeepLink: Equatable, Hashable {
    case session(String)
    case caseKey(String)
    case pr(owner: String, repo: String, number: Int)
    case deploy(project: String, runId: String)
    case projectDeploys(String)
    case inbox
    case unknown

    static func parse(_ url: URL) -> DeepLink {
        if url.scheme == "grokwork" {
            return parseGrokwork(url)
        }
        if url.scheme == nil || url.scheme?.isEmpty == true {
            return parsePath(url.path.isEmpty ? url.absoluteString : url.path)
        }
        return parsePath(url.path)
    }

    static func parse(_ raw: String) -> DeepLink {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.hasPrefix("/") {
            return parsePath(trimmed)
        }
        if let url = URL(string: trimmed) {
            return parse(url)
        }
        return .unknown
    }

    static func parseNotification(_ userInfo: [AnyHashable: Any]) -> DeepLink {
        let kind = (userInfo["kind"] as? String) ?? ""
        let unit = (userInfo["unitId"] as? String) ?? (userInfo["sessionId"] as? String) ?? ""
        let urlString = userInfo["url"] as? String
        if let urlString, !urlString.isEmpty {
            let parsed = parse(urlString)
            if parsed != .unknown { return parsed }
        }
        switch kind {
        case "run.done", "sla.breached":
            return unit.isEmpty ? .inbox : .session(unit)
        case "review.requested":
            if let owner = userInfo["owner"] as? String,
               let repo = userInfo["repo"] as? String,
               let number = userInfo["number"] as? Int {
                return .pr(owner: owner, repo: repo, number: number)
            }
            return .inbox
        case "deploy.done":
            if let project = userInfo["project"] as? String, let run = userInfo["runId"] as? String, !run.isEmpty {
                return .deploy(project: project, runId: run)
            }
            if let project = userInfo["project"] as? String {
                return .projectDeploys(project)
            }
            return .inbox
        default:
            return unit.isEmpty ? .inbox : .session(unit)
        }
    }

    private static func parseGrokwork(_ url: URL) -> DeepLink {
        let host = url.host ?? ""
        let parts = url.path.split(separator: "/").map(String.init)
        switch host {
        case "session", "sessions":
            if let id = parts.first { return .session(id) }
        case "pr", "prs":
            if parts.count >= 3, let n = Int(parts[2]) {
                return .pr(owner: parts[0], repo: parts[1], number: n)
            }
        case "deploy", "deploys":
            if parts.count >= 2 { return .deploy(project: parts[0], runId: parts[1]) }
            if let project = parts.first { return .projectDeploys(project) }
        case "inbox":
            return .inbox
        default:
            break
        }
        return parsePath("/" + ([host] + parts).joined(separator: "/"))
    }

    static func parsePath(_ path: String) -> DeepLink {
        let bare = path.split(separator: "?", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? path
        let parts = bare.split(separator: "/").map(String.init)
        if parts.count >= 2, parts[0] == "sessions" {
            return .session(parts[1])
        }
        if parts.count >= 4, parts[0] == "prs", let n = Int(parts[3]) {
            return .pr(owner: parts[1], repo: parts[2], number: n)
        }
        if parts.count >= 4, parts[0] == "projects", parts[2] == "deploys" {
            return .deploy(project: parts[1], runId: parts[3])
        }
        if parts.count >= 3, parts[0] == "projects", parts[2] == "deploys" {
            return .projectDeploys(parts[1])
        }
        if parts.first == "inbox" { return .inbox }
        if parts.first == "c", parts.count >= 2 {
            return .caseKey(parts[1])
        }
        return .unknown
    }
}
