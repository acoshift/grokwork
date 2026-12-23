import ActivityKit
import Foundation

final class FocusController: @unchecked Sendable {
    private(set) var focusedSessionId: String?
    private var activity: Activity<SessionActivityAttributes>?
    private var lastUpdate = Date.distantPast

    func focus(sessionId: String, status: SessionStatus, client: APIClient?) async {
        focusedSessionId = sessionId
        await startOrUpdate(status: status)
        if let token = activity?.pushToken {
            await registerLiveActivity(sessionId: sessionId, token: token, client: client)
        }
        Task { await observePushToken(sessionId: sessionId, client: client) }
    }

    func update(status: SessionStatus) async {
        guard focusedSessionId == status.sessionId else { return }
        if status.isIdle {
            await end()
            return
        }
        await startOrUpdate(status: status)
    }

    func unfocus(client: APIClient?) async {
        await end()
        if let client {
            _ = try? await client.delete(UserAPI.path("devices", KeychainStore.deviceID(), "live-activity")) as OKResponse
        }
    }

    func end() async {
        focusedSessionId = nil
        if let current = activity {
            await current.end(nil, dismissalPolicy: .immediate)
        }
        activity = nil
    }

    private func startOrUpdate(status: SessionStatus) async {
        let state = contentState(from: status)
        let stale = Date().addingTimeInterval(120)
        if let current = activity, current.attributes.sessionId == status.sessionId {
            await current.update(ActivityContent(state: state, staleDate: stale))
            lastUpdate = Date()
            return
        }
        await endKeepingFocus()
        let attributes = SessionActivityAttributes(sessionId: status.sessionId)
        do {
            activity = try Activity.request(
                attributes: attributes,
                content: ActivityContent(state: state, staleDate: stale),
                pushType: .token
            )
            focusedSessionId = status.sessionId
            lastUpdate = Date()
        } catch {
            activity = nil
        }
    }

    private func endKeepingFocus() async {
        if let current = activity {
            await current.end(nil, dismissalPolicy: .immediate)
        }
        activity = nil
    }

    private func contentState(from status: SessionStatus) -> SessionActivityAttributes.ContentState {
        let stale = status.running && Date().timeIntervalSince(lastUpdate) > 120
        return SessionActivityAttributes.ContentState(
            project: status.project ?? "",
            goal: status.goal ?? "",
            caseKey: status.caseKey ?? "",
            phase: status.casePhase ?? (status.phases?.first ?? ""),
            activity: status.activity ?? "",
            elapsed: SessionElapsed.display(startedAt: status.startedAt ?? "", fallback: status.elapsed ?? ""),
            startedAt: status.startedAt ?? "",
            queueLen: status.queueLen,
            label: status.label ?? "",
            state: status.running ? "running" : "queued",
            stale: stale
        )
    }

    private func observePushToken(sessionId: String, client: APIClient?) async {
        guard let current = activity else { return }
        for await tokenData in current.pushTokenUpdates {
            await registerLiveActivity(sessionId: sessionId, token: tokenData, client: client)
        }
    }

    private func registerLiveActivity(sessionId: String, token: Data, client: APIClient?) async {
        guard let client else { return }
        let hex = token.map { String(format: "%02x", $0) }.joined()
        _ = try? await client.put(UserAPI.path("devices", KeychainStore.deviceID(), "live-activity"), body: [
            "sessionId": sessionId,
            "liveActivityToken": hex,
        ]) as OKResponse
    }
}
