import Foundation
import SwiftUI
import UIKit
import UserNotifications

@MainActor
@Observable
final class AppModel {
    var signedIn = false
    var signingIn = false
    /// A saved sign-in is being checked, so the sign-in form is not shown yet.
    private(set) var restoring = false
    private(set) var restoreFailure: String?
    var who: WhoAmI?
    var gates: Gates?
    var banner: String?
    /// Why the host refused the last action.
    var refusal: String?
    var pendingLink: DeepLink?
    /// A screen to open once the sheet that asked for it is gone.
    var pendingRoute: Route?
    var focusedSessionId: String?
    var focusedGoal: String?
    var focusedCaseKey: String?
    var inboxUnread = 0

    let focus = FocusController()
    let push = PushController()
    private(set) var client: APIClient?
    private var pollTask: Task<Void, Never>?
    private var hostURL: URL?

    init() {
        push.configure()
        AppDelegate.push = push
        push.onDeepLink = { [weak self] link in
            self?.pendingLink = link
        }
        restore()
    }

    func restore() {
        guard let saved = KeychainStore.load(),
              let url = try? HostURL.normalize(saved.host),
              let token = LoginToken.normalize(saved.token) else { return }
        restoring = true
        restoreFailure = nil
        Task {
            defer { restoring = false }
            do {
                try await completeSignIn(url: url, token: token, persist: false)
            } catch APIClientError.signedOut {
                KeychainStore.clear()
            } catch {
                // Offline, or the host is restarting. The token is still good.
                restoreFailure = error.localizedDescription
            }
        }
    }

    func forgetHost() {
        KeychainStore.clear()
        restoreFailure = nil
    }

    func signIn(host: String, token rawToken: String) async throws {
        signingIn = true
        defer { signingIn = false }
        let url = try HostURL.normalize(host)
        guard let token = LoginToken.normalize(rawToken) else {
            throw APIClientError.http(400, "Token must start with gl_")
        }
        try await completeSignIn(url: url, token: token, persist: true)
    }

    func signOut() async {
        pollTask?.cancel()
        await push.unregister()
        await focus.unfocus(client: client)
        KeychainStore.clear()
        client = nil
        who = nil
        gates = nil
        signedIn = false
        focusedSessionId = nil
        focusedGoal = nil
        focusedCaseKey = nil
        inboxUnread = 0
        try? await UNUserNotificationCenter.current().setBadgeCount(0)
    }

    func refreshIdentity() async {
        guard let client else { return }
        do {
            let who: WhoAmI = try await client.get(UserAPI.path("whoami"))
            self.who = who
            self.gates = Gates(who: who)
            await refreshInboxBadge()
            await maybeAutoFocus()
        } catch APIClientError.signedOut {
            await signOut()
        } catch {
            banner = error.localizedDescription
        }
    }

    func refreshInboxBadge() async {
        guard let client else { return }
        if let list: InboxList = try? await client.get(UserAPI.path("inbox")) {
            inboxUnread = list.items.filter { $0.unread == true }.count
            try? await UNUserNotificationCenter.current().setBadgeCount(inboxUnread)
        }
    }

    func focusSession(_ id: String, startedOrContinued: Bool = false) async {
        guard let client else { return }
        do {
            let status: SessionStatus = try await client.get(UserAPI.path("sessions", id, "status"))
            rememberFocus(status)
            if status.isIdle && !startedOrContinued {
                focusedSessionId = id
                return
            }
            focusedSessionId = id
            await focus.focus(sessionId: id, status: status, client: client)
            startPolling()
        } catch {
            banner = error.localizedDescription
        }
    }

    func unfocus() async {
        pollTask?.cancel()
        focusedSessionId = nil
        focusedGoal = nil
        focusedCaseKey = nil
        await focus.unfocus(client: client)
    }

    /// A page on the signed-in host, for the few things that stay on the web.
    func webURL(_ path: String) -> URL? {
        guard let hostURL, var parts = URLComponents(url: hostURL, resolvingAgainstBaseURL: false) else { return nil }
        parts.path = (parts.path.hasSuffix("/") ? String(parts.path.dropLast()) : parts.path) + path
        return parts.url
    }

    func handleOpenURL(_ url: URL) {
        pendingLink = DeepLink.parse(url)
    }

    private func completeSignIn(url: URL, token: String, persist: Bool) async throws {
        let client = APIClient(baseURL: url, token: token)
        client.setUnauthorizedHandler { [weak self] in
            Task { @MainActor in
                await self?.signOut()
            }
        }
        let who: WhoAmI = try await client.get(UserAPI.path("whoami"))
        if persist {
            try KeychainStore.save(host: url.absoluteString, token: token)
        }
        self.client = client
        self.hostURL = url
        self.who = who
        self.gates = Gates(who: who)
        self.signedIn = true
        push.client = client
        await push.requestAndRegister()
        await push.uploadToken()
        await refreshInboxBadge()
        await maybeAutoFocus()
        startPolling()
    }

    private func startPolling() {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                await self?.tick()
                try? await Task.sleep(for: .seconds(3))
            }
        }
    }

    private func tick() async {
        guard signedIn, let client else { return }
        if let id = focusedSessionId {
            if let status: SessionStatus = try? await client.get(UserAPI.path("sessions", id, "status")) {
                rememberFocus(status)
                await focus.update(status: status)
                if status.isIdle {
                    focusedSessionId = nil
                    focusedGoal = nil
                    focusedCaseKey = nil
                }
            }
        } else {
            await maybeAutoFocus()
        }
    }

    private func maybeAutoFocus() async {
        guard focusedSessionId == nil, let client, let actor = who?.actorId else { return }
        guard let list: SessionList = try? await client.get(UserAPI.path("sessions")) else { return }
        if let id = AutoFocus.candidate(sessions: list.sessions, actorId: actor, currentlyFocused: focusedSessionId) {
            await focusSession(id)
        }
    }

    private func rememberFocus(_ status: SessionStatus) {
        focusedGoal = status.goal
        focusedCaseKey = status.caseKey
    }
}
