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
    @ViewBuilder var content: Content

    var body: some View {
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
    }
}
