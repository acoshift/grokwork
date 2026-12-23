import ActivityKit
import SwiftUI
import WidgetKit

@main
struct GrokWorkWidgets: WidgetBundle {
    var body: some Widget {
        SessionLiveActivityWidget()
    }
}

struct SessionLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: SessionActivityAttributes.self) { context in
            LockScreenLiveActivity(context: context)
                .widgetURL(URL(string: "grokwork://session/\(context.attributes.sessionId)"))
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    Text(context.state.project)
                        .font(.caption.weight(.semibold))
                }
                DynamicIslandExpandedRegion(.trailing) {
                    elapsedLabel(context.state)
                        .font(.caption.monospacedDigit())
                }
                DynamicIslandExpandedRegion(.bottom) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(title(context.state))
                            .font(.headline)
                            .lineLimit(2)
                        Text(context.state.activity.isEmpty ? context.state.label : context.state.activity)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        if context.state.queueLen > 0 {
                            Text("Queue \(context.state.queueLen)")
                                .font(.caption2)
                        }
                    }
                }
            } compactLeading: {
                Text(context.state.project.prefix(8))
                    .font(.caption2)
            } compactTrailing: {
                elapsedLabel(context.state)
                    .font(.caption2.monospacedDigit())
            } minimal: {
                Image(systemName: context.state.stale ? "clock.badge.exclamationmark" : "circle.fill")
            }
            .widgetURL(URL(string: "grokwork://session/\(context.attributes.sessionId)"))
        }
    }

    private func title(_ state: SessionActivityAttributes.ContentState) -> String {
        if !state.caseKey.isEmpty { return "\(state.caseKey) \(state.goal)" }
        return state.goal.isEmpty ? "Session" : state.goal
    }

    @ViewBuilder
    private func elapsedLabel(_ state: SessionActivityAttributes.ContentState) -> some View {
        if (state.startedAt ?? "").isEmpty {
            Text(state.elapsed.isEmpty ? state.state : state.elapsed)
        } else {
            TimelineView(.periodic(from: .now, by: 1)) { timeline in
                Text(SessionElapsed.display(startedAt: state.startedAt ?? "", fallback: state.elapsed, now: timeline.date))
            }
        }
    }
}

struct LockScreenLiveActivity: View {
    let context: ActivityViewContext<SessionActivityAttributes>

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(context.state.project)
                    .font(.caption.weight(.semibold))
                Spacer()
                elapsedLabel(context.state)
                    .font(.caption.monospacedDigit())
            }
            Text(lockTitle)
                .font(.headline)
                .lineLimit(2)
            HStack {
                if !context.state.phase.isEmpty {
                    Text(context.state.phase).font(.caption)
                }
                Text(context.state.activity.isEmpty ? context.state.label : context.state.activity)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer()
                if context.state.queueLen > 0 {
                    Text("Q\(context.state.queueLen)").font(.caption2)
                }
            }
            if context.state.stale {
                Text("Waiting for an update")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(12)
    }

    private var lockTitle: String {
        if !context.state.caseKey.isEmpty {
            return context.state.caseKey
        }
        return context.state.goal.isEmpty ? "Grok Work" : context.state.goal
    }

    @ViewBuilder
    private func elapsedLabel(_ state: SessionActivityAttributes.ContentState) -> some View {
        if (state.startedAt ?? "").isEmpty {
            Text(state.elapsed)
        } else {
            TimelineView(.periodic(from: .now, by: 1)) { timeline in
                Text(SessionElapsed.display(startedAt: state.startedAt ?? "", fallback: state.elapsed, now: timeline.date))
            }
        }
    }
}
