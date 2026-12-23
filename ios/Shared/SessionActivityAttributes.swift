import ActivityKit
import Foundation

struct SessionActivityAttributes: ActivityAttributes {
    struct ContentState: Codable, Hashable, Sendable {
        var project: String
        var goal: String
        var caseKey: String
        var phase: String
        var activity: String
        var elapsed: String
        var queueLen: Int
        var label: String
        var state: String
        var stale: Bool
    }

    var sessionId: String
}

enum SessionIdle {
    static func isIdle(running: Bool, queueLen: Int) -> Bool {
        !running && queueLen == 0
    }
}
