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

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { list in
            List {
                ForEach(list.cases) { row in
                    NavigationLink(value: row.caseKey.map(Route.caseKey) ?? Route.session(row.sessionId)) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(row.title ?? row.caseKey ?? row.sessionId).lineLimit(2)
                            MetaRow {
                                Text(row.caseKey ?? row.sessionId).font(.caption.monospaced())
                                if project == nil, let proj = row.project, !proj.isEmpty { Text(proj) }
                                if let phase = row.phase { StatusChip(text: phase) }
                                if let severity = row.severity, !severity.isEmpty { StatusChip(text: severity) }
                                if let badge = row.slaBadge, !badge.isEmpty {
                                    StatusChip(text: badge)
                                } else if row.slaBreached == true {
                                    StatusChip(text: "SLA")
                                }
                                if row.slaHeld == true { StatusChip(text: "held") }
                                if row.needsEngineer == true { StatusChip(text: "needs engineer") }
                                if row.running == true { StatusChip(text: "running") }
                                if let queue = row.queue, queue > 0 { StatusChip(text: "\(queue) queued") }
                                if let resolution = row.resolution, !resolution.isEmpty { StatusChip(text: resolution) }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            if let detail = row.slaDetail, !detail.isEmpty {
                                Text(detail).font(.caption).foregroundStyle(.secondary)
                            }
                            if let n = row.prNumber, n > 0 {
                                StatusChip(text: row.prChecksFailing == true ? "PR #\(n) · CI failing" : "PR #\(n) · \(row.prState ?? "")")
                            }
                            if let update = row.customerUpdate, !update.isEmpty {
                                Text(update).font(.caption).lineLimit(2)
                            } else if let dossier = row.dossierSummary, !dossier.isEmpty {
                                Text(dossier).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                            }
                            MetaRow {
                                if let ref = row.customerRef, !ref.isEmpty { Text(ref).font(.caption.monospaced()) }
                                if let owner = row.ownerName, !owner.isEmpty { Text(owner) }
                                if let engineer = row.engineerName, !engineer.isEmpty, engineer != row.ownerName { Text("Engineer: \(engineer)") }
                                if let reporter = row.reporterName, !reporter.isEmpty, reporter != row.ownerName { Text(reporter) }
                                if let origin = row.origin, !origin.isEmpty { Text(origin) }
                                if let updated = row.updatedAt, !updated.isEmpty { Text(DisplayDate.text(updated)) }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        }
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
                    NavigationLink(value: Route.newCase(project)) { Label("New case", systemImage: "plus") }
                }
            }
        }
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
        if !silent { state = .loading }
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
    @State private var error: String?

    var body: some View {
        Form {
            Section {
                TextField("Title", text: $title)
                TextField("Notes", text: $notes, axis: .vertical).lineLimit(5...14)
            }
            TextField("Customer ref (optional)", text: $customerRef)
            Picker("Severity", selection: $severity) {
                Text("Critical").tag("critical")
                Text("High").tag("high")
                Text("Medium").tag("medium")
                Text("Low").tag("low")
            }
            Section { AttachmentPicker(files: $attachments) }
            if let error { Text(error).foregroundStyle(.red) }
        }
        .clearsFloatingTabBar()
        .navigationTitle("New case")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("File case") { Task { await create() } }
                    .disabled(title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    private func create() async {
        do {
            var body: [String: Any] = [
                "title": title, "notes": notes, "severity": severity, "customerRef": customerRef,
            ]
            AttachmentDraft.put(&body, files: attachments)
            let result: JSONValue = try await model.post(UserAPI.path("projects", project, "cases"), body: body)
            if let id = result["sessionId"]?.string {
                model.pendingLink = .session(id)
            }
        } catch {
            self.error = error.localizedDescription
        }
    }
}

struct CaseDetailView: View {
    @Environment(AppModel.self) private var model
    let key: String?
    let sessionId: String?
    @State private var state: LoadState<CaseDetail> = .idle
    @State private var note = ""
    @State private var update = ""
    @State private var linkKey = ""
    @State private var reopenPhase = "investigate"
    @State private var resolution = "answered"
    @State private var error: String?

    var body: some View {
        LoadBox(state: state, retry: { Task { await load() } }) { detail in
            List {
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(detail.customerTitle ?? detail.goal ?? detail.caseKey ?? detail.sessionId).font(.title3.weight(.semibold))
                        MetaRow {
                            if let phase = detail.phase { StatusChip(text: phase) }
                            if let severity = detail.severity, !severity.isEmpty { StatusChip(text: severity) }
                            if let sla = detail.sla?.badge, !sla.isEmpty { StatusChip(text: sla) }
                        }
                    }
                    if let ref = detail.customerRef, !ref.isEmpty { LabeledContent("Customer ref", value: ref) }
                    if let reporter = detail.displayReporter { LabeledContent("Reporter", value: reporter) }
                    if let engineer = detail.engineerName, !engineer.isEmpty { LabeledContent("Engineer", value: engineer) }
                    if let source = detail.intakeSource, !source.isEmpty { LabeledContent("Source", value: source) }
                    if let slaDetail = detail.sla?.detail, !slaDetail.isEmpty {
                        Text(slaDetail).font(.caption).foregroundStyle(.secondary)
                    }
                    if let update = detail.customerUpdate { Text(update) }
                    if let resolution = detail.resolution, !resolution.isEmpty {
                        Text("resolution \(resolution)").font(.caption)
                    }
                    if let note = detail.resolutionNote, !note.isEmpty {
                        Text(note)
                    }
                    if let dossier = detail.dossier {
                        if let summary = dossier.summary, !summary.isEmpty {
                            Text(summary)
                        }
                        if let next = dossier.nextActions, !next.isEmpty {
                            Text(next.joined(separator: "; ")).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
                if let project = detail.project {
                    Section("Actions") {
                        TextField("Note", text: $note)
                        if ClosedCaseGate.showEscalate(canEscalate: model.gates?.canEscalate(project) == true, closed: detail.isClosed, shipPhase: detail.isShipPhase) {
                            Button { Task { await act(detail.sessionId, "escalate") } } label: { Label("Escalate", systemImage: "arrow.up.circle") }
                        }
                        if ClosedCaseGate.showAnswer(canDraft: model.gates?.canDraft(project) == true, closed: detail.isClosed, shipPhase: detail.isShipPhase) {
                            Button { Task { await act(detail.sessionId, "answer") } } label: { Label("Answer", systemImage: "text.bubble") }
                        }
                        if ClosedCaseGate.showCustomerUpdate(canDraft: model.gates?.canDraft(project) == true, closed: detail.isClosed) {
                            TextField("Customer update", text: $update, axis: .vertical)
                            Button { Task { await customerUpdate(detail.sessionId) } } label: { Label("Send customer update", systemImage: "paperplane") }
                        }
                        if ClosedCaseGate.showClose(canClose: canClose(detail, project: project), closed: detail.isClosed) {
                            Picker("Resolution", selection: $resolution) {
                                ForEach(CaseClosePost.resolutions, id: \.self) { value in
                                    Text(StatusStyle.label(value)).tag(value)
                                }
                            }
                            ConfirmButton(title: "Close case", message: "Close this case?", icon: "checkmark.circle") {
                                Task { await closeCase(detail.sessionId) }
                            }
                        }
                        if ClosedCaseGate.showReopen(canReopen: canReopenOrLink(detail, project: project), closed: detail.isClosed) {
                            Picker("Reopen phase", selection: $reopenPhase) {
                                Text("Investigate").tag("investigate")
                                Text("Fixing").tag("fixing")
                            }
                            Button { Task { await reopen(detail.sessionId) } } label: { Label("Reopen", systemImage: "arrow.uturn.backward") }
                        }
                        if ClosedCaseGate.showLink(canLink: canReopenOrLink(detail, project: project)) {
                            TextField("Related case key", text: $linkKey)
                            Button { Task { await link(detail.sessionId, unlink: false) } } label: { Label("Link", systemImage: "link") }
                            Button { Task { await link(detail.sessionId, unlink: true) } } label: { Label("Unlink", systemImage: "minus.circle") }
                        }
                    }
                }
                if let related = detail.related, !related.isEmpty {
                    Section("Related") {
                        ForEach(related) { item in
                            if let key = item.caseKey {
                                NavigationLink(value: Route.caseKey(key)) {
                                    VStack(alignment: .leading) {
                                        Text(key).font(.body.monospaced())
                                        HStack {
                                            if item.inbound == true { StatusChip(text: "references this") }
                                            if let phase = item.phase, !phase.isEmpty { StatusChip(text: phase) }
                                            if let title = item.title, !title.isEmpty { Text(title) }
                                        }
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                }
                Section { RouteRow("Open session", "bubble.left.and.bubble.right", .session(detail.sessionId)) }
                if let error { Text(error).foregroundStyle(.red) }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(key ?? "Case")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .autoRefresh(every: 15) { await load(silent: true) }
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
        if !silent { state = .loading }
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

    private func act(_ id: String, _ name: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", id, "case", name), body: ["note": note]) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func closeCase(_ id: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", id, "case", "close"), body: CaseClosePost.body(note: note, resolution: resolution)) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func reopen(_ id: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", id, "case", "reopen"), body: [
                "note": note, "phase": reopenPhase,
            ]) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func customerUpdate(_ id: String) async {
        do {
            _ = try await model.post(UserAPI.path("sessions", id, "case", "customer-update"), body: ["body": update]) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func link(_ id: String, unlink: Bool) async {
        do {
            _ = try await model.post(
                UserAPI.path("sessions", id, "case", unlink ? "unlink" : "link"),
                body: ["key": linkKey]
            ) as OKResponse
            await load()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
