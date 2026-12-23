import Foundation

enum AutoFocus {
    /// Focus only when nothing is focused and exactly one owned or watched session is running.
    /// A session counts as yours when you own it or `watching` is true.
    static func candidate(
        sessions: [SessionRow],
        actorId: String,
        currentlyFocused: String?
    ) -> String? {
        if let currentlyFocused, !currentlyFocused.isEmpty { return nil }
        let busy = sessions.filter { row in
            guard row.running == true else { return false }
            if row.ownerId == actorId { return true }
            if row.watching == true { return true }
            if row.watching == nil, let watchers = row.watcherIds, watchers.contains(actorId) { return true }
            return false
        }
        guard busy.count == 1 else { return nil }
        return busy[0].sessionId
    }
}
