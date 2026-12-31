import SwiftUI

/// Tasks that a project runs at set times.
struct SchedulesView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var state: LoadState<ScheduleList> = .idle
    @State private var adding = false
    @State private var canCreate = false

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
                    ContentUnavailableView("No schedules", systemImage: "clock", description: Text("A schedule starts a session at set times."))
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle("Schedules")
        .navigationSubtitle(project)
        .toolbar {
            if canCreate {
                ToolbarItem(placement: .topBarTrailing) { Button("New schedule", systemImage: "plus") { adding = true } }
            }
        }
        .sheet(isPresented: $adding) { ScheduleSheet(project: project, schedule: nil) { await load() } }
        .task { await load() }
        .autoRefresh(every: 20) { await load(silent: true) }
        .refreshable { await load() }
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let list: ScheduleList = try await model.get(UserAPI.path("projects", project, "schedules"))
            canCreate = list.canCreate == true
            state = .loaded(list)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct ScheduleView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let project: String
    let id: String
    @State private var state: LoadState<Schedule> = .idle
    @State private var confirmingRun = false
    @State private var editing = false
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { schedule in
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    RecordHeader(title: schedule.name, states: [schedule.stateText], facts: [schedule.whenText])
                    if let stopped = schedule.stopped, !stopped.isEmpty {
                        Label("Stopped: \(stopped). Edit it to run it with your access, or resume it.", systemImage: "exclamationmark.triangle").font(.subheadline)
                    }
                    Text(schedule.prompt ?? "").font(.subheadline)
                }
                Section {
                    if let next = schedule.nextAt { LabeledContent("Next", value: DisplayDate.text(next)) }
                    LabeledContent("Time zone", value: schedule.timezone ?? "")
                    LabeledContent("Runs as", value: schedule.ownerName ?? schedule.ownerId ?? "")
                    LabeledContent("Mode", value: modeLabel(schedule.mode))
                    LabeledContent("Model", value: (schedule.model ?? "").isEmpty ? "Default" : (schedule.model ?? ""))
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
                        Button("Edit", systemImage: "pencil") { editing = true }
                        ConfirmButton(title: "Delete", message: "It starts no more sessions. The ones it started stay.") {
                            Task { await remove() }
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
            .sheet(isPresented: $editing) {
                ScheduleSheet(project: project, schedule: schedule) { await load(silent: true) }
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

    private func remove() async {
        do {
            _ = try await model.post(UserAPI.path("projects", project, "schedules", id, "delete"), body: [:]) as JSONValue
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func modeLabel(_ mode: String?) -> String {
        switch mode {
        case "fix": return "Fix"
        case "investigate": return "Investigate"
        case "explain": return "Explain"
        case "plan": return "Plan"
        case "operate": return "Operate"
        default: return "Project default"
        }
    }
}

/// Create or change a schedule. The same fields as the web form.
struct ScheduleSheet: View {
    let project: String
    let schedule: Schedule?
    let saved: () async -> Void
    @Environment(AppModel.self) private var model
    @State private var name: String
    @State private var prompt: String
    @State private var mode: String
    @State private var modelName: String
    @State private var every: String
    @State private var time: String
    @State private var day: Int
    @State private var days: Set<Int>
    @State private var timezone: String
    @State private var limit: String

    init(project: String, schedule: Schedule?, saved: @escaping () async -> Void) {
        self.project = project
        self.schedule = schedule
        self.saved = saved
        _name = State(initialValue: schedule?.name ?? "")
        _prompt = State(initialValue: schedule?.prompt ?? "")
        _mode = State(initialValue: schedule?.mode ?? "")
        _modelName = State(initialValue: schedule?.model ?? "")
        _every = State(initialValue: schedule?.every ?? "week")
        _time = State(initialValue: schedule?.time ?? "09:00")
        _day = State(initialValue: max(schedule?.day ?? 1, 1))
        _days = State(initialValue: Set(schedule?.days?.isEmpty == false ? schedule!.days! : [1]))
        _timezone = State(initialValue: schedule?.timezone ?? TimeZone.current.identifier)
        if let usd = schedule?.limitUsd, usd > 0 {
            _limit = State(initialValue: String(usd))
        } else {
            _limit = State(initialValue: "")
        }
    }

    var body: some View {
        FormSheet(
            title: schedule == nil ? "New schedule" : "Edit schedule",
            confirm: "Save",
            note: mine ? "Each run is a new session with your access. Nobody has to be there." : "You did not make this schedule. When you save it, its runs have your access.",
            disabled: name.isBlank || prompt.isBlank || (every == "week" && days.isEmpty)
        ) {
            try await save()
            await saved()
        } fields: {
            TextField("Name", text: $name)
            TextField("Task", text: $prompt, axis: .vertical).lineLimit(4...12)
            Picker("Mode", selection: $mode) {
                Text("Project default").tag("")
                Text("Fix").tag("fix")
                Text("Investigate").tag("investigate")
                Text("Explain").tag("explain")
                Text("Plan").tag("plan")
                Text("Operate").tag("operate")
            }
            ModelPicker(project: project, selection: $modelName)
            Picker("Repeat", selection: $every) {
                Text("Every hour").tag("hour")
                Text("Every day").tag("day")
                Text("Every week").tag("week")
                Text("Every month").tag("month")
            }
            if every == "week" {
                ForEach(weekDays, id: \.self) { d in
                    Toggle(dayName(d), isOn: Binding(
                        get: { days.contains(d) },
                        set: { on in
                            if on { days.insert(d) } else { days.remove(d) }
                        }
                    ))
                }
            } else if every == "month" {
                Stepper("Day of the month: \(day)", value: $day, in: 1...31)
            }
            TextField("Time", text: $time)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Picker("Time zone", selection: $timezone) {
                ForEach(zones, id: \.self) { Text($0).tag($0) }
            }
            TextField("Spending limit per month, in dollars", text: $limit)
                .keyboardType(.decimalPad)
        }
    }

    private var mine: Bool {
        guard let schedule else { return true }
        return schedule.ownerId == nil || schedule.ownerId == model.gates?.actorId
    }

    private var weekDays: [Int] { [1, 2, 3, 4, 5, 6, 0] }

    private var zones: [String] {
        var list = ["UTC"] + TimeZone.knownTimeZoneIdentifiers
        if !list.contains(timezone) { list.insert(timezone, at: 0) }
        return list
    }

    private func dayName(_ d: Int) -> String {
        ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"][d]
    }

    private func save() async throws {
        let trimmed = limit.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: ",", with: ".")
        let usd: Double
        if trimmed.isEmpty {
            usd = 0
        } else if let n = Double(trimmed), n >= 0 {
            usd = n
        } else {
            throw ScheduleFormError.limit
        }
        var body: [String: Any] = [
            "name": name.trimmingCharacters(in: .whitespacesAndNewlines),
            "prompt": prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            "every": every,
            "time": time.trimmingCharacters(in: .whitespacesAndNewlines),
            "timezone": timezone,
            "limitUsd": usd,
        ]
        if !mode.isEmpty { body["mode"] = mode }
        if !modelName.isEmpty { body["model"] = modelName }
        if every == "week" { body["days"] = days.sorted() }
        if every == "month" { body["day"] = day }
        let path = schedule == nil
            ? UserAPI.path("projects", project, "schedules")
            : UserAPI.path("projects", project, "schedules", schedule!.id)
        _ = try await model.post(path, body: body) as JSONValue
    }
}

private enum ScheduleFormError: LocalizedError {
    case limit
    var errorDescription: String? { "The spending limit must be a number, such as 20." }
}
