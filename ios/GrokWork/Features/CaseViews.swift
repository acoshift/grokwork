import SwiftUI

struct CasesView: View {
    @Environment(AppModel.self) private var model
    let project: String?
    @State private var phase = ""
    @State private var owner = ""
    @State private var severity = ""
    @State private var sla = ""
    @State private var scope = "open"
    @State private var state: LoadState<CaseList> = .idle
    @State private var creating = false

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                ForEach(list.cases) { row in
                    NavigationLink(value: row.caseKey.map(Route.caseKey) ?? Route.session(row.sessionId)) {
                        RecordRow(
                            title: row.title ?? row.caseKey ?? row.sessionId,
                            detail: [row.customerUpdate, row.dossierSummary].compactMap { $0 }.first { !$0.isEmpty },
                            states: [
                                row.slaBreached == true ? "SLA breached" : nil,
                                row.needsEngineer == true ? "needs engineer" : nil,
                                row.running == true ? "running" : nil,
                                (row.queue ?? 0) > 0 ? "\(row.queue ?? 0) queued" : nil,
                                row.phase,
                                ["critical", "high"].contains(row.severity ?? "") ? row.severity : nil,
                                row.slaHeld == true ? "SLA on hold" : nil,
                                row.resolution,
                                row.prChecksFailing == true ? "#\(row.prNumber ?? 0) CI failing" : nil,
                            ],
                            facts: [
                                row.caseKey,
                                project == nil ? row.project : nil,
                                row.customerRef,
                                row.engineerName ?? row.ownerName,
                                row.updatedAt.map { DisplayDate.text($0) },
                            ]
                        )
                    }
                }
            }
            .overlay {
                if list.cases.isEmpty { ContentUnavailableView("No cases", systemImage: "lifepreserver") }
            }
        }
        .clearsFloatingTabBar()
        .navigationSubtitle(filterSummary)
        .navigationTitle("Cases")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                FilterMenu(active: !narrowed.isEmpty || scope != "open") {
                    filter("Show", $scope, ["open", "all"]).pickerStyle(.inline)
                    filter("Owner", $owner, ["", "mine", "unassigned"])
                    filter("Phase", $phase, ["", "intake", "investigate", "answered", "fixing", "shipping", "closed"])
                    filter("Severity", $severity, ["", "critical", "high", "medium", "low"])
                    filter("SLA", $sla, ["", "breached"])
                    if !narrowed.isEmpty {
                        Button("Clear filters", systemImage: "xmark") { owner = ""; phase = ""; severity = ""; sla = "" }
                    }
                }
            }
            if let project, model.gates?.canCaseOpen(project) == true {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("New case", systemImage: "plus") { creating = true }
                }
            }
        }
        .sheet(isPresented: $creating) { if let project { NewCaseView(project: project) } }
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
        .onChange(of: phase) { _, _ in Task { await load() } }
        .onChange(of: owner) { _, _ in Task { await load() } }
        .onChange(of: sla) { _, _ in Task { await load() } }
        .onChange(of: severity) { _, _ in Task { await load() } }
        .onChange(of: scope) { _, _ in Task { await load() } }
        .refreshable { await load() }
    }

    private func filter(_ title: String, _ value: Binding<String>, _ options: [String]) -> some View {
        Picker(title, selection: value) {
            ForEach(options, id: \.self) { option in
                Text(scopeLabel(title, option)).tag(option)
            }
        }
        .pickerStyle(.menu)
    }

    private func scopeLabel(_ title: String, _ option: String) -> String {
        if title == "Show" {
            return option == "all" ? "All, with closed" : "Open"
        }
        let count: Int?
        if case .loaded(let list) = state {
            switch option {
            case "mine": count = list.mine
            case "unassigned": count = list.unassigned
            case "breached": count = list.breached
            case "intake": count = list.intake
            case "investigate": count = list.investigate
            case "answered": count = list.answered
            case "fixing": count = list.fixing
            case "shipping": count = list.shipping
            case "closed": count = list.closed
            default: count = nil
            }
        } else {
            count = nil
        }
        let name = option.isEmpty ? "Any" : StatusStyle.label(option)
        return count.map { "\(name) (\($0))" } ?? name
    }

    private var narrowed: [String] { [owner, phase, severity, sla].filter { !$0.isEmpty } }

    private var filterSummary: String {
        ([project ?? "", scope == "all" ? "All" : "Open"] + narrowed.map(StatusStyle.label)).filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var listQuery: [String: String] {
        ["phase": phase, "owner": owner, "severity": severity, "sla": sla, "scope": scope]
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let query = listQuery
            let path: String
            if let project {
                path = UserAPI.path("projects", project, "cases")
            } else {
                path = UserAPI.path("cases")
            }
            let list: CaseList = try await model.get(path, query: query)
            if silent && query != listQuery { return }
            state = .loaded(list)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }
}

