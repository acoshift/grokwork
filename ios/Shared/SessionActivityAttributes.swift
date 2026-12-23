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
        var startedAt: String?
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

enum SessionElapsed {
    static func display(startedAt: String, fallback: String, now: Date = Date()) -> String {
        guard let start = parse(startedAt) else { return fallback }
        let seconds = max(0, Int(now.timeIntervalSince(start)))
        let hours = seconds / 3600
        let minutes = (seconds % 3600) / 60
        let secs = seconds % 60
        if hours > 0 {
            return String(format: "%d:%02d:%02d", hours, minutes, secs)
        }
        return String(format: "%d:%02d", minutes, secs)
    }

    static func parse(_ raw: String) -> Date? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime]
        if let date = iso.date(from: trimmed) { return date }
        iso.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return iso.date(from: trimmed)
    }
}
