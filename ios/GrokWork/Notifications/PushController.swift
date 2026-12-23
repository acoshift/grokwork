import Foundation
import UIKit
import UserNotifications

@MainActor
final class PushController: NSObject, UNUserNotificationCenterDelegate {
    var onDeepLink: ((DeepLink) -> Void)?
    var client: APIClient?
    private(set) var deviceTokenHex: String?

    func configure() {
        UNUserNotificationCenter.current().delegate = self
    }

    func requestAndRegister() async {
        let center = UNUserNotificationCenter.current()
        _ = try? await center.requestAuthorization(options: [.alert, .badge, .sound])
        UIApplication.shared.registerForRemoteNotifications()
    }

    func didRegister(deviceToken: Data) {
        deviceTokenHex = deviceToken.map { String(format: "%02x", $0) }.joined()
        Task { await uploadToken() }
    }

    func uploadToken() async {
        guard let client, let deviceTokenHex else { return }
        _ = try? await client.post(UserAPI.path("devices"), body: [
            "token": deviceTokenHex,
            "platform": "ios",
            "bundleId": Bundle.main.bundleIdentifier ?? "com.acoshift.grokwork",
        ]) as OKResponse
    }

    func unregister() async {
        guard let client else { return }
        _ = try? await client.delete(UserAPI.path("devices")) as OKResponse
        deviceTokenHex = nil
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        completionHandler([.banner, .sound, .badge, .list])
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let info = response.notification.request.content.userInfo
        let kind = info["kind"] as? String ?? ""
        let unit = (info["unitId"] as? String) ?? (info["sessionId"] as? String) ?? ""
        let url = info["url"] as? String ?? ""
        let project = info["project"] as? String ?? ""
        let runId = info["runId"] as? String ?? ""
        let owner = info["owner"] as? String ?? ""
        let repo = info["repo"] as? String ?? ""
        let number = info["number"] as? Int ?? 0
        Task { @MainActor in
            let link = DeepLink.parseNotification([
                "kind": kind,
                "unitId": unit,
                "url": url,
                "project": project,
                "runId": runId,
                "owner": owner,
                "repo": repo,
                "number": number,
            ])
            self.onDeepLink?(link)
        }
        completionHandler()
    }
}

final class AppDelegate: NSObject, UIApplicationDelegate {
    static weak var push: PushController?

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Task { @MainActor in
            AppDelegate.push?.didRegister(deviceToken: deviceToken)
        }
    }
}