struct NewCaseView: View {
    @Environment(AppModel.self) private var model
    let project: String
    @State private var title = ""
    @State private var notes = ""
    @State private var severity = "medium"
    @State private var customerRef = ""
    @State private var attachments: [AttachmentDraft] = []

    var body: some View {
        FormSheet(title: "New case", confirm: "File case", disabled: title.isBlank) {
            var body: [String: Any] = [
                "title": title, "notes": notes, "severity": severity, "customerRef": customerRef,
            ]
            AttachmentDraft.put(&body, files: attachments)
            let result: JSONValue = try await model.post(UserAPI.path("projects", project, "cases"), body: body)
            if let id = result["sessionId"]?.string { model.pendingLink = .session(id) }
        } fields: {
            TextField("What did the customer report?", text: $title, axis: .vertical)
            TextField("Notes", text: $notes, axis: .vertical).lineLimit(4...14)
            Picker("Severity", selection: $severity) {
                ForEach(["critical", "high", "medium", "low"], id: \.self) { Text(StatusStyle.label($0)).tag($0) }
            }
            TextField("Customer ref (optional)", text: $customerRef).textInputAutocapitalization(.characters)
            AttachmentPicker(files: $attachments)
        }
    }
}

enum CaseAction: String, Identifiable {
    case escalate, answer, customerUpdate, close, reopen, link
    var id: String { rawValue }
}

