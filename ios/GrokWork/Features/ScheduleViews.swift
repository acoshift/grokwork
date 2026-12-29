import SwiftUI

/// Tasks that a project runs at set times. They are written on the web; here a
/// person sees how they went, pauses them, and runs them now.
struct SchedulesView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ScheduleList> = .idle

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List(list.schedules) { schedule in
                NavigationLink(value: Route.schedule(project, schedule.id)) {
                    RecordRow(
                        title: schedule.name,
                        detail: schedule.whenText,
                        states: [schedule.stateText],
                        facts: [schedule.nextAt.map { "next \(DisplayDate.text($0))" }, schedule.ownerName]
                    )
                }
            }
            .overlay {
                if list.schedules.isEmpty {
                    ContentUnavailableView("No schedules", systemImage: "clock", description: Text("A schedule starts a session at set times. Make one on the web."))
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Schedules")
        .navigationSubtitle(project)
        .task { await load() }
        .autoRefresh(every: 20) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let list: ScheduleList = try await model.get(UserAPI.path("projects", project, "schedules"))
            state = .loaded(list)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct ScheduleView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let id: String
    @State private var state: LoadState<Schedule> = .idle
    @State private var confirmingRun = false
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { schedule in
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    RecordHeader(title: schedule.name, states: [schedule.stateText], facts: [schedule.whenText])
                    if let stopped = schedule.stopped, !stopped.isEmpty {
                        Label("Stopped: \(stopped)", systemImage: "exclamationmark.triangle").font(.subheadline)
                    }
                    Text(schedule.prompt ?? "").font(.subheadline)
                }
                Section {
                    if let next = schedule.nextAt { LabeledContent("Next", value: DisplayDate.text(next)) }
                    LabeledContent("Time zone", value: schedule.timezone ?? "")
                    LabeledContent("Runs as", value: schedule.ownerName ?? schedule.ownerId ?? "")
                    if let limit = schedule.limitUsd, limit > 0 {
                        LabeledContent("This month", value: String(format: "$%.2f of $%.2f", schedule.spentUsd ?? 0, limit))
                    }
                }
                if schedule.canManage == true {
                    Section {
                        Button("Run now", systemImage: "play") { confirmingRun = true }
                        if schedule.paused == true {
                            Button("Resume", systemImage: "arrow.clockwise") { Task { await act("resume") } }
                        } else {
                            Button("Pause", systemImage: "pause") { Task { await act("pause") } }
                        }
                    }
                }
                Section("Runs") {
                    if (schedule.runs ?? []).isEmpty { Text("It has not run yet.").foregroundStyle(.secondary) }
                    ForEach(schedule.runs ?? [], id: \.self) { run in
                        if let session = run.sessionId {
                            NavigationLink(value: Route.session(session)) { row(run) }
                        } else {
                            row(run)
                        }
                    }
                }
            }
            .confirmationDialog("Run it now?", isPresented: $confirmingRun, titleVisibility: .visible) {
                Button("Run now") { Task { await act("run") } }
            } message: {
                Text("It starts a session with the access of \(schedule.ownerName ?? "its owner"). The next time stays the same.")
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Schedule")
        .navigationSubtitle(project)
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .autoRefresh(every: 20) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func row(_ run: Schedule.Run) -> some View {
        let skipped = run.skipped ?? "", failed = run.error ?? ""
        return RecordRow(
            title: DisplayDate.text(run.at ?? ""),
            detail: failed.isEmpty ? (skipped.isEmpty ? nil : skipped) : failed,
            states: [!failed.isEmpty ? "failed" : !skipped.isEmpty ? "skipped" : run.running == true ? "running" : run.label],
            facts: [run.by.map { "started by \($0)" }]
        )
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let list: ScheduleList = try await model.get(UserAPI.path("projects", project, "schedules"))
            if let schedule = list.schedules.first(where: { $0.id == id }) {
                state = .loaded(schedule)
            } else {
                state = .failed("This schedule is gone.")
            }
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func act(_ what: String) async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "schedules", id, what), body: [:]) as JSONValue
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
        await load(silent: true)
    }
}
