import SwiftUI
import UniformTypeIdentifiers

enum Theme {
    static let ink = Color.primary
    static let muted = Color.secondary
    static let canvas = Color(.systemBackground)
    static let card = Color(.secondarySystemBackground)
    /// A quiet fill that shows on a list row as well as on the page.
    static let fill = Color(.tertiarySystemFill)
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

struct PrimaryButton: View {
    var title: String
    var role: ButtonRole? = nil
    var action: () -> Void

    var body: some View {
        Button(role: role, action: action) {
            Text(title).frame(maxWidth: .infinity)
        }
        .buttonStyle(.glassProminent)
        .controlSize(.large)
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

private struct ClearsFloatingTabBar: ViewModifier {
    @Environment(AppModel.self) private var model

    func body(content: Content) -> some View {
        if #available(iOS 26.1, *) {
            // The tab bar and the focused-session accessory inset lists themselves.
            content
        } else {
            content.safeAreaInset(edge: .bottom, spacing: 0) {
                Color.clear
                    .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                    .accessibilityHidden(true)
            }
        }
    }
}

extension View {
    func clearsFloatingTabBar() -> some View {
        modifier(ClearsFloatingTabBar())
    }
}

// MARK: Status

struct StatusChip: View {
    var text: String

    var body: some View {
        if text.contains(where: \.isLetter) || text.contains(where: \.isNumber) { chip }
    }

    private var chip: some View {
        Text(StatusStyle.label(text))
            .font(.caption.weight(.medium))
            .lineLimit(1)
            .foregroundStyle(StatusStyle.color(text))
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(StatusStyle.color(text).opacity(0.14), in: Capsule())
            .accessibilityLabel(text)
    }
}

enum StatusStyle {
    enum Tone { case good, active, warning, bad, merged, neutral }

    static func label(_ raw: String) -> String {
        let words = raw.replacingOccurrences(of: "_", with: " ")
        // GitHub sends CHANGES_REQUESTED; "PR 2" keeps its capitals.
        let plain = words == words.uppercased() && !words.contains(where: \.isNumber) ? words.lowercased() : words
        return plain.prefix(1).uppercased() + plain.dropFirst()
    }

    static func tone(_ raw: String) -> Tone {
        let text = raw.lowercased().replacingOccurrences(of: "_", with: " ")
        func has(_ words: String...) -> Bool { words.contains { text.contains($0) } }
        if has("fail", "breach", "critical", "error", "changes requested", "blocked", "missing") { return .bad }
        if text.hasPrefix("sla") {
            if text.hasSuffix("met") { return .good }
            if text.hasSuffix("over") { return .bad }
        }
        if has("merged") { return .merged }
        if has("unapproved", "queue", "pending", "high", "need", "head moved", "stale", "past ttl", "uncommitted", "cancelling", "interrupted", "held", "sla") { return .warning }
        if has("running", "live", "progress", "fixing", "shipping", "investigate", "busy", "unread") { return .active }
        if has("done", "success", "succeeded", "approved", "pass", "open", "answered") || text == "ok" { return .good }
        return .neutral
    }

    static func color(_ raw: String) -> Color {
        switch tone(raw) {
        case .good: return .green
        case .active: return .blue
        case .warning: return .orange
        case .bad: return .red
        case .merged: return .purple
        case .neutral: return .secondary
        }
    }
}

// MARK: Rows

/// Lays small facts out in a line and wraps whole items, so a chip or a date
/// never breaks in the middle of a word.
struct MetaRow: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        place(subviews, width: proposal.width ?? .infinity).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let frames = place(subviews, width: bounds.width).frames
        for (view, frame) in zip(subviews, frames) {
            view.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY), proposal: ProposedViewSize(frame.size))
        }
    }

    private func place(_ subviews: Subviews, width: CGFloat) -> (size: CGSize, frames: [CGRect]) {
        var frames: [CGRect] = []
        var x: CGFloat = 0, y: CGFloat = 0, line: CGFloat = 0, widest: CGFloat = 0
        var start = 0
        // Layout rounds the width asked for to a pixel, so the same row can come back
        // a fraction narrower. It must not wrap into a line that has no height.
        let limit = width + 0.5
        func centerLine() {
            for i in start..<frames.count { frames[i].origin.y += (line - frames[i].height) / 2 }
            start = frames.count
        }
        for view in subviews {
            var size = view.sizeThatFits(.unspecified)
            if size.width > limit { size = view.sizeThatFits(ProposedViewSize(width: width, height: nil)) }
            if x > 0, x + size.width > limit {
                centerLine()
                x = 0
                y += line + 4
                line = 0
            }
            frames.append(CGRect(x: x, y: y, width: size.width, height: size.height))
            x += size.width + spacing
            line = max(line, size.height)
            widest = max(widest, x - spacing)
        }
        centerLine()
        return (CGSize(width: widest, height: y + line), frames)
    }
}

