import SwiftUI

enum Theme {
    static let ink = Color.primary
    static let muted = Color.secondary
    static let canvas = Color(.systemBackground)
    static let card = Color(.secondarySystemBackground)
}

struct OpaqueCard<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        content
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }
}

struct GlassChrome<Content: View>: View {
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ViewBuilder var content: Content

    var body: some View {
        Group {
            if reduceTransparency {
                content
                    .padding(10)
                    .background(Theme.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            } else {
                GlassEffectContainer {
                    content
                        .padding(10)
                        .glassEffect(.regular, in: .rect(cornerRadius: 16))
                }
            }
        }
        .transaction { transaction in
            if reduceMotion { transaction.animation = nil }
        }
    }
}

struct PrimaryButton: View {
    var title: String
    var role: ButtonRole? = nil
    var action: () -> Void

    var body: some View {
        Button(role: role, action: action) {
            Text(title)
                .font(.headline)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 10)
        }
        .buttonStyle(.borderedProminent)
        .tint(role == .destructive ? .red : .primary)
        .accessibilityLabel(title)
    }
}

enum TabBarInset {
    /// Extra scroll room so the last list row sits above the floating iOS 26 tab bar.
    static let listBottom: CGFloat = 88
    /// Session detail paints Claim in the first viewport. Shrink the list so
    /// that first paint already leaves Claim fully above the tab bar.
    static let sessionBottom: CGFloat = 88
    /// Focused-session banner sits above the tab bar and covers the last
    /// session controls unless the list reserves this extra height.
    static let focusBanner: CGFloat = 80

    static func bottom(focused: Bool) -> CGFloat {
        focused ? listBottom + focusBanner : listBottom
    }
}

extension View {
    func clearsFloatingTabBar() -> some View {
        safeAreaInset(edge: .bottom, spacing: 0) {
            Color.clear
                .frame(height: TabBarInset.listBottom)
                .accessibilityHidden(true)
        }
    }
}

struct StatusChip: View {
    var text: String
    var body: some View {
        Text(text)
            .font(.caption.weight(.semibold))
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
            .background(Theme.card, in: Capsule())
            .accessibilityLabel(text)
    }
}
