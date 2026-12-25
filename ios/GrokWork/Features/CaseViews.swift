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
                Section {
                    filter("Show", $scope, ["open", "all"])
                    filter("Phase", $phase, ["", "intake", "investigate", "answered", "fixing", "shipping", "closed"])
                    filter("Owner", $owner, ["", "mine", "unassigned"])
                    filter("Severity", $severity, ["", "critical", "high", "medium", "low"])
                    filter("SLA", $sla, ["", "breached"])
                    Text("shown \(list.shown ?? list.cases.count) · open \(list.openTotal ?? 0) · intake \(list.intake ?? 0) · investigate \(list.investigate ?? 0) · answered \(list.answered ?? 0) · fixing \(list.fixing ?? 0) · shipping \(list.shipping ?? 0) · closed \(list.closed ?? 0) · mine \(list.mine ?? 0) · unassigned \(list.unassigned ?? 0) · breached \(list.breached ?? 0)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                if list.cases.isEmpty {
                    Text("No cases").foregroundStyle(.secondary)
                }
                ForEach(list.cases) { row in
                    NavigationLink(value: row.caseKey.map(Route.caseKey) ?? Route.session(row.sessionId)) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(row.caseKey ?? row.sessionId).font(.headline)
                            Text(row.title ?? "").font(.subheadline)
                            HStack {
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
                            HStack {
                                if let ref = row.customerRef, !ref.isEmpty { Text(ref).font(.caption.monospaced()) }
                                if let owner = row.ownerName, !owner.isEmpty { Text(owner) }
                                if let engineer = row.engineerName, !engineer.isEmpty { Text(engineer) }
                                if let reporter = row.reporterName, !reporter.isEmpty { Text(reporter) }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            HStack {
                                if let origin = row.origin, !origin.isEmpty { Text(origin) }
                                if let updated = row.updatedAt, !updated.isEmpty { Text(updated) }
                                if let discord = row.discordUrl, let link = URL(string: discord) {
                                    Link("Discord", destination: link)
                                }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
        .clearsFloatingTabBar()
        .navigationTitle(project.map { "\($0) Cases" } ?? "Cases")
        .toolbar {
            if let project, model.gates?.canCaseOpen(project) == true {
                ToolbarItem(placement: .topBarTrailing) {
                    NavigationLink("New", value: Route.newCase(project))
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
            return option == "all" ? "All incl. closed" : "Open cases"
        }
        return option.isEmpty ? title : option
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
            TextField("Title", text: $title)
            TextField("Notes", text: $notes, axis: .vertical)
            TextField("Customer ref", text: $customerRef)
            Picker("Severity", selection: $severity) {
                Text("Critical").tag("critical")
                Text("High").tag("high")
                Text("Medium").tag("medium")
                Text("Low").tag("low")
            }
            AttachmentPicker(files: $attachments)
            if let error { Text(error).foregroundStyle(.red) }
            Button("File case") { Task { await create() } }
        }
        .clearsFloatingTabBar()
        .navigationTitle("New case")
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
                    Text(detail.customerTitle ?? detail.goal ?? detail.caseKey ?? detail.sessionId)
                    if let phase = detail.phase { StatusChip(text: phase) }
                    if let severity = detail.severity, !severity.isEmpty {
                        Text(severity).font(.caption).foregroundStyle(.secondary)
                    }
                    if let ref = detail.customerRef, !ref.isEmpty {
                        Text("ref \(ref)").font(.caption.monospaced())
                    }
                    if let reporter = detail.displayReporter {
                        Text("reporter \(reporter)").font(.caption)
                    }
                    if let engineer = detail.engineerName, !engineer.isEmpty {
                        Text("engineer \(engineer)").font(.caption)
                    }
                    if let source = detail.intakeSource, !source.isEmpty {
                        Text("via \(source)").font(.caption).foregroundStyle(.secondary)
                    }
                    if let sla = detail.sla?.badge { Text(sla).font(.caption) }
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
                            Button("Escalate") { Task { await act(detail.sessionId, "escalate") } }
                        }
                        if ClosedCaseGate.showAnswer(canDraft: model.gates?.canDraft(project) == true, closed: detail.isClosed, shipPhase: detail.isShipPhase) {
                            Button("Answer") { Task { await act(detail.sessionId, "answer") } }
                        }
                        if ClosedCaseGate.showCustomerUpdate(canDraft: model.gates?.canDraft(project) == true, closed: detail.isClosed) {
                            TextField("Customer update", text: $update, axis: .vertical)
                            Button("Send customer update") { Task { await customerUpdate(detail.sessionId) } }
                        }
                        if ClosedCaseGate.showClose(canClose: canClose(detail, project: project), closed: detail.isClosed) {
                            Picker("Resolution", selection: $resolution) {
                                ForEach(CaseClosePost.resolutions, id: \.self) { value in
                                    Text(value).tag(value)
                                }
                            }
                            ConfirmButton(title: "Close case", message: "Close this case?") {
                                Task { await closeCase(detail.sessionId) }
                            }
                        }
                        if ClosedCaseGate.showReopen(canReopen: canReopenOrLink(detail, project: project), closed: detail.isClosed) {
                            Picker("Reopen phase", selection: $reopenPhase) {
                                Text("Investigate").tag("investigate")
                                Text("Fixing").tag("fixing")
                            }
                            Button("Reopen") { Task { await reopen(detail.sessionId) } }
                        }
                        if ClosedCaseGate.showLink(canLink: canReopenOrLink(detail, project: project)) {
                            TextField("Related case key", text: $linkKey)
                            Button("Link") { Task { await link(detail.sessionId, unlink: false) } }
                            Button("Unlink") { Task { await link(detail.sessionId, unlink: true) } }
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
                NavigationLink("Open session", value: Route.session(detail.sessionId))
                if let error { Text(error).foregroundStyle(.red) }
                Color.clear
                    .frame(height: TabBarInset.bottom(focused: model.focusedSessionId != nil))
                    .accessibilityHidden(true)
            }
        }
        .navigationTitle(key ?? "Case")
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