enum DisplayDate {
    /// "2 hours ago" for the last week and a short date before that. Text that
    /// is not a timestamp stays as the server wrote it.
    static func text(_ raw: String, now: Date = .now) -> String {
        guard let date = parse(raw) else { return raw }
        if abs(now.timeIntervalSince(date)) < 7 * 86400 {
            let style = RelativeDateTimeFormatter()
            style.dateTimeStyle = .named
            return style.localizedString(for: date, relativeTo: now)
        }
        return date.formatted(date: .abbreviated, time: .omitted)
    }

    static func parse(_ raw: String) -> Date? {
        (try? Date(raw, strategy: .iso8601)) ?? (try? Date(raw, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
    }
}

// MARK: Controls

/// The toolbar filter button. The choices live in the menu, and the screen
/// shows the current ones under its title.
struct FilterMenu<Content: View>: View {
    var active: Bool
    @ViewBuilder var content: Content

    var body: some View {
        Menu {
            content
        } label: {
            Label("Filter", systemImage: "line.3.horizontal.decrease")
        }
        .menuOrder(.fixed)
        .tint(active ? Color.accentColor : nil)
        .accessibilityValue(active ? "On" : "Off")
    }
}

/// The message field at the bottom of a chat.
struct Composer: View {
    let placeholder: String
    @Binding var text: String
    var files: Binding<[AttachmentDraft]>? = nil
    var sending = false
    let send: () -> Void
    @State private var importing = false
    @State private var error: String?

    private var empty: Bool { text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let error { Text(error).font(.caption).foregroundStyle(.red) }
            if let files, !files.wrappedValue.isEmpty {
                ScrollView(.horizontal) {
                    HStack {
                        ForEach(files.wrappedValue) { file in
                            Button {
                                files.wrappedValue.removeAll { $0.id == file.id }
                            } label: {
                                Label(file.name, systemImage: "xmark.circle.fill").font(.caption)
                            }
                            .buttonStyle(.bordered)
                            .buttonBorderShape(.capsule)
                            .accessibilityLabel("Remove \(file.name)")
                        }
                    }
                }
                .scrollIndicators(.hidden)
            }
            HStack(alignment: .bottom, spacing: 8) {
                if files != nil {
                    Button { importing = true } label: {
                        Image(systemName: "plus").font(.body.weight(.semibold)).frame(width: 28, height: 28)
                    }
                    .buttonStyle(.glass)
                    .buttonBorderShape(.circle)
                    .accessibilityLabel("Attach files")
                }
                HStack(alignment: .bottom, spacing: 4) {
                    TextField(placeholder, text: $text, axis: .vertical)
                        .lineLimit(1...6)
                        .padding(.vertical, 10)
                        .padding(.leading, 14)
                    Button(action: send) {
                        Image(systemName: "arrow.up.circle.fill").font(.title)
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(empty || sending ? Color.secondary : Color.accentColor)
                    .disabled(empty || sending)
                    .padding(6)
                    .accessibilityLabel("Send message")
                }
                .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 22))
            }
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard let files, case .success(let urls) = result else { return }
            (files.wrappedValue, error) = AttachmentImport.add(urls, to: files.wrappedValue)
        }
    }
}