struct CaseDetailView: View {
    @Environment(AppModel.self) private var model
    let key: String?
    let sessionId: String?
    @State private var state: LoadState<CaseDetail> = .idle
    @State private var sheet: CaseAction?
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            List {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                Section {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(detail.customerTitle ?? detail.goal ?? detail.caseKey ?? detail.sessionId).font(.title3.weight(.semibold))
                        Text(FactLine.text(states: [detail.phase, detail.severity, detail.sla?.breached == true ? "SLA breached" : detail.sla?.badge]))
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                        if let sla = detail.sla?.detail, !sla.isEmpty { Text(sla).font(.footnote).foregroundStyle(.secondary) }
                    }
                }
                if let resolution = detail.resolution, !resolution.isEmpty {
                    Section("Resolution") {
                        Text(StatusStyle.label(resolution))
                        if let note = detail.resolutionNote, !note.isEmpty { Text(note).foregroundStyle(.secondary) }
                    }
                }
                if let update = detail.customerUpdate, !update.isEmpty {
                    Section("What the customer was told") { MarkdownText(update) }
                }
                if let dossier = detail.dossier, dossier.hasText {
                    Section("Findings") {
                        if let summary = dossier.summary, !summary.isEmpty { MarkdownText(summary) }
                        ForEach(dossier.lists, id: \.title) { list in
                            VStack(alignment: .leading, spacing: 4) {
                                Text(list.title).font(.footnote).foregroundStyle(.secondary)
                                ForEach(Array(list.items.enumerated()), id: \.offset) { Text("• \($0.element)") }
                            }
                        }
                    }
                }
                Section("About") {
                    if let ref = detail.customerRef, !ref.isEmpty { LabeledContent("Customer ref", value: ref) }
                    if let reporter = detail.displayReporter { LabeledContent("Reported by", value: reporter) }
                    if let engineer = detail.engineerName, !engineer.isEmpty { LabeledContent("Engineer", value: engineer) }
                    if let source = detail.intakeSource, !source.isEmpty { LabeledContent("Source", value: StatusStyle.label(source)) }
                    if let project = detail.project, !project.isEmpty { LabeledContent("Project", value: project) }
                }
                related(detail)
            }
            .safeAreaBar(edge: .bottom, spacing: 0) { bar(detail) }
            .sheet(item: $sheet) { sheetView($0, detail: detail) }
            .toolbar {
                if let actions = more(detail), !actions.isEmpty {
                    ToolbarItem(placement: .topBarTrailing) {
                        Menu {
                            ForEach(actions) { action in Button(label(action), systemImage: icon(action)) { sheet = action } }
                        } label: {
                            Label("Case actions", systemImage: "ellipsis")
                        }
                        .menuOrder(.fixed)
                    }
                }
            }
        }
        .navigationTitle(key ?? "Case")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
    }

    @ViewBuilder
    private func related(_ detail: CaseDetail) -> some View {
        if let related = detail.related, !related.isEmpty {
            Section("Related cases") {
                ForEach(related) { item in
                    if let key = item.caseKey {
                        NavigationLink(value: Route.caseKey(key)) {
                            RecordRow(title: item.title ?? key, states: [item.phase], facts: [key, item.inbound == true ? "links here" : nil])
                        }
                        .swipeActions {
                            // Only this case's own links can be removed here.
                            if item.inbound != true, let project = detail.project, canReopenOrLink(detail, project: project) {
                                Button("Unlink", role: .destructive) { Task { await unlink(detail.sessionId, key: key) } }
                            }
                        }
                        .contextMenu {
                            if item.inbound != true, let project = detail.project, canReopenOrLink(detail, project: project) {
                                Button("Unlink", systemImage: "minus.circle", role: .destructive) { Task { await unlink(detail.sessionId, key: key) } }
                            }
                        }
                    }
                }
            }
        }
    }

    // MARK: Actions

    private func allowed(_ detail: CaseDetail) -> [CaseAction] {
        guard let project = detail.project, let gates = model.gates else { return [] }
        let closed = detail.isClosed, ship = detail.isShipPhase, draft = gates.canDraft(project)
        var out: [CaseAction] = []
        if ClosedCaseGate.showReopen(canReopen: canReopenOrLink(detail, project: project), closed: closed) { out.append(.reopen) }
        if ClosedCaseGate.showCustomerUpdate(canDraft: draft, closed: closed) { out.append(.customerUpdate) }
        if ClosedCaseGate.showEscalate(canEscalate: gates.canEscalate(project), closed: closed, shipPhase: ship) { out.append(.escalate) }
        if ClosedCaseGate.showAnswer(canDraft: draft, closed: closed, shipPhase: ship) { out.append(.answer) }
        if ClosedCaseGate.showClose(canClose: canClose(detail, project: project), closed: closed) { out.append(.close) }
        if ClosedCaseGate.showLink(canLink: canReopenOrLink(detail, project: project)) { out.append(.link) }
        return out
    }

    /// The step the bar offers next to the session. The rest is in the menu.
    private func main(_ detail: CaseDetail) -> CaseAction? {
        allowed(detail).first { [.reopen, .customerUpdate, .escalate].contains($0) }
    }

    private func more(_ detail: CaseDetail) -> [CaseAction]? {
        let main = main(detail)
        return allowed(detail).filter { $0 != main }
    }

    private func bar(_ detail: CaseDetail) -> some View {
        ActionBar {
            BarButton(title: "Session", icon: "bubble.left.and.bubble.right") { model.pendingRoute = .session(detail.sessionId) }
            if let main = main(detail) {
                BarButton(title: main == .customerUpdate ? "Add update" : label(main), icon: icon(main), main: true) { sheet = main }
            }
        }
    }

    private func label(_ action: CaseAction) -> String {
        switch action {
        case .escalate: "Escalate"
        case .answer: "Mark answered"
        case .customerUpdate: "Customer update"
        case .close: "Close case"
        case .reopen: "Reopen"
        case .link: "Link a related case"
        }
    }

    private func icon(_ action: CaseAction) -> String {
        switch action {
        case .escalate: "arrow.up.circle"
        case .answer: "text.bubble"
        case .customerUpdate: "paperplane"
        case .close: "checkmark.circle"
        case .reopen: "arrow.uturn.backward"
        case .link: "link"
        }
    }

    private func sheetView(_ action: CaseAction, detail: CaseDetail) -> some View {
        CaseActionSheet(action: action, title: label(action), text: action == .customerUpdate ? detail.customerUpdate ?? "" : "") { suffix, body in
            _ = try await model.post(UserAPI.path("sessions", detail.sessionId, "case", suffix), body: body) as OKResponse
            error = nil
            await load(silent: true)
        }
    }

    private func controls(_ detail: CaseDetail) -> Bool {
        if model.gates?.isAdmin == true { return true }
        guard let actor = model.who?.actorId else { return false }
        if detail.ownerId == nil || detail.ownerId?.isEmpty == true { return true }
        if detail.ownerId == actor { return true }
        // Case JSON currently omits co-owners. Hide Close only when that list is present and excludes the actor.
        guard let coOwners = detail.coOwnerIds else { return true }
        return coOwners.contains(actor)
    }

    private func canClose(_ detail: CaseDetail, project: String) -> Bool {
        model.gates?.canCaseWrite(project) == true && controls(detail)
    }

    private func canReopenOrLink(_ detail: CaseDetail, project: String) -> Bool {
        guard model.gates?.canCaseWrite(project) == true else { return false }
        return controls(detail) || model.gates?.canCaseOpen(project) == true
    }

    private func load(silent: Bool = false) async {
        if !silent { state.begin() }
        do {
            let detail: CaseDetail
            if let key, !key.isEmpty {
                detail = try await model.get(UserAPI.path("cases", key))
            } else if let sessionId {
                detail = try await model.get(UserAPI.path("cases", sessionId))
            } else {
                throw APIClientError.http(404, "not found")
            }
            state = .loaded(detail)
        } catch {
            if !silent { state = .failed(error.localizedDescription) }
        }
    }

    private func unlink(_ id: String, key: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", id, "case", "unlink"), body: ["key": key]) as OKResponse
            await load(silent: true)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct CaseActionSheet: View {
    let action: CaseAction
    let title: String
    let send: (String, [String: Any]) async throws -> Void
    @State private var text: String
    @State private var resolution = "answered"
    @State private var phase = "investigate"

    init(action: CaseAction, title: String, text: String, send: @escaping (String, [String: Any]) async throws -> Void) {
        self.action = action
        self.title = title
        self.send = send
        _text = State(initialValue: text)
    }

    var body: some View {
        FormSheet(title: title, confirm: confirm, note: note, disabled: needsText && text.isBlank) {
            switch action {
            case .escalate: try await send("escalate", ["note": text])
            case .answer: try await send("answer", ["note": text])
            case .customerUpdate: try await send("customer-update", ["body": text])
            case .close: try await send("close", CaseClosePost.body(note: text, resolution: resolution))
            case .reopen: try await send("reopen", ["note": text, "phase": phase])
            case .link: try await send("link", ["key": text.trimmingCharacters(in: .whitespacesAndNewlines)])
            }
        } fields: {
            if action == .close {
                Picker("Resolution", selection: $resolution) {
                    ForEach(CaseClosePost.resolutions, id: \.self) { Text(resolutionLabel($0)).tag($0) }
                }
            }
            if action == .reopen {
                Picker("Back to", selection: $phase) {
                    Text("Investigate").tag("investigate")
                    Text("Fixing").tag("fixing")
                }
            }
            if action == .link {
                TextField("Case key, such as WEBAPP-14", text: $text).textInputAutocapitalization(.characters).autocorrectionDisabled()
            } else {
                TextField(action == .customerUpdate ? "What should the customer know?" : "Note (optional)", text: $text, axis: .vertical).lineLimit(4...14)
            }
        }
    }

    private var needsText: Bool { action == .customerUpdate || action == .link }

    private var confirm: String {
        switch action {
        case .escalate: "Escalate"
        case .answer, .customerUpdate: "Save"
        case .close: "Close"
        case .reopen: "Reopen"
        case .link: "Link"
        }
    }

    private var note: String {
        switch action {
        case .escalate: "Moves the case to engineering."
        case .answer: "The case waits for the customer, and its resolution clock stops."
        case .customerUpdate: "Kept on the case. Sending it to the customer is up to you."
        case .close: ""
        case .reopen: "The SLA clocks start again."
        case .link: "Both cases show the link. They must be in the same project."
        }
    }

    private func resolutionLabel(_ value: String) -> String {
        value == "wontfix" ? "Won’t fix" : StatusStyle.label(value)
    }
}

extension CaseDossier {
    var hasText: Bool { summary?.isEmpty == false || !lists.isEmpty }

    var lists: [(title: String, items: [String])] {
        [
            ("Environment", [environment ?? ""]),
            ("Steps to reproduce", reproSteps ?? []),
            ("Evidence", evidence ?? []),
            ("Possible causes", hypotheses ?? []),
            ("Known bugs", knownBugHits ?? []),
            ("Next steps", nextActions ?? []),
        ].map { ($0.0, $0.1.filter { !$0.isBlank }) }.filter { !$0.1.isEmpty }
    }
}
