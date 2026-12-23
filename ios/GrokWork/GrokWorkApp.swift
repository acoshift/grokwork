import SwiftUI

@main
struct GrokWorkApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @State private var model = AppModel()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(model)
                .modifier(AccessibilityPreferences())
                .onOpenURL { url in
                    model.handleOpenURL(url)
                }
        }
    }
}

private struct AccessibilityPreferences: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content
            .transaction { transaction in
                if reduceMotion { transaction.animation = nil }
            }
    }
}
