import XCTest
@testable import GrokWork

final class ClientLogicTests: XCTestCase {
    func testUploadLimitsMatchUserAPI() {
        XCTAssertEqual(UserAPILimit.requestBytes, 1 << 20)
        XCTAssertEqual(UserAPILimit.decodedUploadBytes, 50 << 20)
        XCTAssertEqual(UserAPILimit.uploadRequestBytes, (50 << 20) + (50 << 20) / 3 + (1 << 20))
        XCTAssertGreaterThan(UserAPILimit.uploadRequestBytes, UserAPILimit.requestBytes)
    }

    func testUserAPIPrefixMatchesBackend() {
        XCTAssertEqual(UserAPI.prefix, "/api/user/v1")
        XCTAssertEqual(UserAPI.path("devices", "phone-1"), "/api/user/v1/devices/phone-1")
        XCTAssertEqual(UserAPI.path("projects", "app", "code", "file"), "/api/user/v1/projects/app/code/file")
        XCTAssertEqual(UserAPI.path("projects", "app", "code", "raw"), "/api/user/v1/projects/app/code/raw")
        XCTAssertEqual(UserAPI.path("projects", "app", "files", "preview"), "/api/user/v1/projects/app/files/preview")
        XCTAssertEqual(UserAPI.path("sessions", "w_1", "questions", "q1", "answer"), "/api/user/v1/sessions/w_1/questions/q1/answer")
        XCTAssertEqual(UserAPI.path("projects", "app", "actions", "runs", "9", "job"), "/api/user/v1/projects/app/actions/runs/9/job")
        XCTAssertEqual(UserAPI.path("config", "model-rates"), "/api/user/v1/config/model-rates")
        XCTAssertEqual(UserAPI.path("projects", "app", "agent"), "/api/user/v1/projects/app/agent")
        XCTAssertEqual(UserAPI.path("projects", "app", "github-images"), "/api/user/v1/projects/app/github-images")
        XCTAssertEqual(UserAPI.path("config", "project-errors-deploys-generate-token"), "/api/user/v1/config/project-errors-deploys-generate-token")
        XCTAssertEqual(UserAPI.path("config", "model-rates", "official"), "/api/user/v1/config/model-rates/official")
        XCTAssertEqual(UserAPI.path("config", "projects", "app", "grok-origin"), "/api/user/v1/config/projects/app/grok-origin")
        XCTAssertEqual(UserAPI.path("config", "project-discord"), "/api/user/v1/config/project-discord")
        XCTAssertEqual(UserAPI.path("config", "project-storage"), "/api/user/v1/config/project-storage")
        XCTAssertEqual(UserAPI.path("projects", "app", "commits", "abcdef123", "revert"), "/api/user/v1/projects/app/commits/abcdef123/revert")
        XCTAssertEqual(UserAPI.path("sessions", "w_1", "verify"), "/api/user/v1/sessions/w_1/verify")
        XCTAssertEqual(UserAPI.path("sessions", "w_1", "ship"), "/api/user/v1/sessions/w_1/ship")
        XCTAssertEqual(UserAPI.path("projects", "app", "checks"), "/api/user/v1/projects/app/checks")
        XCTAssertEqual(UserAPI.path("projects", "app", "checks-file"), "/api/user/v1/projects/app/checks-file")
        XCTAssertEqual(UserAPI.path("projects", "app", "checks", "run-1", "log"), "/api/user/v1/projects/app/checks/run-1/log")
        XCTAssertEqual(UserAPI.path("projects", "app", "memory-suggestions", "sg_1", "keep"), "/api/user/v1/projects/app/memory-suggestions/sg_1/keep")
        XCTAssertEqual(UserAPI.path("agent-chats"), "/api/user/v1/agent-chats")
        XCTAssertEqual(UserAPI.path("config", "project-checks"), "/api/user/v1/config/project-checks")
        XCTAssertEqual(UserAPI.path("config", "checks"), "/api/user/v1/config/checks")
    }

    func testHostURLRequiresHTTPS() throws {
        let explicit = try HostURL.normalize("https://grok.example.com")
        XCTAssertEqual(explicit.scheme, "https")
        XCTAssertEqual(explicit.host, "grok.example.com")
        let implied = try HostURL.normalize("grok.example.com")
        XCTAssertEqual(implied.scheme, "https")
        XCTAssertEqual(implied.host, "grok.example.com")
        XCTAssertThrowsError(try HostURL.normalize("http://grok.example.com"))
        XCTAssertThrowsError(try HostURL.normalize(""))
        do {
            _ = try HostURL.normalize("http://example.invalid")
            XCTFail("HTTP host must be refused")
        } catch {
            XCTAssertEqual(error as? HostURL.Failure, .notHTTPS)
            XCTAssertEqual(error.localizedDescription, "The host must be an HTTPS URL.")
            XCTAssertFalse(error.localizedDescription.contains("GrokWork.HostURL.Failure"))
        }
    }

    func testLoginTokenRequiresGLPrefix() {
        XCTAssertEqual(LoginToken.normalize("  gl_abc_secret  "), "gl_abc_secret")
        XCTAssertNil(LoginToken.normalize("gw_abc_secret"))
        XCTAssertNil(LoginToken.normalize("gl_"))
        XCTAssertNil(LoginToken.normalize("gl_abc secret"))
    }

    func testViewerCannotStartOrOpenAdmin() {
        let who = WhoAmI(
            actorId: "u1",
            displayName: "Viewer",
            role: "viewer",
            projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(startSessions: true, githubWrites: true, merge: true, canShip: true)]
        )
        let gates = Gates(who: who)
        XCTAssertFalse(gates.canStart("app"))
        XCTAssertFalse(gates.canMerge("app"))
        XCTAssertFalse(gates.isAdmin)
        XCTAssertFalse(gates.canGitHubWrite("app"))
        XCTAssertFalse(gates.canAnswerQuestion("app"))
        XCTAssertFalse(gates.canEditModelRates())
        XCTAssertFalse(gates.canAdminConfig())
        XCTAssertFalse(gates.canProjectAgent())
        XCTAssertFalse(gates.canRevert("app"))
        XCTAssertFalse(gates.canDecideNotes("app"))
        XCTAssertFalse(gates.canRunSessionChecks("app", controls: true))
    }

    func testMemberGatesFollowFeaturesAndCaps() {
        let who = WhoAmI(
            actorId: "u2",
            displayName: "Member",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: false, merge: false, startSessions: true, prReviews: true, deploy: false, storage: true),
            capabilities: ["app": .init(startSessions: true, githubWrites: true, merge: true, canShip: true)]
        )
        let gates = Gates(who: who)
        XCTAssertTrue(gates.canStart("app"))
        XCTAssertTrue(gates.canShip("app"))
        XCTAssertFalse(gates.canGitHubWrite("app"))
        XCTAssertFalse(gates.canMerge("app"))
        XCTAssertFalse(gates.canDeploy())
        XCTAssertTrue(gates.canTeamReview())
        XCTAssertFalse(gates.isAdmin)
        XCTAssertTrue(gates.canAnswerQuestion("app"))
        XCTAssertFalse(gates.canEditModelRates())
        XCTAssertFalse(gates.canAdminConfig())
        XCTAssertFalse(gates.canProjectAgent())
        XCTAssertTrue(gates.canStartFixMode("app"))
        XCTAssertTrue(gates.canDecideNotes("app"))
        XCTAssertTrue(gates.canRunSessionChecks("app", controls: false))
        XCTAssertTrue(gates.canGenerateDeploy("app"))
        XCTAssertTrue(gates.canRevert("app"))
        XCTAssertTrue(gates.canCherryPick("app"))
    }

    func testInvestigatorCannotShipFixModesOrGenerateDeploy() {
        let who = WhoAmI(
            actorId: "u4",
            displayName: "Investigator",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: true, merge: false, startSessions: true, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(investigate: true, startSessions: true, canShip: false)]
        )
        let gates = Gates(who: who)
        XCTAssertTrue(gates.canStart("app"))
        XCTAssertFalse(gates.canShip("app"))
        XCTAssertFalse(gates.canStartFixMode("app"))
        XCTAssertFalse(gates.canDecideNotes("app"))
        XCTAssertTrue(gates.canRunSessionChecks("app", controls: true))
        XCTAssertFalse(gates.canRunSessionChecks("app", controls: false))
        XCTAssertFalse(gates.canGenerateDeploy("app"))
        XCTAssertFalse(gates.canRevert("app"))
        XCTAssertEqual(StartMode.visible(canShip: gates.canStartFixMode("app")), ["investigate", "explain"])
    }

    func testAdminCanEditModelRates() {
        let who = WhoAmI(
            actorId: "u3",
            displayName: "Admin",
            role: "admin",
            projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: false, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(startSessions: true, canShip: true)]
        )
        let gates = Gates(who: who)
        XCTAssertTrue(gates.canEditModelRates())
        XCTAssertTrue(gates.canAdminConfig())
        XCTAssertFalse(gates.canAnswerQuestion("app"))
    }

    func testAutoFocusOnlyWhenExactlyOneOwnedOrWatchedRun() {
        let mine = SessionRow(sessionId: "a", project: "app", goal: nil, label: nil, mode: nil, ownerId: "me", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: nil, watching: nil, caseKey: nil)
        let watched = SessionRow(sessionId: "b", project: "app", goal: nil, label: nil, mode: nil, ownerId: "other", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: ["me"], watching: nil, caseKey: nil)
        let visible = SessionRow(sessionId: "c", project: "app", goal: nil, label: nil, mode: nil, ownerId: "other", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: [], watching: false, caseKey: nil)
        XCTAssertEqual(AutoFocus.candidate(sessions: [mine, visible], actorId: "me", currentlyFocused: nil), "a")
        XCTAssertNil(AutoFocus.candidate(sessions: [mine, watched], actorId: "me", currentlyFocused: nil))
        XCTAssertNil(AutoFocus.candidate(sessions: [visible], actorId: "me", currentlyFocused: nil))
        XCTAssertNil(AutoFocus.candidate(sessions: [mine], actorId: "me", currentlyFocused: "a"))
        let watching = SessionRow(sessionId: "d", project: "app", goal: nil, label: nil, mode: nil, ownerId: "other", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: [], watching: true, caseKey: nil)
        XCTAssertEqual(AutoFocus.candidate(sessions: [watching, visible], actorId: "me", currentlyFocused: nil), "d")
    }

    func testSessionDetailDecodesWatchersFilesAndTurns() throws {
        let json = """
        {"sessionId":"w_1","phases":"plan, edit","coOwnerIds":["co"],"watcherIds":["me"],"watching":true,"runFiles":[{"name":"out.txt","contentType":"text/plain","size":12}],"artifacts":[{"name":"report.xlsx","contentType":"application/vnd.ms-excel","size":40}],"turns":[{"n":2,"files":[{"name":"shot.png","contentType":"image/png","size":9}]}]}
        """.data(using: .utf8)!
        let detail = try JSONDecoder().decode(SessionDetail.self, from: json)
        XCTAssertEqual(detail.coOwnerIds, ["co"])
        XCTAssertEqual(detail.watching, true)
        XCTAssertEqual(detail.runFiles?.first?.name, "out.txt")
        XCTAssertEqual(detail.artifacts?.first?.size, 40)
        XCTAssertEqual(detail.turns?.first?.n, 2)
        XCTAssertEqual(detail.turns?.first?.files?.first?.contentType, "image/png")
        XCTAssertEqual(detail.phases?.text, "plan, edit")
        XCTAssertEqual(detail.listedFiles.map(\.file.name), ["report.xlsx", "out.txt"])
        XCTAssertEqual(detail.listedFiles.map(\.label), [
            "report.xlsx · application/vnd.ms-excel · 40 B",
            "Run · out.txt · text/plain · 12 B",
        ])
        XCTAssertEqual(detail.listedFiles[1].downloadPath(sessionId: "w_1"), "/api/user/v1/sessions/w_1/run/files/out.txt")
    }

    func testActiveRunIsTitledByItsGoal() throws {
        let named = try JSONDecoder().decode(ActiveRun.self, from: Data(#"{"sessionId":"w_1","goal":"Fix retries","activity":"editing files"}"#.utf8))
        XCTAssertEqual(named.title, "Fix retries")
        let bare = try JSONDecoder().decode(ActiveRun.self, from: Data(#"{"sessionId":"w_1","activity":""}"#.utf8))
        XCTAssertEqual(bare.title, "Working")
    }

    func testEarlierTurnsJoinTheNewestOnesWithoutRepeats() throws {
        func detail(_ numbers: ClosedRange<Int>) throws -> SessionDetail {
            let turns = numbers.map { #"{"n":\#($0)}"# }.joined(separator: ",")
            return try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","turns":[\#(turns)]}"#.utf8))
        }
        let page = try detail(4...6)
        XCTAssertEqual(page.earlierTurnCount, 3)
        XCTAssertEqual(page.turns(withEarlier: []).compactMap(\.n), [4, 5, 6])
        XCTAssertEqual(page.turns(withEarlier: try detail(1...5).turns ?? []).compactMap(\.n), [1, 2, 3, 4, 5, 6])
        XCTAssertEqual(try detail(1...3).earlierTurnCount, 0)
    }

    func testSessionStatusDecodesPhasesString() throws {
        let json = """
        {"sessionId":"w_1","running":true,"queueLen":0,"phases":"plan, edit"}
        """.data(using: .utf8)!
        let status = try JSONDecoder().decode(SessionStatus.self, from: json)
        XCTAssertEqual(status.phases?.text, "plan, edit")
    }

    func testProjectAgentGateFollowsFeatureAndRole() {
        let memberOn = Gates(who: WhoAmI(
            actorId: "u2", displayName: "Member", role: "member", projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: true, storage: true, projectAgent: true),
            capabilities: [:]
        ))
        XCTAssertTrue(memberOn.canProjectAgent())
        let memberOff = Gates(who: WhoAmI(
            actorId: "u2", displayName: "Member", role: "member", projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: true, storage: true, projectAgent: false),
            capabilities: [:]
        ))
        XCTAssertFalse(memberOff.canProjectAgent())
        let viewer = Gates(who: WhoAmI(
            actorId: "u1", displayName: "Viewer", role: "viewer", projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: true, storage: true, projectAgent: true),
            capabilities: [:]
        ))
        XCTAssertFalse(viewer.canProjectAgent())
    }

    func testGitHubBodyExtractsAttachmentImages() {
        let text = """
        repro
        ![shot](https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee)
        <img src="https://user-images.githubusercontent.com/1/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.png">
        https://github.com/user-attachments/assets/bbbbbbbb-cccc-dddd-eeee-ffffffffffff
        ![raw](https://github.com/acme/app/raw/main/secret.png)
        """
        XCTAssertEqual(GitHubBody.imageURLs(in: text), [
            "https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
            "https://user-images.githubusercontent.com/1/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.png",
            "https://github.com/user-attachments/assets/bbbbbbbb-cccc-dddd-eeee-ffffffffffff",
        ])
        XCTAssertFalse(GitHubBody.isAttachmentURL("https://github.com/acme/app/raw/main/secret.png"))
    }

    func testGitHubBodyReplacesImgTagWithImage() {
        let text = """
        server error.

        <img width="1468" height="884"
        alt="image" src="https://github.com/user-attachments/assets/38ff5734-053d-4494-ac53-484dae7be495" />

        link: https://fuse.games/game/create
        """
        let parts = GitHubBody.parts(in: text)
        let visible = parts.compactMap { part -> String? in
            if case .text(let chunk) = part { return chunk }
            return nil
        }.joined()
        XCTAssertFalse(visible.contains("<img"))
        XCTAssertFalse(visible.contains("user-attachments"))
        XCTAssertTrue(visible.contains("server error."))
        XCTAssertTrue(visible.contains("https://fuse.games/game/create"))
        XCTAssertEqual(parts.compactMap { part -> String? in
            if case .image(let url) = part { return url }
            return nil
        }, ["https://github.com/user-attachments/assets/38ff5734-053d-4494-ac53-484dae7be495"])
        XCTAssertEqual(GitHubBody.imageURLs(in: text), [
            "https://github.com/user-attachments/assets/38ff5734-053d-4494-ac53-484dae7be495",
        ])
        let markdown = "![shot](https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee)"
        let markdownVisible = GitHubBody.parts(in: markdown).compactMap { part -> String? in
            if case .text(let chunk) = part { return chunk }
            return nil
        }.joined()
        XCTAssertFalse(markdownVisible.contains("!["))
        XCTAssertEqual(GitHubBody.imageURLs(in: markdown), [
            "https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
        ])
    }

    func testPRDiffGoSumWithoutGeneratedFlagIsNotGated() throws {
        let json = """
        {"path":"go.sum","adds":2,"dels":0}
        """.data(using: .utf8)!
        let file = try JSONDecoder().decode(DiffFile.self, from: json)
        XCTAssertNil(file.generated)
        XCTAssertFalse(file.gated)
    }

    func testDiffFileGeneratedFlagGatesAndCollapses() throws {
        let json = """
        {"path":"go.sum","generated":true,"adds":2,"dels":0}
        """.data(using: .utf8)!
        let file = try JSONDecoder().decode(DiffFile.self, from: json)
        XCTAssertEqual(file.generated, true)
        XCTAssertTrue(file.gated)
    }

    func testDiffFileBodyDecodesStringHunkLines() throws {
        let json = """
        {"path":"AGENTS.md","hunks":[{"header":"@@ -1,3 +1,3 @@","lines":[" keep","-old line","+new line","\\\\ No newline at end of file"]}],"truncated":false}
        """.data(using: .utf8)!
        let body = try JSONDecoder().decode(DiffFileBody.self, from: json)
        XCTAssertEqual(body.path, "AGENTS.md")
        XCTAssertEqual(body.hunks?.first?.header, "@@ -1,3 +1,3 @@")
        let lines = body.hunks?.first?.lines ?? []
        XCTAssertEqual(lines.map(\.text), [" keep", "-old line", "+new line", "\\ No newline at end of file"])
        XCTAssertEqual(lines.map(\.kind), ["ctx", "del", "add", "meta"])
        XCTAssertEqual(DiffLine.kind(fromUnifiedLine: "+added"), "add")
        XCTAssertEqual(DiffLine.kind(fromUnifiedLine: "-removed"), "del")
        XCTAssertEqual(DiffLine.kind(fromUnifiedLine: " context"), "ctx")
    }

    func testDiffFileLoadIgnoresCancellationAndKeepsRealFailures() {
        XCTAssertTrue(DiffFileLoad.isCancellation(CancellationError()))
        XCTAssertTrue(DiffFileLoad.isCancellation(URLError(.cancelled)))
        XCTAssertTrue(DiffFileLoad.isCancellation(APIClientError.transport("cancelled")))
        XCTAssertTrue(DiffFileLoad.isCancellation(APIClientError.transport("Canceled")))
        XCTAssertFalse(DiffFileLoad.isCancellation(APIClientError.transport("The request timed out.")))
        XCTAssertFalse(DiffFileLoad.isCancellation(APIClientError.decoding))
        XCTAssertFalse(DiffFileLoad.isCancellation(APIClientError.http(500, "boom")))
    }

    func testDiffFileBodyDecodesObjectHunkLines() throws {
        let json = """
        {"path":"main.go","hunks":[{"Header":"@@ -2 +2 @@","Lines":[{"Old":2,"New":2,"Kind":"ctx","Text":" keep"},{"Old":0,"New":3,"Kind":"add","Text":"+added"}]}]}
        """.data(using: .utf8)!
        let body = try JSONDecoder().decode(DiffFileBody.self, from: json)
        let lines = body.hunks?.first?.lines ?? []
        XCTAssertEqual(body.hunks?.first?.header, "@@ -2 +2 @@")
        XCTAssertEqual(lines.map(\.kind), ["ctx", "add"])
        XCTAssertEqual(lines.map(\.text), [" keep", "+added"])
        XCTAssertEqual(lines.first?.old, 2)
        XCTAssertEqual(lines.last?.new, 3)
    }

    func testLiveActivityContentStateDecodesBackendKeys() throws {
        let json = """
        {"project":"app","goal":"ship it","caseKey":"APP-1","phase":"fixing","activity":"edit","elapsed":"0:12","startedAt":"2026-12-23T00:00:00Z","queueLen":1,"label":"running","state":"queued","stale":false}
        """.data(using: .utf8)!
        let state = try JSONDecoder().decode(SessionActivityAttributes.ContentState.self, from: json)
        XCTAssertEqual(state.project, "app")
        XCTAssertEqual(state.goal, "ship it")
        XCTAssertEqual(state.caseKey, "APP-1")
        XCTAssertEqual(state.phase, "fixing")
        XCTAssertEqual(state.activity, "edit")
        XCTAssertEqual(state.elapsed, "0:12")
        XCTAssertEqual(state.startedAt, "2026-12-23T00:00:00Z")
        XCTAssertEqual(state.queueLen, 1)
        XCTAssertEqual(state.label, "running")
        XCTAssertEqual(state.state, "queued")
        XCTAssertEqual(state.stale, false)
        let idle = try JSONDecoder().decode(SessionActivityAttributes.ContentState.self, from: """
        {"project":"app","goal":"","caseKey":"","phase":"","activity":"","elapsed":"","queueLen":0,"label":"done","state":"idle","stale":false}
        """.data(using: .utf8)!)
        XCTAssertEqual(idle.state, "idle")
    }

    func testProjectOverviewDecodesForcePushWhenPresent() throws {
        let json = """
        {"project":"app","forcePushTargets":true}
        """.data(using: .utf8)!
        let overview = try JSONDecoder().decode(ProjectOverview.self, from: json)
        XCTAssertEqual(overview.forcePushTargets, true)
        let absent = try JSONDecoder().decode(ProjectOverview.self, from: #"{"project":"app"}"#.data(using: .utf8)!)
        XCTAssertNil(absent.forcePushTargets)
    }

    func testInboxDisplayKindMatchesRunOutcome() throws {
        XCTAssertEqual(InboxKind.display(kind: "run.done", subject: "Run cancelled"), "run.cancelled")
        XCTAssertEqual(InboxKind.display(kind: "run.done", subject: "Run failed"), "run.failed")
        XCTAssertEqual(InboxKind.display(kind: "run.done", subject: "Run cancelled · 8m 12s · healthathome"), "run.cancelled")
        XCTAssertEqual(InboxKind.display(kind: "run.done", subject: "Run failed · 23m 50s · homeconnect"), "run.failed")
        XCTAssertEqual(InboxKind.display(kind: "run.done", subject: "Run done · 1m 2s · app"), "run.done")
        XCTAssertEqual(InboxKind.display(kind: "review.requested", subject: "Review requested"), "review.requested")
        XCTAssertEqual(InboxKind.display(kind: "sla.breached", subject: "SLA breached"), "sla.breached")

        let json = """
        {"seq":1,"kind":"run.done","subject":"Run cancelled · 8m 12s · healthathome"}
        """.data(using: .utf8)!
        let item = try JSONDecoder().decode(InboxItem.self, from: json)
        XCTAssertEqual(item.kind, "run.done")
        XCTAssertEqual(item.displayKind, "run.cancelled")
        XCTAssertGreaterThanOrEqual(TabBarInset.listBottom, 72)
        XCTAssertGreaterThanOrEqual(TabBarInset.sessionBottom, TabBarInset.listBottom)
        XCTAssertGreaterThanOrEqual(TabBarInset.focusBanner, 64)
        XCTAssertEqual(TabBarInset.bottom(focused: false), TabBarInset.listBottom)
        XCTAssertEqual(TabBarInset.bottom(focused: true), TabBarInset.listBottom + TabBarInset.focusBanner)
    }

    func testSessionTitleHidesRawTaskPrompt() {
        let linear = """
        ## Task (started from web by ACS)
        Fix Linear issue MDS-237: HAH Landing
        Blog Page
        URL: https://linear.app/healthathome/issue/MDS-237/hah-landing-blog-page
        State: Review

        ### Description
        ## สถานะ 9 ธ.
        """
        XCTAssertEqual(
            SessionTitle.display(linear),
            "Fix Linear issue MDS-237: HAH Landing Blog Page"
        )
        let github = """
        ## Task (started from web by ACS)
        Fix GitHub issue healthathome/platform#3264: [HAH][medium] Worker uses time.Local instead of Asia/Bangkok for
        URL: https://github.com/healthathome/platform/issues/3264
        """
        XCTAssertEqual(
            SessionTitle.display(github),
            "Fix GitHub issue healthathome/platform#3264: [HAH][medium] Worker uses time.Local instead of…"
        )
        XCTAssertEqual(SessionTitle.display("Map LineApp flows across platform and hah-lineapp"), "Map LineApp flows across platform and hah-lineapp")
        XCTAssertEqual(SessionTitle.display("  ", fallback: "w_1"), "w_1")
        XCTAssertFalse(SessionTitle.display(linear).contains("## Task"))
        XCTAssertFalse(SessionTitle.display(linear).contains("https://"))
        XCTAssertEqual(
            SessionTitle.banner(goal: "Map LineApp flows across platform and hah-lineapp", caseKey: nil, fallback: "1585329765785804844"),
            "Map LineApp flows across platform and hah-lineapp"
        )
        XCTAssertEqual(
            SessionTitle.banner(goal: "Map LineApp flows across platform and hah-lineapp", caseKey: "WEBAPP-14", fallback: "1585329765785804844"),
            "WEBAPP-14 · Map LineApp flows across platform and…"
        )
        XCTAssertEqual(
            SessionTitle.banner(goal: linear, caseKey: "MDS-237", fallback: "1585329765785804844"),
            "MDS-237 · Fix Linear issue MDS-237: HAH Landing Blog Page"
        )
        XCTAssertEqual(SessionTitle.banner(goal: "  ", caseKey: nil, fallback: "1585329765785804844"), "1585329765785804844")
        XCTAssertFalse(SessionTitle.banner(goal: "Map LineApp flows across platform and hah-lineapp", caseKey: nil, fallback: "1585329765785804844").contains("1585329765785804844"))
    }

    func testDeepLinks() {
        XCTAssertEqual(DeepLink.parse(URL(string: "grokwork://session/w_abc")!), .session("w_abc"))
        XCTAssertEqual(DeepLink.parse(URL(string: "https://grok.example/sessions/w_abc")!), .session("w_abc"))
        XCTAssertEqual(DeepLink.parse(URL(string: "https://grok.example/prs/acme/app/12")!), .pr(owner: "acme", repo: "app", number: 12))
        XCTAssertEqual(DeepLink.parse(URL(string: "https://grok.example/projects/app/deploys/run1")!), .deploy(project: "app", runId: "run1"))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "run.done", "unitId": "w_1"]), .session("w_1"))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "sla.breached", "unitId": "w_2"]), .session("w_2"))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "review.requested", "owner": "acme", "repo": "app", "number": 9]), .pr(owner: "acme", repo: "app", number: 9))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "deploy.done", "project": "app", "runId": "r1"]), .deploy(project: "app", runId: "r1"))
        XCTAssertEqual(DeepLink.parse(URL(string: "https://grok.example/c/WEBAPP-14")!), .caseKey("WEBAPP-14"))
        XCTAssertEqual(DeepLink.parse("/sessions/w_1?project=app"), .session("w_1"))
        XCTAssertEqual(DeepLink.parse("/prs/acme/app/12?project=app"), .pr(owner: "acme", repo: "app", number: 12))
        XCTAssertEqual(DeepLink.parse("/c/WEBAPP-14"), .caseKey("WEBAPP-14"))
        XCTAssertEqual(DeepLink.parse("https://grok.example/projects/app/deploys/run1"), .deploy(project: "app", runId: "run1"))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "review.requested", "url": "/prs/acme/app/9?project=app"]), .pr(owner: "acme", repo: "app", number: 9))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "deploy.done", "url": "https://grok.example/projects/app/deploys/run1"]), .deploy(project: "app", runId: "run1"))
        XCTAssertEqual(DeepLink.parseNotification(["kind": "sla.breached", "url": "/sessions/w_2?project=app"]), .session("w_2"))
    }

    func testCaseAnswerFollowsDraftGate() {
        let escalateOnly = WhoAmI(
            actorId: "u2",
            displayName: "Member",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(investigate: false, draftCustomerReply: false, fileEscalation: true, startSessions: false, githubWrites: false, canShip: false)]
        )
        let gates = Gates(who: escalateOnly)
        XCTAssertTrue(gates.canEscalate("app"))
        XCTAssertTrue(gates.canDraft("app"))
        XCTAssertTrue(gates.canCaseWrite("app"))
        let investigateOnly = Gates(who: WhoAmI(
            actorId: "u3", displayName: "Investigator", role: "member", projects: ["app"],
            features: escalateOnly.features,
            capabilities: ["app": .init(investigate: true, draftCustomerReply: false, fileEscalation: false, startSessions: false, githubWrites: false, canShip: false)]
        ))
        XCTAssertFalse(investigateOnly.canDraft("app"))
        let viewer = Gates(who: WhoAmI(
            actorId: "u1", displayName: "Viewer", role: "viewer", projects: ["app"],
            features: escalateOnly.features, capabilities: escalateOnly.capabilities
        ))
        XCTAssertFalse(viewer.canDraft("app"))
        XCTAssertFalse(viewer.canCaseWrite("app"))
    }

    func testIdleMeansNotRunningAndEmptyQueue() {
        XCTAssertTrue(SessionIdle.isIdle(running: false, queueLen: 0))
        XCTAssertFalse(SessionIdle.isIdle(running: true, queueLen: 0))
        XCTAssertFalse(SessionIdle.isIdle(running: false, queueLen: 2))
    }

    func testWhoAmIDecodesUserMCPShape() throws {
        let json = """
        {"actorId":"u1","displayName":"Ada","role":"member","projects":["app"],
         "features":{"githubWrites":true,"merge":false,"startSessions":true,"prReviews":true,"deploy":false,"storage":true},
         "capabilities":{"app":{"investigate":true,"draftCustomerReply":false,"fileEscalation":true,"startSessions":true,"githubWrites":true,"merge":false,"approve":false,"adminProject":false,"canShip":true}}}
        """.data(using: .utf8)!
        let who = try JSONDecoder().decode(WhoAmI.self, from: json)
        XCTAssertEqual(who.role, "member")
        XCTAssertEqual(who.capabilities["app"]?.canShip, true)
        XCTAssertFalse(Gates(who: who).canMerge("app"))
        XCTAssertNil(who.features.projectAgent)
        XCTAssertFalse(Gates(who: who).canProjectAgent())
    }

    func testBuilderSeesMergeFromCanMergePRs() throws {
        let json = """
        {"actorId":"u5","displayName":"Builder","role":"member","projects":["app"],
         "features":{"githubWrites":true,"merge":true,"startSessions":true,"prReviews":true,"deploy":false,"storage":true},
         "capabilities":{"app":{"investigate":true,"startSessions":true,"githubWrites":true,"merge":false,"canShip":true,"canMergePRs":true}}}
        """.data(using: .utf8)!
        let who = try JSONDecoder().decode(WhoAmI.self, from: json)
        XCTAssertEqual(who.capabilities["app"]?.canMergePRs, true)
        XCTAssertEqual(who.capabilities["app"]?.merge, false)
        XCTAssertTrue(Gates(who: who).canMerge("app"))
        XCTAssertTrue(Gates(who: who).canGitHubWrite("app"))
    }

    func testOperatorCannotMergeOrClose() {
        let who = WhoAmI(
            actorId: "u6",
            displayName: "Operator",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: false, storage: true),
            capabilities: ["app": .init(investigate: true, githubWrites: false, merge: false, canShip: false, canMergePRs: false)]
        )
        let gates = Gates(who: who)
        XCTAssertFalse(gates.canMerge("app"))
        XCTAssertFalse(gates.canGitHubWrite("app"))
        XCTAssertFalse(gates.canShip("app"))
    }

    func testOpenQuestionDecodesOptions() throws {
        let json = """
        {"id":"q1","text":"Ship?","status":"open","options":["Yes","No"]}
        """.data(using: .utf8)!
        let question = try JSONDecoder().decode(OpenQuestion.self, from: json)
        XCTAssertEqual(question.options, ["Yes", "No"])
    }

    func testConfigSnapshotDecodesModelRates() throws {
        let json = """
        {"modelRates":{"grok-4.6":{"inputPerMTok":3,"outputPerMTok":15}}}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.modelRates?["grok-4.6"]?.inputPerMTok, 3)
        XCTAssertNil(snap.modelRates?["grok-4.6"]?.cacheReadPerMTok)
    }

    func testConfigSnapshotDecodesHostReadback() throws {
        let json = """
        {"disabledModels":["old"],"resumeActiveRuns":true,"riskyPathGlobs":"*.pem","riskyPathUseDefault":false}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.disabledModels, ["old"])
        XCTAssertEqual(snap.resumeActiveRuns, true)
        XCTAssertEqual(snap.riskyPathGlobs, "*.pem")
        XCTAssertEqual(snap.riskyPathUseDefault, false)
        XCTAssertNil(snap.maxConcurrentRuns)
        XCTAssertNil(snap.summarizeModel)
    }

    func testConfigSnapshotDecodesRunAndModelReadback() throws {
        let json = """
        {"maxConcurrentRuns":4,"summarizeModel":"grok-4.6","reviewModel":"grok-4.6","askModel":"grok-4.6"}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.maxConcurrentRuns, 4)
        XCTAssertEqual(snap.summarizeModel, "grok-4.6")
        XCTAssertEqual(snap.reviewModel, "grok-4.6")
        XCTAssertEqual(snap.askModel, "grok-4.6")
    }

    func testConfigSnapshotDecodesAPNsWithoutKeyPath() throws {
        let json = """
        {"maxConcurrentRunsUser":2,"apns":{"enabled":true,"teamId":"TEAM","keyId":"KEY","bundleId":"com.acoshift.grokwork","sandbox":true,"keyFileSet":true}}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.maxConcurrentRunsUser, 2)
        XCTAssertEqual(snap.apns?.enabled, true)
        XCTAssertEqual(snap.apns?.teamId, "TEAM")
        XCTAssertEqual(snap.apns?.keyFileSet, true)
    }

    func testClickUpSaveOmitsUnloadedBlankPrefix() {
        let omitted = ClickUpConfigSave.body(
            enabled: true, workspaceId: "w", listId: "l", customIdPrefix: "", prefixLoaded: false, apiKey: ""
        )
        XCTAssertNil(omitted["customIdPrefix"])
        XCTAssertNil(omitted["apiKey"])
        XCTAssertNil(omitted["clearApiKey"])
        let typed = ClickUpConfigSave.body(
            enabled: true, workspaceId: "w", listId: "l", customIdPrefix: "DEV", prefixLoaded: false, apiKey: "typed-key"
        )
        XCTAssertEqual(typed["customIdPrefix"] as? String, "DEV")
        XCTAssertEqual(typed["apiKey"] as? String, "typed-key")
        let cleared = ClickUpConfigSave.body(
            enabled: true, workspaceId: "w", listId: "l", customIdPrefix: "", prefixLoaded: true, apiKey: ""
        )
        XCTAssertEqual(cleared["customIdPrefix"] as? String, "")
        let clearKey = ClickUpConfigSave.body(
            enabled: true, workspaceId: "w", listId: "l", customIdPrefix: "DEV", prefixLoaded: true, apiKey: "", clearApiKey: true
        )
        XCTAssertEqual(clearKey["clearApiKey"] as? Bool, true)
        XCTAssertNil(clearKey["apiKey"])
    }

    func testConfigProjectReadsClickUpPrefixWhenPresent() throws {
        let json = """
        {"projects":[{"clickUpCustomIdPrefix":"DEV"},{"customIdPrefix":"OPS"}]}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(JSONValue.self, from: json)
        let projects = snap["projects"]?.array ?? []
        XCTAssertEqual(projects.first?["clickUpCustomIdPrefix"]?.string, "DEV")
        XCTAssertEqual(projects.last?["customIdPrefix"]?.string, "OPS")
        XCTAssertNil(projects.first?["customIdPrefix"])
    }

    func testConfigFieldSaveOmitsUnloadedBlanksAndSendsLoadedValues() {
        let worktrees = ConfigFieldSave.worktrees(idleDays: 30, terminalDays: 7, worktreeDir: "", dirLoaded: false)
        XCTAssertEqual(worktrees["worktreeIdleTTLDays"] as? Int, 30)
        XCTAssertEqual(worktrees["terminalSessionTTLDays"] as? Int, 7)
        XCTAssertNil(worktrees["worktreeDir"])
        let loadedDir = ConfigFieldSave.worktrees(idleDays: 30, terminalDays: 7, worktreeDir: "", dirLoaded: true)
        XCTAssertEqual(loadedDir["worktreeDir"] as? String, "")

        let board = ConfigFieldSave.board(staleDays: 3, digestChannel: "", channelLoaded: false)
        XCTAssertEqual(board["boardStaleDays"] as? Int, 3)
        XCTAssertNil(board["boardDigestChannel"])
        let typedBoard = ConfigFieldSave.board(staleDays: 3, digestChannel: "123", channelLoaded: false)
        XCTAssertEqual(typedBoard["boardDigestChannel"] as? String, "123")

        let notify = ConfigFieldSave.notify(mode: "errors", longMs: "", longLoaded: false)
        XCTAssertEqual(notify["notifyOnDone"] as? String, "errors")
        XCTAssertNil(notify["notifyOnDoneLongMs"])
        let loadedNotify = ConfigFieldSave.notify(mode: "long_only", longMs: "300000", longLoaded: true)
        XCTAssertEqual(loadedNotify["notifyOnDoneLongMs"] as? Int, 300000)
    }

    func testAdminSaveBodiesOmitUnloadedSecretsAndKeepLoadedSiblings() {
        let unloadedAgent = ConfigFieldSave.agent(
            model: "grok-4", summarizeModel: "", reviewModel: "", askModel: "", quickReviewModel: "",
            grokBin: "", grokBinLoaded: false, claudeBin: "", claudeBinLoaded: false
        )
        XCTAssertNil(unloadedAgent["grokBin"])
        XCTAssertNil(unloadedAgent["claudeBin"])
        XCTAssertNil(unloadedAgent["agyBin"])
        XCTAssertNil(unloadedAgent["autoStandard"])
        let loadedAgent = ConfigFieldSave.agent(
            model: "opus", summarizeModel: "haiku", reviewModel: "sonnet", askModel: "haiku", quickReviewModel: "haiku",
            grokBin: "/opt/grok", grokBinLoaded: true, claudeBin: "", claudeBinLoaded: true,
            projectAgentModel: "claude-sonnet-5-6-low", agyBin: "/opt/agy", agyBinLoaded: true,
            autoLight: "haiku", autoStandard: "opus\ngrok", autoHard: "", autoClassifierModel: "haiku",
            autoMaxUsedPercent: "70",
            quickReviewBackupModels: "haiku", reviewBackupModels: "sonnet", askBackupModels: "", summarizeBackupModels: "haiku"
        )
        XCTAssertEqual(loadedAgent["grokBin"] as? String, "/opt/grok")
        XCTAssertEqual(loadedAgent["claudeBin"] as? String, "")
        XCTAssertEqual(loadedAgent["agyBin"] as? String, "/opt/agy")
        XCTAssertEqual(loadedAgent["projectAgentModel"] as? String, "claude-sonnet-5-6-low")
        XCTAssertEqual(loadedAgent["reviewBackupModels"] as? [String], ["sonnet"])
        XCTAssertNil(loadedAgent["autoStandard"])
        let autoAgent = ConfigFieldSave.agent(
            model: "auto", summarizeModel: "", reviewModel: "", askModel: "", quickReviewModel: "",
            grokBin: "", grokBinLoaded: false, claudeBin: "", claudeBinLoaded: false,
            autoLight: "haiku", autoStandard: "opus\ngrok", autoHard: "", autoClassifierModel: "haiku",
            autoMaxUsedPercent: "70"
        )
        XCTAssertEqual(autoAgent["autoStandard"] as? [String], ["opus", "grok"])
        XCTAssertEqual(autoAgent["autoLight"] as? [String], ["haiku"])
        XCTAssertEqual(autoAgent["autoMaxUsedPercent"] as? Int, 70)
        XCTAssertEqual(ConfigFieldSave.autoMaxUsedRefusal(""), "Auto: pass over a plan that is this full (%) can’t be empty.")
        XCTAssertEqual(ConfigFieldSave.autoMaxUsedRefusal("  "), "Auto: pass over a plan that is this full (%) can’t be empty.")
        XCTAssertEqual(ConfigFieldSave.autoMaxUsedRefusal("-1"), "Auto: pass over a plan that is this full (%) must be a number, 0 or more.")
        XCTAssertEqual(ConfigFieldSave.autoMaxUsedRefusal("nope"), "Auto: pass over a plan that is this full (%) must be a number, 0 or more.")
        XCTAssertNil(ConfigFieldSave.autoMaxUsedRefusal("70"))
        XCTAssertEqual(try? ConfigFieldSave.autoMaxUsedPercentValue("70.4").get(), 70)

        let unloadedStorage = ConfigFieldSave.storage(
            backend: "gcs", bucket: "b", prefix: "p", folderId: "",
            credentialsFile: "", credentialsLoaded: false
        )
        XCTAssertEqual(unloadedStorage["gcsBucket"] as? String, "b")
        XCTAssertNil(unloadedStorage["credentialsFile"])
        let loadedStorage = ConfigFieldSave.storage(
            backend: "gcs", bucket: "b", prefix: "p", folderId: "",
            credentialsFile: "/etc/grokwork/sa.json", credentialsLoaded: true
        )
        XCTAssertEqual(loadedStorage["credentialsFile"] as? String, "/etc/grokwork/sa.json")

        let unloadedGCP = ConfigFieldSave.gcp(
            enabled: true, projectId: "p", projectNumber: "1", service: "api",
            credentialsFile: "", credentialsLoaded: false
        )
        XCTAssertNil(unloadedGCP["credentialsFile"])
        let loadedGCP = ConfigFieldSave.gcp(
            enabled: true, projectId: "p", projectNumber: "1", service: "api",
            credentialsFile: "/etc/grokwork/gcp.json", credentialsLoaded: true
        )
        XCTAssertEqual(loadedGCP["credentialsFile"] as? String, "/etc/grokwork/gcp.json")

        let keptTimeout = ConfigFieldSave.deployEnv(
            env: "prod", requireCapability: "deploy", allowedRefs: ["main"],
            stepTimeout: "", loadedTimeoutMs: 3_600_000
        )
        XCTAssertEqual(keptTimeout["stepTimeoutMaxMs"] as? Int, 3_600_000)
        let typedTimeout = ConfigFieldSave.deployEnv(
            env: "prod", requireCapability: "deploy", allowedRefs: ["main"],
            stepTimeout: "120000", loadedTimeoutMs: 3_600_000
        )
        XCTAssertEqual(typedTimeout["stepTimeoutMaxMs"] as? Int, 120000)
        let newEnv = ConfigFieldSave.deployEnv(
            env: "stage", requireCapability: "", allowedRefs: [],
            stepTimeout: "", loadedTimeoutMs: nil
        )
        XCTAssertNil(newEnv["stepTimeoutMaxMs"])

        let updatedRule = ConfigFieldSave.actionsRule(
            repo: "acme/app", workflow: "deploy.yml", branchesText: "", loadedBranches: ["production", "release"]
        )
        XCTAssertEqual(updatedRule["branches"] as? [String], ["production", "release"])
        let typedRule = ConfigFieldSave.actionsRule(
            repo: "acme/app", workflow: "deploy.yml", branchesText: "main, staging", loadedBranches: ["production"]
        )
        XCTAssertEqual(typedRule["branches"] as? [String], ["main", "staging"])

        let redacted = ConfigFieldSave.deployVar(env: "prod", key: "TOKEN", value: "", secret: false)
        XCTAssertEqual(redacted["secret"] as? Bool, false)
    }

    func testTeamSaveBodyPostsLoadedValuesAndOmitsBlankUnloadedFields() throws {
        let unloaded = ConfigFieldSave.team(
            key: "support", label: "", labelLoaded: false, capabilities: "", capabilitiesLoaded: false
        )
        XCTAssertEqual(unloaded["key"] as? String, "support")
        XCTAssertNil(unloaded["label"])
        XCTAssertNil(unloaded["capabilities"])

        let loaded = ConfigFieldSave.team(
            key: "support", label: "Support", labelLoaded: true, capabilities: "support", capabilitiesLoaded: true
        )
        XCTAssertEqual(loaded["label"] as? String, "Support")
        XCTAssertEqual(loaded["capabilities"] as? String, "support")

        let cleared = ConfigFieldSave.team(
            key: "support", label: "", labelLoaded: true, capabilities: "", capabilitiesLoaded: true
        )
        XCTAssertEqual(cleared["label"] as? String, "")
        XCTAssertEqual(cleared["capabilities"] as? String, "")

        let json = """
        {"teams":[{"key":"support","label":"Support","capabilities":"support","members":["111"]}],"capabilityByUser":[{"id":"222","template":"builder"}],"sla":[{"severity":"sev1","firstResponse":"15","resolution":"60"}]}
        """.data(using: .utf8)!
        let item = try JSONDecoder().decode(JSONValue.self, from: json)
        let team = ConfigFieldSave.teamRow(item["teams"]?.array ?? [], key: "Support")
        XCTAssertEqual(team?["label"]?.string, "Support")
        XCTAssertEqual(team?["capabilities"]?.string, "support")
        XCTAssertEqual(ConfigFieldSave.capabilityTemplate(item["capabilityByUser"]?.array ?? [], id: "222"), "builder")
        XCTAssertEqual(ConfigFieldSave.slaRow(item["sla"]?.array ?? [], severity: "sev1")?["firstResponse"]?.string, "15")
    }

    func testConfigSnapshotDecodesDiscordInviteURL() throws {
        let json = """
        {"clientId":"424242424242424242","inviteURL":"https://discord.com/oauth2/authorize?client_id=424242424242424242&permissions=1&scope=bot","inviteError":"","invitePermissions":1}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.clientId, "424242424242424242")
        XCTAssertEqual(snap.invitePermissions, 1)
        XCTAssertEqual(DiscordInvite.authorizeURL(snap.inviteURL)?.host, "discord.com")
        XCTAssertNil(DiscordInvite.authorizeURL("https://example.com/oauth2/authorize"))
        XCTAssertNil(DiscordInvite.authorizeURL("http://discord.com/oauth2/authorize"))
        XCTAssertNil(snap.inviteURL.flatMap { $0.contains("discordToken") ? $0 : nil })
        let built = DiscordInvite.resolve(inviteURL: nil, clientId: "424242424242424242", permissions: 1)
        XCTAssertEqual(built?.host, "discord.com")
        XCTAssertEqual(built?.path, "/oauth2/authorize")
        XCTAssertTrue(built?.absoluteString.contains("client_id=424242424242424242") == true)
        XCTAssertTrue(built?.absoluteString.contains("scope=bot") == true)
        XCTAssertNil(DiscordInvite.resolve(inviteURL: nil, clientId: nil, permissions: nil))
        XCTAssertEqual(
            DiscordInvite.resolve(inviteURL: snap.inviteURL, clientId: nil, permissions: nil)?.absoluteString,
            snap.inviteURL
        )
    }

    func testConfigReadbackDecodesAgentStorageActionsAndDeployVarSecret() throws {
        let json = """
        {"grokBin":"/opt/grok","claudeBin":"/opt/claude","storage":{"backend":"gcs","credentialsFile":"/etc/sa.json"},"projects":[{"storageCredentialsFile":"/etc/proj.json","gcpCredentialsFile":"/etc/gcp.json","actionsRules":[{"repo":"acme/app","workflow":"deploy.yml","branches":["production","release"]}],"deployEnvs":[{"name":"prod","stepTimeoutMaxMs":3600000,"keys":[{"key":"TOKEN","secret":false},{"key":"PUBLIC","secret":true}]}]}]}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.grokBin, "/opt/grok")
        XCTAssertEqual(snap.claudeBin, "/opt/claude")
        XCTAssertEqual(snap.storage?.credentialsFile, "/etc/sa.json")
        let item = try JSONDecoder().decode(JSONValue.self, from: json)["projects"]?.array?.first
        XCTAssertEqual(ConfigFieldSave.credentialPath(item!, keys: ["storageCredentialsFile", "credentialsFile"]), "/etc/proj.json")
        XCTAssertEqual(ConfigFieldSave.credentialPath(item!, keys: ["gcpCredentialsFile"]), "/etc/gcp.json")
        let rules = ConfigFieldSave.actionsRules(from: item!)
        XCTAssertEqual(rules.first?["workflow"]?.string, "deploy.yml")
        XCTAssertEqual(ConfigFieldSave.branchText(rules[0]), "production, release")
        let rows = item?["deployEnvs"]?.array ?? []
        XCTAssertEqual(ConfigFieldSave.deployVarSecret(rows: rows, env: "prod", key: "TOKEN"), false)
        XCTAssertEqual(ConfigFieldSave.deployVarSecret(rows: rows, env: "prod", key: "PUBLIC"), true)
        XCTAssertNil(ConfigFieldSave.deployVarSecret(rows: rows, env: "prod", key: "NEW"))
        XCTAssertEqual(rows.first?["stepTimeoutMaxMs"]?.int, 3_600_000)
    }

    func testConfigSnapshotDecodesWorktreeBoardAndCIFields() throws {
        let json = """
        {"worktreeIdleTTLDays":30,"terminalSessionTTLDays":14,"autoFixCIMax":4,"storage":{"backend":"gcs","bucket":"b","prefix":"p","folderId":"f"}}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(ConfigSnapshot.self, from: json)
        XCTAssertEqual(snap.terminalSessionTTLDays, 14)
        XCTAssertEqual(snap.autoFixCIMax, 4)
        XCTAssertEqual(snap.storage?.bucket, "b")
        XCTAssertNil(snap.worktreeDir)
        XCTAssertNil(snap.boardDigestChannel)
        XCTAssertNil(snap.notifyOnDoneLongMs)
    }

    func testConfigProjectMembersAndForcePushDecode() throws {
        let json = """
        {"projects":[{"memberIds":["111"],"allowedUserIds":["222"],"forcePushTargets":true}]}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(JSONValue.self, from: json)
        let item = snap["projects"]?.array?.first
        XCTAssertEqual(item?["memberIds"]?.array?.first?.string, "111")
        XCTAssertEqual(item?["allowedUserIds"]?.array?.first?.string, "222")
        XCTAssertEqual(item?["forcePushTargets"]?.bool, true)
    }

    func testConfigProjectErrorIdentifiersDecode() throws {
        let json = """
        {"projects":[{"gcpProjectId":"p","gcpProjectNumber":"1","gcpService":"svc","sentryOrg":"org","sentryProject":"app","sentryBaseURL":"https://sentry.example","deploysErrorsProject":"acme","deploysErrorsLocation":"gke","deploysErrorsDeployment":"api","deploysAPITokenSet":true}]}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(JSONValue.self, from: json)
        let item = snap["projects"]?.array?.first
        XCTAssertEqual(item?["gcpProjectId"]?.string, "p")
        XCTAssertEqual(item?["gcpProjectNumber"]?.string, "1")
        XCTAssertEqual(item?["gcpService"]?.string, "svc")
        XCTAssertEqual(item?["sentryOrg"]?.string, "org")
        XCTAssertEqual(item?["sentryProject"]?.string, "app")
        XCTAssertEqual(item?["sentryBaseURL"]?.string, "https://sentry.example")
        XCTAssertEqual(item?["deploysErrorsProject"]?.string, "acme")
        XCTAssertEqual(item?["deploysErrorsLocation"]?.string, "gke")
        XCTAssertEqual(item?["deploysErrorsDeployment"]?.string, "api")
        XCTAssertNil(item?["apiToken"])
        XCTAssertNil(item?["authToken"])
    }

    func testSecretConfigSaveOmitsBlankSecretsAndSendsClearFlags() {
        let sentryKeep = SecretConfigSave.sentry(
            enabled: true, org: "acme", sentryProject: "app", baseURL: "https://sentry.example", authToken: ""
        )
        XCTAssertNil(sentryKeep["authToken"])
        XCTAssertNil(sentryKeep["clearToken"])
        let sentrySet = SecretConfigSave.sentry(
            enabled: true, org: "acme", sentryProject: "app", baseURL: "", authToken: "typed-token"
        )
        XCTAssertEqual(sentrySet["authToken"] as? String, "typed-token")
        let sentryClear = SecretConfigSave.sentry(
            enabled: true, org: "acme", sentryProject: "app", baseURL: "", authToken: "", clearToken: true
        )
        XCTAssertEqual(sentryClear["clearToken"] as? Bool, true)
        XCTAssertNil(sentryClear["authToken"])

        let deploysKeep = SecretConfigSave.deploys(
            enabled: true, deploysProject: "acme", location: "gke", deployment: "api", apiToken: "  "
        )
        XCTAssertNil(deploysKeep["apiToken"])
        XCTAssertNil(deploysKeep["clearToken"])
        let deploysSet = SecretConfigSave.deploys(
            enabled: true, deploysProject: "acme", location: "gke", deployment: "api", apiToken: "pasted-token"
        )
        XCTAssertEqual(deploysSet["apiToken"] as? String, "pasted-token")
        let deploysClear = SecretConfigSave.deploys(
            enabled: true, deploysProject: "acme", location: "", deployment: "", apiToken: "", clearToken: true
        )
        XCTAssertEqual(deploysClear["clearToken"] as? Bool, true)
        XCTAssertNil(deploysClear["apiToken"])

        let linearKeep = SecretConfigSave.linear(enabled: true, teamKey: "ENG", apiKey: "")
        XCTAssertNil(linearKeep["apiKey"])
        XCTAssertNil(linearKeep["clearApiKey"])
        let linearClear = SecretConfigSave.linear(enabled: true, teamKey: "ENG", apiKey: "", clearApiKey: true)
        XCTAssertEqual(linearClear["clearApiKey"] as? Bool, true)

        let figmaKeep = SecretConfigSave.figma(enabled: true, accountLabel: "acme", apiKey: "")
        XCTAssertNil(figmaKeep["apiKey"])
        let figmaClear = SecretConfigSave.figma(enabled: false, accountLabel: "acme", apiKey: "", clearApiKey: true)
        XCTAssertEqual(figmaClear["clearApiKey"] as? Bool, true)
    }

    func testStorageAndDiscordAdminSaveBodies() throws {
        XCTAssertEqual(SecretConfigSave.storageAction("disable")["action"] as? String, "disable")
        XCTAssertEqual(SecretConfigSave.storageAction("clear")["action"] as? String, "clear")
        let discord = SecretConfigSave.discord(channelId: "ch", guildId: "guild-1")
        XCTAssertEqual(discord["channelId"] as? String, "ch")
        XCTAssertEqual(discord["guildId"] as? String, "guild-1")
        let json = """
        {"channels":[{"channelId":"ch","project":"app"},{"channelId":"other","project":"else"}],"storage":{"configured":true},"projects":[{"discordChannelID":"ch","discordGuildID":"guild-1","storageSource":"disabled","linearAPIKeySet":true,"sentryAuthTokenSet":true}]}
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(JSONValue.self, from: json)
        XCTAssertEqual(SecretConfigSave.mappedChannels(snap["channels"]?.array ?? [], project: "app"), ["ch"])
        XCTAssertEqual(snap["storage"]?["configured"]?.bool, true)
        let item = snap["projects"]?.array?.first
        XCTAssertEqual(item?["discordChannelID"]?.string, "ch")
        XCTAssertEqual(item?["discordGuildID"]?.string, "guild-1")
        XCTAssertEqual(item?["storageSource"]?.string, "disabled")
        XCTAssertEqual(item?["linearAPIKeySet"]?.bool, true)
        XCTAssertEqual(item?["sentryAuthTokenSet"]?.bool, true)
        XCTAssertNil(item?["authToken"])
        XCTAssertNil(item?["apiKey"])
    }

    func testElapsedUsesStartedAtWhenPresent() {
        let start = Date(timeIntervalSince1970: 1_700_000_000)
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime]
        let text = SessionElapsed.display(startedAt: iso.string(from: start), fallback: "server", now: start.addingTimeInterval(75))
        XCTAssertEqual(text, "1:15")
        XCTAssertEqual(SessionElapsed.display(startedAt: "", fallback: "server"), "server")
    }

    func testProjectAgentOlderQueryAndDecode() throws {
        XCTAssertEqual(ProjectAgentQuery.all(false), [:])
        XCTAssertEqual(ProjectAgentQuery.all(true), ["all": "1"])
        let json = """
        {"project":"app","started":true,"older":5,"turns":[{"n":1,"prompt":"hi","response":"ok"}]}
        """.data(using: .utf8)!
        let chat = try JSONDecoder().decode(ProjectAgentChat.self, from: json)
        XCTAssertEqual(chat.older, 5)
        XCTAssertEqual(chat.turns?.count, 1)
    }

    func testFilesListDecodesDriveFolderURL() throws {
        let json = """
        {"files":[{"name":"brief.pdf","key":"brief.pdf"}],"configured":true,"folderOpenURL":"https://drive.google.com/drive/folders/abc"}
        """.data(using: .utf8)!
        let list = try JSONDecoder().decode(FileList.self, from: json)
        XCTAssertEqual(list.folderOpenURL, "https://drive.google.com/drive/folders/abc")
        XCTAssertEqual(DriveFolderOpen.url(list.folderOpenURL)?.absoluteString, "https://drive.google.com/drive/folders/abc")
        XCTAssertNil(DriveFolderOpen.url("http://drive.google.com/drive/folders/abc"))
        XCTAssertNil(DriveFolderOpen.url(""))
        XCTAssertNil(DriveFolderOpen.url(nil))
    }

    func testGrokOriginStatusLabelsMatchWeb() throws {
        let connected = try JSONDecoder().decode(GrokOriginStatus.self, from: Data(#"{"state":"connected","label":"connected"}"#.utf8))
        XCTAssertEqual(connected.displayLabel, "connected")
        let failed = try JSONDecoder().decode(GrokOriginStatus.self, from: Data(#"{"state":"failed","label":"not connected","detail":"origin remote is not available"}"#.utf8))
        XCTAssertEqual(failed.displayLabel, "not connected")
        XCTAssertEqual(failed.detail, "origin remote is not available")
        let unset = try JSONDecoder().decode(GrokOriginStatus.self, from: Data(#"{"state":"unconfigured"}"#.utf8))
        XCTAssertEqual(unset.displayLabel, "not configured")
    }

    func testStartModesHideShipWithoutCanShipAndEmptyUsesDefault() {
        XCTAssertEqual(StartMode.visible(canShip: true), ["fix", "investigate", "explain", "plan", "operate"])
        XCTAssertEqual(StartMode.visible(canShip: false), ["investigate", "explain"])
        XCTAssertEqual(StartMode.label("", defaultMode: "investigate"), "Project default (investigate)")
        XCTAssertEqual(StartMode.label("fix", defaultMode: ""), "Fix & ship")
        XCTAssertEqual(StartMode.initial(canShip: false), "investigate")
        XCTAssertEqual(StartMode.initial(canShip: true), "")
        XCTAssertFalse(StartMode.showsProjectDefault(canShip: false))
        XCTAssertTrue(StartMode.showsProjectDefault(canShip: true))
        XCTAssertEqual(IssueListFilter.default, "active")
        XCTAssertTrue(IssueListFilter.segments.contains("active"))
        XCTAssertEqual(SessionListFilter.default, "active")
        XCTAssertTrue(SessionListFilter.options.contains { $0.value == "needs_review" })
        XCTAssertTrue(SessionListFilter.options.contains { $0.value == "abandoned" })
    }

    func testSessionListQuerySendsStateMineAndSearch() {
        XCTAssertEqual(
            SessionListQuery.build(project: "app", state: "running", mine: true, q: " login "),
            ["project": "app", "state": "running", "mine": "1", "q": "login"]
        )
        XCTAssertEqual(SessionListQuery.build(project: nil, state: "", mine: false, q: ""), [:])
    }

    func testRepoQueryAndDispatchBodyOmitEmptyAndGateModel() {
        XCTAssertEqual(RepoQuery.build(owner: "acme", repo: "web"), ["owner": "acme", "repo": "web"])
        XCTAssertEqual(RepoQuery.build(owner: "", repo: ""), [:])
        var body: [String: Any] = [:]
        RepoQuery.put(&body, owner: "acme", repo: "web")
        XCTAssertEqual(body["owner"] as? String, "acme")
        XCTAssertEqual(body["repo"] as? String, "web")
        let shipped = DispatchBody.build(extra: " look ", model: "opus", forceNew: true, canShip: true)
        XCTAssertEqual(shipped["extra"] as? String, "look")
        XCTAssertEqual(shipped["model"] as? String, "opus")
        XCTAssertEqual(shipped["forceNew"] as? Bool, true)
        XCTAssertNil(shipped["threadId"])
        let reused = DispatchBody.build(extra: "", model: "", forceNew: false, canShip: true, threadId: "w_bound")
        XCTAssertEqual(reused["threadId"] as? String, "w_bound")
        let limited = DispatchBody.build(extra: "", model: "opus", forceNew: false, canShip: false)
        XCTAssertNil(limited["model"])
        XCTAssertNil(limited["forceNew"])
    }

    func testQueueDequeueUsesChosenTaskId() {
        let body = QueuePick.dequeueBody(taskId: "task-last")
        XCTAssertEqual(body["taskId"] as? String, "task-last")
        XCTAssertNil(body["index"])
    }

    func testAttachmentDraftEncodesBase64AndRaisesBodyLimit() {
        let draft = AttachmentDraft(name: "shot.png", data: Data([0x89, 0x50]))
        XCTAssertEqual(draft.json["name"] as? String, "shot.png")
        XCTAssertEqual(draft.json["encoding"] as? String, "base64")
        XCTAssertEqual(draft.json["content"] as? String, Data([0x89, 0x50]).base64EncodedString())
        var body: [String: Any] = ["prompt": "hi"]
        AttachmentDraft.put(&body, files: [draft])
        XCTAssertEqual((body["attachments"] as? [[String: Any]])?.count, 1)
        XCTAssertEqual(UserAPILimit.bodyLimit(for: "/api/user/v1/projects/app/sessions"), UserAPILimit.uploadRequestBytes)
        XCTAssertEqual(UserAPILimit.bodyLimit(for: "/api/user/v1/sessions/w_1/continue"), UserAPILimit.uploadRequestBytes)
        XCTAssertEqual(UserAPILimit.bodyLimit(for: "/api/user/v1/projects/app/cases"), UserAPILimit.uploadRequestBytes)
        XCTAssertEqual(UserAPILimit.bodyLimit(for: "/api/user/v1/projects/app/files/upload"), UserAPILimit.uploadRequestBytes)
        XCTAssertEqual(UserAPILimit.bodyLimit(for: "/api/user/v1/projects/app/folder/upload"), UserAPILimit.uploadRequestBytes)
        XCTAssertEqual(UserAPILimit.bodyLimit(for: "/api/user/v1/projects/app/issues"), UserAPILimit.requestBytes)
    }

    func testDeployTriggerRequiresServiceAndShownShaWhenGated() {
        XCTAssertNil(DeployTriggerBody.build(service: "web", env: "prod", ref: "main", owner: "acme", repo: "app", expectSha: "", gated: true))
        let body = DeployTriggerBody.build(service: "web", env: "prod", ref: "main", owner: "acme", repo: "app", expectSha: "abc", gated: true)
        XCTAssertEqual(body?["service"] as? String, "web")
        XCTAssertEqual(body?["owner"] as? String, "acme")
        XCTAssertEqual(body?["repo"] as? String, "app")
        XCTAssertEqual(body?["expectSha"] as? String, "abc")
    }

    func testAddMemberIncludesTemplateInTheSamePost() {
        let body = ConfigFieldSave.addMember(id: "google:1", template: " investigator ")
        XCTAssertEqual(body["id"] as? String, "google:1")
        XCTAssertEqual(body["template"] as? String, "investigator")
        XCTAssertNil(ConfigFieldSave.addMember(id: "u1", template: "  ")["template"])
    }

    func testSignedInJSONDecodesQueueReposAndDeployBoard() throws {
        let overview = try JSONDecoder().decode(ProjectOverview.self, from: Data(#"{"project":"app","defaultMode":"investigate","githubRepos":[{"owner":"acme","repo":"web"}]}"#.utf8))
        XCTAssertEqual(overview.defaultMode, "investigate")
        XCTAssertEqual(overview.githubRepos?.first?.slug, "acme/web")
        let detail = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","queue":[{"taskId":"t2","authorName":"Ada","mode":"investigate","position":2}]}"#.utf8))
        XCTAssertEqual(detail.queue?.first?.taskId, "t2")
        XCTAssertEqual(detail.queue?.first?.position, 2)
        let deploys = try JSONDecoder().decode(DeployList.self, from: Data(#"{"runs":[],"owner":"acme","repo":"web","sha":"abc","ref":"origin/main","canGenerate":true,"gated":{"prod":true},"repos":[{"owner":"acme","repo":"web"}],"rows":[{"service":"api","cells":[{"env":"prod","deployable":true,"steps":2}]}]}"#.utf8))
        XCTAssertEqual(deploys.sha, "abc")
        XCTAssertEqual(deploys.gated?["prod"], true)
        XCTAssertEqual(deploys.rows?.first?.service, "api")
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.steps, 2)
        XCTAssertEqual(deploys.rows?.first?.dir, nil)
        XCTAssertEqual(UserAPI.path("projects", "app", "issues", "fix"), "/api/user/v1/projects/app/issues/fix")
    }

    func testInvestigatorStorageWriteUsesEscalationNotShip() {
        let who = WhoAmI(
            actorId: "u5",
            displayName: "Investigator",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: true, merge: false, startSessions: true, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(investigate: true, fileEscalation: true, startSessions: true, canShip: false)]
        )
        let gates = Gates(who: who)
        XCTAssertTrue(gates.canStorageWrite("app"))
        XCTAssertFalse(gates.canStartFixMode("app"))
        let ops = WhoAmI(
            actorId: "u6",
            displayName: "Ops",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: false, merge: false, startSessions: true, prReviews: false, deploy: false, storage: true),
            capabilities: ["app": .init(safeOps: true, startSessions: true, canShip: false)]
        )
        XCTAssertTrue(Gates(who: ops).canStorageWrite("app"))
        let operatorWho = WhoAmI(
            actorId: "u7",
            displayName: "Operator",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: false, merge: false, startSessions: true, prReviews: false, deploy: false, storage: true),
            capabilities: ["app": .init(investigate: true, startSessions: true, canShip: false)]
        )
        XCTAssertFalse(Gates(who: operatorWho).canStorageWrite("app"))
    }

    func testErrorLocatorReuseQueueAndBrowseQueries() throws {
        XCTAssertEqual(ErrorLocator.query(location: " asia ", name: " api "), ["location": "asia", "name": "api"])
        var body: [String: Any] = [:]
        ErrorLocator.put(&body, location: "asia", name: "api")
        XCTAssertEqual(body["location"] as? String, "asia")
        XCTAssertEqual(body["name"] as? String, "api")
        XCTAssertEqual(ReusePick.defaultThreadId([BoundSession(sessionId: "w_1", goal: "one", label: "open", ownerId: "u", sessionKind: nil)]), "w_1")
        let history = [
            BoundSession(sessionId: "w_done", goal: "done", label: "done", ownerId: "u", sessionKind: nil),
            BoundSession(sessionId: "w_review", goal: "review", label: "open", ownerId: "u", sessionKind: "pr_review"),
            BoundSession(sessionId: "w_open", goal: "open", label: "open", ownerId: "u", sessionKind: nil),
        ]
        XCTAssertEqual(ReusePick.pickerSessions(fixHits: nil, sessions: history).map(\.sessionId), ["w_open"])
        XCTAssertEqual(ReusePick.pickerSessions(fixHits: [history[2]], sessions: history).map(\.sessionId), ["w_open"])
        XCTAssertTrue(WorkState.isFixing("FIXING"))
        XCTAssertFalse(WorkState.isFixing("fixing-no"))
        var browseRef = "origin/old"
        var browsePage = 3
        CatalogBrowse.reset(ref: &browseRef, page: &browsePage)
        XCTAssertEqual(browseRef, "")
        XCTAssertEqual(browsePage, 1)
        var codeRef = "origin/old"
        var codeCommit = "abc"
        var codePath = "cmd"
        CatalogBrowse.reset(ref: &codeRef, commit: &codeCommit, path: &codePath)
        XCTAssertEqual(codeRef, "")
        XCTAssertEqual(codeCommit, "")
        XCTAssertEqual(codePath, "")
        XCTAssertEqual(
            ErrorsListQuery.build(src: "deploys", cursor: " next ", status: "open", sort: "count"),
            ["src": "deploys", "cursor": "next", "status": "open", "sort": "count"]
        )
        let reopen = ErrorResolveBody.build(status: "open", location: "asia", name: "api")
        XCTAssertEqual(reopen["status"] as? String, "open")
        XCTAssertEqual(reopen["location"] as? String, "asia")
        XCTAssertEqual(
            ActionsListQuery.build(owner: "acme", repo: "web", branch: "main", workflow: "ci.yml"),
            ["owner": "acme", "repo": "web", "branch": "main", "workflow": "ci.yml"]
        )
        XCTAssertTrue(QueuePick.canRemove(authorId: "me", actorId: "me", canControl: false))
        XCTAssertFalse(QueuePick.canRemove(authorId: "them", actorId: "me", canControl: false))
        XCTAssertTrue(QueuePick.canRemove(authorId: "them", actorId: "me", canControl: true))
        XCTAssertEqual(
            CodeQuery.build(owner: "acme", repo: "web", ref: "origin/main", commit: "abc", path: "cmd"),
            ["owner": "acme", "repo": "web", "ref": "origin/main", "commit": "abc", "path": "cmd"]
        )
        XCTAssertEqual(
            CommitsQuery.build(owner: "acme", repo: "web", ref: "origin/release", page: 2),
            ["owner": "acme", "repo": "web", "ref": "origin/release", "page": "2"]
        )
        let dispatch = ActionsDispatchBody.build(workflow: "ci.yml", ref: "main", owner: "acme", repo: "web", inputs: ["env": "prod"])
        XCTAssertEqual((dispatch["inputs"] as? [String: String])?["env"], "prod")
        let error = try JSONDecoder().decode(ErrorRow.self, from: Data(#"{"id":"e1","title":"boom","location":"asia","resource":"api","status":"resolved","count":4,"url":"https://console.example/e1","culprit":"pod-a","lastSeen":"2026-12-24T01:02:03Z","sample":"panic","recent":[{"timestamp":"2026-12-24T01:02:03Z","culprit":"pod-a","extra":"asia"}],"sessions":[{"sessionId":"w_9","goal":"fix"}]}"#.utf8))
        XCTAssertEqual(error.errorId, "e1")
        XCTAssertEqual(error.location, "asia")
        XCTAssertEqual(error.sessions?.first?.sessionId, "w_9")
        XCTAssertEqual(error.sample, "panic")
        XCTAssertEqual(error.status, "resolved")
        XCTAssertEqual(error.count, 4)
        XCTAssertEqual(error.url, "https://console.example/e1")
        XCTAssertTrue(error.isResolved)
        XCTAssertEqual(error.recent?.first?.culprit, "pod-a")
        let page = try JSONDecoder().decode(ErrorList.self, from: Data(#"{"errors":[],"nextCursor":"c2"}"#.utf8))
        XCTAssertEqual(page.nextCursor, "c2")
        let spend = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","spend":{"turns":2,"tokens":30,"dollars":1.5,"hasCost":true,"partial":false}}"#.utf8))
        XCTAssertEqual(spend.spend?.tokens, 30)
        XCTAssertTrue(spend.spend?.strip.contains("30 tokens") == true)
        let workflow = try JSONDecoder().decode(WorkflowRow.self, from: Data(#"{"id":7,"name":"CI","path":".github/workflows/ci.yml","dispatchable":true,"locked":true,"branches":["main"],"inputs":[{"name":"env","required":true,"type":"choice","options":["prod"]}]}"#.utf8))
        XCTAssertEqual(workflow.inputs?.first?.name, "env")
        XCTAssertEqual(workflow.locked, true)
        XCTAssertEqual(workflow.branches, ["main"])
        let issue = try JSONDecoder().decode(IssueRow.self, from: Data(#"{"number":4,"workState":"FIXING","sessions":[{"sessionId":"w_done","label":"done"}],"fixHits":[{"sessionId":"w_open","label":"open"}],"tasklist":[{"text":"one","rawLine":"- [ ] one","checked":false}],"plan":true}"#.utf8))
        XCTAssertEqual(issue.fixHits?.first?.sessionId, "w_open")
        XCTAssertEqual(issue.tasklist?.first?.rawLine, "- [ ] one")
        XCTAssertEqual(issue.plan, true)
        let pr = try JSONDecoder().decode(PRDetail.self, from: Data(#"{"sessions":[{"sessionId":"w_review","sessionKind":"pr_review"}],"fixHits":[{"sessionId":"w_work"}]}"#.utf8))
        XCTAssertEqual(pr.fixHits?.first?.sessionId, "w_work")
        XCTAssertEqual(pr.sessions?.first?.sessionKind, "pr_review")
        XCTAssertEqual(SessionListQuery.build(project: "app", state: SessionListFilter.default, mine: false, q: ""), ["project": "app", "state": "active"])
    }

    func testIssueDetailSourcesClosedContinueAndSpendDecode() throws {
        let issue = try JSONDecoder().decode(IssueRow.self, from: Data(#"{"number":4,"title":"crash","state":"OPEN","author":"alice","workState":"FIXING","url":"https://github.com/acme/app/issues/4","labels":["bug"],"linkedPRs":[{"number":9,"url":"https://github.com/acme/app/pull/9","title":"fix crash","state":"OPEN","owner":"acme","repo":"app"}]}"#.utf8))
        XCTAssertTrue(WorkState.isFixing(issue.workState))
        XCTAssertEqual(issue.author, "alice")
        XCTAssertEqual(issue.url, "https://github.com/acme/app/issues/4")
        XCTAssertEqual(issue.labels, ["bug"])
        XCTAssertEqual(issue.linkedPRs?.first?.number, 9)
        XCTAssertEqual(issue.linkedPRs?.first?.owner, "acme")
        let overview = try JSONDecoder().decode(ProjectOverview.self, from: Data(#"{"project":"app","errorSources":[{"src":"deploys","label":"deploys.app"},{"src":"sentry","label":"Sentry"}]}"#.utf8))
        XCTAssertEqual(overview.errorSources?.map(\.src), ["deploys", "sentry"])
        XCTAssertEqual(ErrorListFilter.firstSrc(overview.errorSources, current: ""), "deploys")
        XCTAssertEqual(ErrorListFilter.statuses(for: "deploys").map(\.id), ["", "open", "resolved"])
        XCTAssertEqual(ErrorListFilter.sorts(for: "sentry").map(\.id), ["", "date", "new", "freq", "user"])
        let errors = try JSONDecoder().decode(ErrorList.self, from: Data(#"{"src":"deploys","errors":[],"sources":[{"src":"deploys","label":"deploys.app"}]}"#.utf8))
        XCTAssertEqual(errors.sources?.first?.label, "deploys.app")
        let closed = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_closed","caseKey":"PROJ-2","phase":"closed","closed":true}"#.utf8))
        XCTAssertTrue(closed.isClosedCase)
        XCTAssertFalse(SessionContinue.visible(canContinue: true, closed: closed.isClosedCase))
        XCTAssertTrue(SessionContinue.visible(canContinue: true, closed: false))
        let historyOnly = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_old","stored":false}"#.utf8))
        XCTAssertFalse(historyOnly.isStored)
        XCTAssertFalse(SessionStop.visible(canControl: true, stored: historyOnly.isStored))
        let live = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_live"}"#.utf8))
        XCTAssertTrue(live.isStored)
        XCTAssertTrue(SessionStop.visible(canControl: true, stored: live.isStored))
        XCTAssertFalse(SessionStop.visible(canControl: false, stored: true))
        let spend = try JSONDecoder().decode(SpendReport.self, from: Data(#"{"total":{"key":"","turns":2,"tokens":30,"dollars":1.5},"byMonth":[{"key":"2026-12","turns":2,"tokens":30}],"byProject":[],"byActor":[],"bySession":[],"unpricedModels":["grok"],"partial":true}"#.utf8))
        XCTAssertEqual(spend.total.tokens, 30)
        XCTAssertEqual(spend.byMonth?.first?.key, "2026-12")
        XCTAssertEqual(spend.unpricedModels, ["grok"])
        let board = try JSONDecoder().decode(DeployBoard.self, from: Data(#"{"lanes":[{"project":"app","service":"api","env":"prod","hasCurrent":true,"runId":"r1","latestRunId":"r0","latestStatus":"ok","sha":"abc"}],"truncated":false}"#.utf8))
        XCTAssertEqual(board.lanes.first?.openRunId, "r1")
        let job = try JSONDecoder().decode(CherryPickJob.self, from: Data(#"{"id":"j1","status":"conflict","target":"main","files":[{"path":"a.go","content":"<<<<<<<"}]}"#.utf8))
        XCTAssertEqual(job.files?.first?.path, "a.go")
        XCTAssertTrue(CherryPickGate.mayEdit(canPick: true, status: job.status))
        XCTAssertTrue(CherryPickGate.showAbort(canPick: true, status: job.status))
        XCTAssertFalse(CherryPickGate.mayEdit(canPick: true, status: "failed"))
        XCTAssertTrue(CherryPickGate.showAbort(canPick: true, status: "failed"))
        XCTAssertFalse(CherryPickGate.mayEdit(canPick: true, status: "pushed"))
        XCTAssertFalse(CherryPickGate.showAbort(canPick: true, status: "pushed"))
        XCTAssertFalse(CherryPickGate.mayEdit(canPick: false, status: "conflict"))
        XCTAssertFalse(CherryPickGate.showAbort(canPick: false, status: "conflict"))
        let actions = try JSONDecoder().decode(ActionsList.self, from: Data(#"{"workflows":[{"id":1,"name":"CI","path":"ci.yml","branches":["main"]}],"runs":[{"id":2,"branch":"dev"}]}"#.utf8))
        XCTAssertEqual(ActionsFilterChoices.workflows(actions), ["ci.yml"])
        XCTAssertEqual(ActionsFilterChoices.branches(actions), ["main", "dev"])
    }

    func testClickUpLinearDecodeAndClosedCaseHides() throws {
        let task = try JSONDecoder().decode(ClickUpTask.self, from: Data(#"{"id":"abc","name":"Pay wall","status":"open","url":"https://app.clickup.com/t/abc","description":"Customer cannot pay"}"#.utf8))
        XCTAssertEqual(task.description, "Customer cannot pay")
        XCTAssertEqual(task.url, "https://app.clickup.com/t/abc")
        let linear = try JSONDecoder().decode(LinearIssue.self, from: Data(#"{"identifier":"ENG-9","title":"Crash","url":"https://linear.app/acme/issue/ENG-9","description":"stack"}"#.utf8))
        XCTAssertEqual(linear.url, "https://linear.app/acme/issue/ENG-9")
        XCTAssertEqual(linear.description, "stack")
        let closed = try JSONDecoder().decode(CaseDetail.self, from: Data(#"{"sessionId":"w_closed","phase":"closed","closed":true}"#.utf8))
        XCTAssertTrue(closed.isClosed)
        XCTAssertFalse(ClosedCaseGate.showEscalate(canEscalate: true, closed: closed.isClosed, shipPhase: closed.isShipPhase))
        XCTAssertFalse(ClosedCaseGate.showAnswer(canDraft: true, closed: closed.isClosed, shipPhase: closed.isShipPhase))
        XCTAssertFalse(ClosedCaseGate.showCustomerUpdate(canDraft: true, closed: closed.isClosed))
        XCTAssertFalse(ClosedCaseGate.showClose(canClose: true, closed: closed.isClosed))
        XCTAssertTrue(ClosedCaseGate.showReopen(canReopen: true, closed: closed.isClosed))
        XCTAssertTrue(ClosedCaseGate.showLink(canLink: true))
        XCTAssertTrue(ClosedCaseGate.showLabelGoal(canControl: true, closed: true))
        XCTAssertFalse(ClosedCaseGate.showDecisionAnswer(canAnswer: true, closed: true))
        XCTAssertTrue(ClosedCaseGate.showEscalate(canEscalate: true, closed: false, shipPhase: false))
        XCTAssertFalse(ClosedCaseGate.showEscalate(canEscalate: true, closed: false, shipPhase: true))
        XCTAssertTrue(ClosedCaseGate.showLabelGoal(canControl: true, closed: false))
        XCTAssertTrue(ClosedCaseGate.showDecisionAnswer(canAnswer: true, closed: false))
    }

    func testWebDetailFieldsAndDeployHides() throws {
        let linear = try JSONDecoder().decode(LinearIssue.self, from: Data(#"{"identifier":"ENG-9","state":"In Progress","teamKey":"ENG"}"#.utf8))
        XCTAssertEqual(linear.state, "In Progress")
        XCTAssertEqual(linear.teamKey, "ENG")
        let task = try JSONDecoder().decode(ClickUpTask.self, from: Data(#"{"id":"abc","customId":"CU-12","status":"open"}"#.utf8))
        XCTAssertEqual(task.customId, "CU-12")
        XCTAssertEqual(task.displayId, "CU-12")
        let issue = try JSONDecoder().decode(IssueRow.self, from: Data(#"{"number":4,"truncated":true,"tasklist":[{"text":"ship","checked":true,"rawLine":"- [x] ship","sessionUrl":"/sessions/w_1","threadId":"w_1"}]}"#.utf8))
        XCTAssertEqual(issue.truncated, true)
        XCTAssertEqual(issue.tasklist?.first?.sessionId, "w_1")
        let pr = try JSONDecoder().decode(PRDetail.self, from: Data(#"{"number":9,"isDraft":true,"author":"alice","githubUrl":"https://github.com/acme/app/pull/9","additions":3,"deletions":1,"changedFiles":2,"mergeable":"MERGEABLE","commentsOmitted":4}"#.utf8))
        XCTAssertEqual(pr.githubUrl, "https://github.com/acme/app/pull/9")
        XCTAssertEqual(pr.additions, 3)
        XCTAssertEqual(pr.commentsOmitted, 4)
        let session = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","discordUrl":"https://discord.com/channels/1/2","mode":"case","phase":"investigate","elapsed":"1m","startedAt":"2026-12-24T00:00:00Z"}"#.utf8))
        XCTAssertEqual(session.discordUrl, "https://discord.com/channels/1/2")
        XCTAssertEqual(session.elapsed, "1m")
        XCTAssertEqual(session.phase, "investigate")
        let closedCase = try JSONDecoder().decode(CaseDetail.self, from: Data(#"{"sessionId":"w_2","severity":"sev1","customerRef":"ZD-1","reporterName":"Pat","engineerName":"Kim","resolution":"fixed","resolutionNote":"shipped","dossier":{"summary":"pay wall","nextActions":["watch"]},"sla":{"badge":"late","detail":"first response overdue"}}"#.utf8))
        XCTAssertEqual(closedCase.resolutionNote, "shipped")
        XCTAssertEqual(closedCase.dossier?.summary, "pay wall")
        XCTAssertEqual(closedCase.sla?.detail, "first response overdue")
        let commit = try JSONDecoder().decode(CommitRow.self, from: Data(#"{"sha":"abcdef123","authorName":"Ada","authorEmail":"ada@example.com","authorDate":"2026-12-24T00:00:00Z","totalAdds":4,"totalDels":1,"files":[{"path":"a.go"}]}"#.utf8))
        XCTAssertEqual(commit.authorEmail, "ada@example.com")
        XCTAssertEqual(commit.totalAdds, 4)
        XCTAssertNil(commit.revertTargets)
        let error = try JSONDecoder().decode(ErrorRow.self, from: Data(#"{"id":"e1","location":"checkout","resource":"api"}"#.utf8))
        XCTAssertEqual(error.resource, "api")
        let deploy = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"r1","service":"api","ref":"main","actorName":"Ada","status":"running","steps":[{"name":"build","status":"running"}]}"#.utf8))
        XCTAssertEqual(deploy.service, "api")
        XCTAssertEqual(deploy.steps?.first?.name, "build")
        XCTAssertTrue(DeployRunGate.showCancel(canDeploy: true, status: "running"))
        XCTAssertFalse(DeployRunGate.showRedeploy(canDeploy: true, status: "running", runCanDeploy: true))
        XCTAssertFalse(DeployRunGate.showCancel(canDeploy: true, status: "succeeded"))
        XCTAssertTrue(DeployRunGate.showRedeploy(canDeploy: true, status: "succeeded", runCanDeploy: true))
        XCTAssertFalse(DeployRunGate.showRedeploy(canDeploy: false, status: "failed", runCanDeploy: true))
        XCTAssertFalse(DeployRunGate.showRedeploy(canDeploy: true, status: "succeeded", runCanDeploy: false))
        XCTAssertFalse(DeployRunGate.showRedeploy(canDeploy: true, status: "succeeded", runCanDeploy: nil))
        let actions = try JSONDecoder().decode(ActionRunDetail.self, from: Data(#"{"id":2,"workflowName":"CI","branch":"main","headSha":"abc","event":"push","attempt":2,"url":"https://github.com/acme/app/actions/runs/2"}"#.utf8))
        XCTAssertEqual(actions.workflowName, "CI")
        XCTAssertEqual(actions.attempt, 2)
        let account = try JSONDecoder().decode(AccountPage.self, from: Data(#"{"actorId":"1","aliases":["github:9","google:abc"]}"#.utf8))
        XCTAssertEqual(account.aliases, ["github:9", "google:abc"])
        let skills = try JSONDecoder().decode(SkillList.self, from: Data(#"{"skills":[{"name":"scrutinize","source":"user","description":"review"}]}"#.utf8))
        XCTAssertEqual(skills.skills?.first?.source, "user")
    }

    func testWebListGetOpenFieldsDecode() throws {
        let session = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","agent":"grok","model":"grok-4.6","coOwnerIds":["a","b"],"lastVerify":{"name":"unit","ok":true,"summary":"unit pass"}}"#.utf8))
        XCTAssertEqual(session.agent, "grok")
        XCTAssertEqual(session.model, "grok-4.6")
        XCTAssertEqual(session.coOwnerIds?.count, 2)
        XCTAssertEqual(session.lastVerify?.summary, "unit pass")
        let row = try JSONDecoder().decode(SessionRow.self, from: Data(#"{"sessionId":"w_1","turnCount":3,"lastUser":"Ada","updatedAt":"2026-12-24T00:00:00Z","lastPrompt":"do it","prs":[{"number":9,"state":"OPEN"}]}"#.utf8))
        XCTAssertEqual(row.turnCount, 3)
        XCTAssertEqual(row.lastUser, "Ada")
        XCTAssertEqual(row.lastPrompt, "do it")
        XCTAssertEqual(row.prs?.first?.number, 9)
        let history = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","project":"proj","turnCount":4,"turns":[]}"#.utf8))
        XCTAssertEqual(history.project, "proj")
        XCTAssertEqual(history.turnCount, 4)
        let projects = try JSONDecoder().decode(ProjectList.self, from: Data(#"{"projects":[{"name":"proj","running":1,"queued":2,"openPRs":3,"checksFailing":4}]}"#.utf8))
        XCTAssertEqual(projects.projects.first?.running, 1)
        XCTAssertEqual(projects.projects.first?.checksFailing, 4)
        let today = try JSONDecoder().decode(TodayItem.self, from: Data(#"{"caseKey":"PROJ-1","updatedAt":"2026-12-24T00:00:00Z","decisionText":"Ship now?"}"#.utf8))
        XCTAssertEqual(today.caseKey, "PROJ-1")
        XCTAssertEqual(today.decisionText, "Ship now?")
        let inbox = try JSONDecoder().decode(InboxItem.self, from: Data(#"{"seq":1,"kind":"run.done","project":"proj","at":"2026-12-24T00:00:00Z"}"#.utf8))
        XCTAssertEqual(inbox.project, "proj")
        XCTAssertEqual(inbox.at, "2026-12-24T00:00:00Z")
        let search = try JSONDecoder().decode(SearchResponse.self, from: Data(#"{"shown":2,"total":5,"groups":[{"kind":"cases","total":5,"capped":true,"hits":[{"title":"Pay","mono":"PROJ-1","badge":"open"}]}]}"#.utf8))
        XCTAssertEqual(search.shown, 2)
        XCTAssertEqual(search.groups?.first?.capped, true)
        XCTAssertEqual(search.groups?.first?.hits?.first?.mono, "PROJ-1")
        let review = try JSONDecoder().decode(ReviewRow.self, from: Data(#"{"id":"r1","project":"proj","requesterName":"Ada","createdAt":"2026-12-24T00:00:00Z","stale":true}"#.utf8))
        XCTAssertEqual(review.requesterName, "Ada")
        XCTAssertEqual(review.stale, true)
        let caseRow = try JSONDecoder().decode(CaseRow.self, from: Data(#"{"sessionId":"w_2","severity":"sev1","customerRef":"ZD-1","ownerName":"Pat","engineerName":"Kim","reporterName":"Sam","origin":"web","updatedAt":"2026-12-24T00:00:00Z","discordUrl":"https://discord.com/channels/1/2"}"#.utf8))
        XCTAssertEqual(caseRow.reporterName, "Sam")
        XCTAssertEqual(caseRow.origin, "web")
        let issue = try JSONDecoder().decode(IssueRow.self, from: Data(#"{"number":4,"author":"alice","updatedAt":"2026-12-24T00:00:00Z","linkedPRs":[{"number":9}]}"#.utf8))
        XCTAssertEqual(issue.author, "alice")
        XCTAssertEqual(issue.linkedPRs?.first?.number, 9)
        let linear = try JSONDecoder().decode(LinearList.self, from: Data(#"{"team":"ENG","issues":[]}"#.utf8))
        XCTAssertEqual(linear.team, "ENG")
        let clickup = try JSONDecoder().decode(ClickUpList.self, from: Data(#"{"listId":"list-1","tasks":[]}"#.utf8))
        XCTAssertEqual(clickup.listId, "list-1")
        let error = try JSONDecoder().decode(ErrorRow.self, from: Data(#"{"id":"e1","location":"checkout","resource":"api"}"#.utf8))
        XCTAssertEqual(error.location, "checkout")
        let ship = try JSONDecoder().decode(ShipRow.self, from: Data(#"{"number":9,"state":"OPEN","isDraft":true,"ownerName":"Ada","createdAt":"2026-12-24T00:00:00Z","mergeState":"CLEAN","teamRollup":"approved","fromCase":true}"#.utf8))
        XCTAssertEqual(ship.mergeState, "CLEAN")
        XCTAssertEqual(ship.fromCase, true)
        let pr = try JSONDecoder().decode(PRDetail.self, from: Data(#"{"number":9,"truncated":true,"pendingReviewRequests":[{"id":"q1","reviewerName":"Kim"}],"comments":[{"author":"a","createdAt":"2026-12-24T00:00:00Z","url":"https://github.com/acme/app/pull/9#issuecomment-1"}]}"#.utf8))
        XCTAssertEqual(pr.truncated, true)
        XCTAssertEqual(pr.pendingReviewRequests?.first?.reviewerName, "Kim")
        XCTAssertEqual(pr.comments?.first?.url, "https://github.com/acme/app/pull/9#issuecomment-1")
        let opened = try JSONDecoder().decode(CaseDetail.self, from: Data(#"{"sessionId":"w_2","intakeSource":"web"}"#.utf8))
        XCTAssertEqual(opened.intakeSource, "web")
        let account = try JSONDecoder().decode(AccountPage.self, from: Data(#"{"logins":[{"actorId":"github:9","provider":"github","subject":"9","name":"alice","linkedAt":"2026-12-24","handleUnverified":true}]}"#.utf8))
        XCTAssertEqual(account.logins?.first?.provider, "github")
        XCTAssertEqual(account.logins?.first?.handleUnverified, true)
        let deploy = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"r1","subject":"","actorName":"Ada","redeployOf":"r0","refCheck":"waived_redeploy","steps":[{"name":"build","exitCode":2}]}"#.utf8))
        XCTAssertEqual(deploy.displayTitle, "r1")
        XCTAssertEqual(deploy.displayActor, "Ada")
        XCTAssertEqual(deploy.redeployOf, "r0")
        XCTAssertEqual(deploy.steps?.first?.exitCode, 2)
        let titled = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"r2","subject":"cookie fix","actorId":"111"}"#.utf8))
        XCTAssertEqual(titled.displayTitle, "cookie fix")
        XCTAssertEqual(titled.displayActor, "111")
        let searchRedirect = try JSONDecoder().decode(SearchResponse.self, from: Data(#"{"query":"DEMO-1","redirect":{"sessionId":"w_1","project":"demo","caseKey":"DEMO-1"}}"#.utf8))
        XCTAssertEqual(searchRedirect.redirect?.caseKey, "DEMO-1")
        let run = try JSONDecoder().decode(ActionRun.self, from: Data(#"{"id":2,"workflowName":"CI","event":"push","createdAt":"2026-12-24T00:00:00Z"}"#.utf8))
        XCTAssertEqual(run.createdAt, "2026-12-24T00:00:00Z")
        let job = try JSONDecoder().decode(ActionJob.self, from: Data(#"{"id":7,"url":"https://github.com/acme/app/actions/runs/2/job/7","steps":[{"name":"checkout","number":1}]}"#.utf8))
        XCTAssertEqual(job.steps?.first?.name, "checkout")
        let tree = try JSONDecoder().decode(WorktreeRow.self, from: Data(#"{"threadId":"w_1","branch":"grokwork/w_1","idleFor":"2h","busy":true,"idlePastTTL":true,"onDisk":false}"#.utf8))
        XCTAssertEqual(tree.idleFor, "2h")
        XCTAssertEqual(tree.onDisk, false)
        let spend = try JSONDecoder().decode(SpendReportRow.self, from: Data(#"{"models":["grok-4.6"],"lastAt":"2026-12-24T00:00:00Z"}"#.utf8))
        XCTAssertEqual(spend.models?.first, "grok-4.6")
        XCTAssertEqual(spend.lastAt, "2026-12-24T00:00:00Z")
        let code = try JSONDecoder().decode(CodeRead.self, from: Data(#"{"path":"a.go","mode":"100644"}"#.utf8))
        XCTAssertEqual(code.mode, "100644")
    }

    func testPR11gListGetOpenFieldsDecode() throws {
        let projects = try JSONDecoder().decode(ProjectList.self, from: Data(#"{"projects":[{"name":"proj"}],"runs":[{"sessionId":"w_run","project":"proj","elapsed":"1m","queueLen":2,"activity":"edit"}]}"#.utf8))
        XCTAssertEqual(projects.runs?.first?.sessionId, "w_run")
        XCTAssertEqual(projects.runs?.first?.queueLen, 2)
        let overview = try JSONDecoder().decode(ProjectOverview.self, from: Data(#"{"project":"proj","investigate":1,"engineering":2,"draft":3,"closed":4,"answered":5,"fixing":6,"shipping":7,"runs":[{"sessionId":"w_run"}],"recent":[{"sessionId":"w_1","phase":"closed","resolution":"fixed","sessionKind":"imported_pr"}]}"#.utf8))
        XCTAssertEqual(overview.investigate, 1)
        XCTAssertEqual(overview.shipping, 7)
        XCTAssertEqual(overview.runs?.first?.sessionId, "w_run")
        XCTAssertEqual(overview.recent?.first?.phase, "closed")
        XCTAssertEqual(overview.recent?.first?.sessionKind, "imported_pr")
        let session = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","lastVerify":{"ok":false,"exitCode":2,"logTail":"boom"},"turns":[{"n":1,"at":"2026-12-24T00:00:00Z","status":"error","elapsed":"1m 2s","exitCode":7,"sessionId":"cli-1"}]}"#.utf8))
        XCTAssertEqual(session.lastVerify?.exitCode, 2)
        XCTAssertEqual(session.lastVerify?.logTail, "boom")
        XCTAssertEqual(session.turns?.first?.elapsed, "1m 2s")
        XCTAssertEqual(session.turns?.first?.exitCode, 7)
        XCTAssertEqual(session.turns?.first?.sessionId, "cli-1")
        let today = try JSONDecoder().decode(TodayBoard.self, from: Data(#"{"waiting":[{"project":"proj","prNumber":9,"prUrl":"https://github.com/acme/app/pull/9"}],"waitingMatched":3,"sessionMatched":4,"sessionShown":2,"sessions":[{"sessionId":"w_1","phase":"answered","resolution":"answered"}]}"#.utf8))
        XCTAssertEqual(today.waiting?.first?.project, "proj")
        XCTAssertEqual(today.waiting?.first?.prNumber, 9)
        XCTAssertEqual(today.sessionShown, 2)
        XCTAssertEqual(today.sessionMatched, 4)
        let search = try JSONDecoder().decode(SearchResponse.self, from: Data(#"{"kindCap":20,"commitScan":50,"commitsSearched":true,"commitRef":"origin/main"}"#.utf8))
        XCTAssertEqual(search.kindCap, 20)
        XCTAssertEqual(search.commitScan, 50)
        XCTAssertTrue(search.boundsNote.contains("20"))
        let reviews = try JSONDecoder().decode(ReviewList.self, from: Data(#"{"pending":2,"reviews":[{"id":"r1","headSha":"abcdef0","state":"OPEN","project":"proj"}]}"#.utf8))
        XCTAssertEqual(reviews.pending, 2)
        XCTAssertEqual(reviews.reviews?.first?.headSha, "abcdef0")
        XCTAssertEqual(reviews.reviews?.first?.state, "OPEN")
        let cases = try JSONDecoder().decode(CaseList.self, from: Data(#"{"cases":[{"sessionId":"w_2","customerUpdate":"fixed","dossierSummary":"pay wall","resolution":"fixed","running":true,"queue":1}],"intake":1,"investigate":2,"answered":3,"fixing":4,"shipping":5,"closed":6}"#.utf8))
        XCTAssertEqual(cases.cases.first?.customerUpdate, "fixed")
        XCTAssertEqual(cases.cases.first?.queue, 1)
        XCTAssertEqual(cases.answered, 3)
        let ship = try JSONDecoder().decode(ShipBoard.self, from: Data(#"{"rows":[{"sessionId":"w_1","number":9,"sessionCount":2,"running":true}],"changesRequested":1,"approved":2,"total":3}"#.utf8))
        XCTAssertEqual(ship.rows.first?.sessionCount, 2)
        XCTAssertEqual(ship.changesRequested, 1)
        XCTAssertEqual(ship.total, 3)
        let review = try JSONDecoder().decode(TeamReview.self, from: Data(#"{"id":"r1","at":"2026-12-24T00:00:00Z","headSha":"abcdef0","body":"ship it","ghCommentUrl":"https://github.com/acme/app/pull/9#issuecomment-1"}"#.utf8))
        XCTAssertEqual(review.at, "2026-12-24T00:00:00Z")
        XCTAssertEqual(review.freshness(currentHead: "abcdef0"), "fresh")
        let account = try JSONDecoder().decode(AccountPage.self, from: Data(#"{"logins":[{"actorId":"member-1","canonical":true},{"actorId":"github:9","canonical":false}]}"#.utf8))
        XCTAssertEqual(account.logins?.first?.actorId, "member-1")
        XCTAssertEqual(account.logins?.first?.canonical, true)
        let deploy = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"r1","queuedAt":"2026-12-24T00:00:00Z","service":"web","sha":"abcdef0","actorName":"Ada","supersededBy":"r2"}"#.utf8))
        XCTAssertEqual(deploy.queuedAt, "2026-12-24T00:00:00Z")
        XCTAssertEqual(deploy.supersededBy, "r2")
        let action = try JSONDecoder().decode(ActionRun.self, from: Data(#"{"id":2,"headSha":"abcdef0","url":"https://github.com/acme/app/actions/runs/2"}"#.utf8))
        XCTAssertEqual(action.headSha, "abcdef0")
        XCTAssertEqual(action.url, "https://github.com/acme/app/actions/runs/2")
        let tree = try JSONDecoder().decode(WorktreeRow.self, from: Data(#"{"threadId":"w_1","lastActiveAt":"2026-12-24T00:00:00Z","hasSession":true}"#.utf8))
        XCTAssertEqual(tree.lastActiveAt, "2026-12-24T00:00:00Z")
        XCTAssertEqual(tree.hasSession, true)
        let spend = try JSONDecoder().decode(SpendReportRow.self, from: Data(#"{"input":10,"cacheRead":3,"cacheCreation":2,"output":4,"priced":1}"#.utf8))
        XCTAssertEqual(spend.input, 10)
        XCTAssertEqual(spend.priced, 1)
        let codeList = try JSONDecoder().decode(CodeList.self, from: Data(#"{"total":4,"clipped":true,"entries":[{"name":"a.go","path":"a.go","size":12}]}"#.utf8))
        XCTAssertEqual(codeList.total, 4)
        XCTAssertEqual(codeList.clipped, true)
        XCTAssertEqual(codeList.entries?.first?.size, 12)
        let codeFile = try JSONDecoder().decode(CodeRead.self, from: Data(#"{"path":"a.go","size":12,"blob":"abc123","commit":"def456"}"#.utf8))
        XCTAssertEqual(codeFile.size, 12)
        XCTAssertEqual(codeFile.blob, "abc123")
        XCTAssertEqual(codeFile.commit, "def456")
        let files = try JSONDecoder().decode(FileList.self, from: Data(#"{"files":[{"name":"a.txt","size":9,"updated":"2026-12-24T00:00:00Z"}],"total":3,"clipped":true}"#.utf8))
        XCTAssertEqual(files.files.first?.size, 9)
        XCTAssertEqual(files.files.first?.updated, "2026-12-24T00:00:00Z")
        XCTAssertEqual(files.clipped, true)
        XCTAssertEqual(TabBarInset.bottom(focused: true), TabBarInset.listBottom + TabBarInset.focusBanner)
    }

    func testPR11hListGetOpenFieldsDecode() throws {
        XCTAssertTrue(SessionListQuery.signedInDefaultMine)
        XCTAssertEqual(SessionListQuery.build(project: nil, state: "active", mine: SessionListQuery.signedInDefaultMine, q: "")["mine"], "1")
        XCTAssertNil(SessionListQuery.build(project: nil, state: "active", mine: false, q: "")["mine"])
        let projects = try JSONDecoder().decode(ProjectList.self, from: Data(#"{"projects":[{"name":"proj","sessions":3,"lastActivity":"2h ago","inactive":true}]}"#.utf8))
        XCTAssertEqual(projects.projects.first?.sessions, 3)
        XCTAssertEqual(projects.projects.first?.lastActivity, "2h ago")
        XCTAssertEqual(projects.projects.first?.inactive, true)
        let cases = try JSONDecoder().decode(CaseList.self, from: Data(#"{"cases":[{"sessionId":"w_2","project":"proj","slaHeld":true,"slaBadge":"SLA · on hold","slaDetail":"resolution 1h of 4h · on hold","prNumber":9,"prState":"OPEN","prChecksFailing":true}]}"#.utf8))
        XCTAssertEqual(cases.cases.first?.project, "proj")
        XCTAssertEqual(cases.cases.first?.slaHeld, true)
        XCTAssertEqual(cases.cases.first?.slaDetail, "resolution 1h of 4h · on hold")
        XCTAssertEqual(cases.cases.first?.prNumber, 9)
        XCTAssertEqual(cases.cases.first?.prState, "OPEN")
        XCTAssertEqual(cases.cases.first?.prChecksFailing, true)
        let ship = try JSONDecoder().decode(ShipBoard.self, from: Data(#"{"rows":[{"sessionId":"w_1","number":9,"checks":"failing","label":"needs_review","queue":2,"teamReviewSummary":"1 approve","caseTitle":"Pay wall","casePhase":"shipping"}]}"#.utf8))
        XCTAssertEqual(ship.rows.first?.checks, "failing")
        XCTAssertEqual(ship.rows.first?.label, "needs_review")
        XCTAssertEqual(ship.rows.first?.queue, 2)
        XCTAssertEqual(ship.rows.first?.teamReviewSummary, "1 approve")
        XCTAssertEqual(ship.rows.first?.caseTitle, "Pay wall")
        XCTAssertEqual(ship.rows.first?.casePhase, "shipping")
        let sessions = try JSONDecoder().decode(SessionList.self, from: Data(#"{"sessions":[{"sessionId":"w_1","prs":[{"number":4,"state":"OPEN","failing":true}]}],"total":7}"#.utf8))
        XCTAssertEqual(sessions.total, 7)
        XCTAssertEqual(sessions.sessions.first?.prs?.first?.failing, true)
        let today = try JSONDecoder().decode(TodayBoard.self, from: Data(#"{"waiting":[],"waitingMatched":5,"waitingShown":3}"#.utf8))
        XCTAssertEqual(today.waitingShown, 3)
        XCTAssertEqual(today.waitingMatched, 5)
        let session = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","completion":{"status":"Done","fileCount":3,"insertions":42,"deletions":7,"uncommitted":true,"risky":["internal/config/config.go"]}}"#.utf8))
        XCTAssertEqual(session.completion?.status, "Done")
        XCTAssertEqual(session.completion?.fileCount, 3)
        XCTAssertEqual(session.completion?.insertions, 42)
        XCTAssertEqual(session.completion?.deletions, 7)
        XCTAssertEqual(session.completion?.uncommitted, true)
        XCTAssertEqual(session.completion?.risky, ["internal/config/config.go"])
        let history = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","turns":[{"n":1,"files":[{"name":"note.txt","size":5}]}],"artifacts":[{"name":"out.txt","size":5}]}"#.utf8))
        XCTAssertEqual(history.turns?.first?.files?.first?.name, "note.txt")
        XCTAssertEqual(history.artifacts?.first?.name, "out.txt")
        let code = try JSONDecoder().decode(CodeRead.self, from: Data(#"{"path":"link","symlink":true,"submodule":false,"lfs":true,"empty":true,"linkText":"README"}"#.utf8))
        XCTAssertEqual(code.symlink, true)
        XCTAssertEqual(code.submodule, false)
        XCTAssertEqual(code.lfs, true)
        XCTAssertEqual(code.empty, true)
        XCTAssertEqual(code.linkText, "README")
    }

    func testPhoneFixDeployActorAndFocusedInset() throws {
        let named = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"d1","actorId":"111","actorName":"Admin"}"#.utf8))
        XCTAssertEqual(named.displayActor, "Admin")
        let fallback = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"d2","actorId":"111"}"#.utf8))
        XCTAssertEqual(fallback.displayActor, "111")
        XCTAssertEqual(TabBarInset.bottom(focused: true), TabBarInset.listBottom + TabBarInset.focusBanner)
        XCTAssertGreaterThan(TabBarInset.bottom(focused: true), TabBarInset.listBottom)
        XCTAssertEqual(DeployListChrome.recentRunsHeading, "Recent runs")
    }

    func testPR11mDeployPipelineDirStepsPlannedAndGates() throws {
        let deploys = try JSONDecoder().decode(DeployList.self, from: Data(#"{"runs":[],"deployEnabled":true,"notConfigured":false,"rows":[{"service":"api","dir":"services/api","cells":[{"env":"prod","deployable":true,"steps":2,"planned":[{"name":"build","timeoutMs":1200000,"command":"docker build ."},{"name":"rollout","timeoutMs":60000,"command":"kubectl apply"}]}]}]}"#.utf8))
        XCTAssertEqual(deploys.deployEnabled, true)
        XCTAssertEqual(deploys.notConfigured, false)
        XCTAssertEqual(deploys.rows?.first?.dir, "services/api")
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.steps, 2)
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.cellLabel, "prod · 2 steps")
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.planned?.count, 2)
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.planned?.first?.name, "build")
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.planned?.first?.timeoutMs, 1_200_000)
        XCTAssertEqual(deploys.rows?.first?.cells?.first?.planned?.first?.command, "docker build .")
        XCTAssertEqual(DeployListChrome.stepCountLabel(1), "1 step")
        XCTAssertEqual(DeployListChrome.timeoutLabel(1_200_000), "20m")
        XCTAssertEqual(DeployListChrome.noPipelineHeading, "No pipeline yet")
        XCTAssertEqual(DeployListChrome.deploysOffNotice, "Deploys are not enabled for this project")
        XCTAssertTrue(DeployListChrome.showTrigger(canDeploy: true, deployEnabled: true, notConfigured: false))
        XCTAssertFalse(DeployListChrome.showTrigger(canDeploy: true, deployEnabled: false, notConfigured: false))
        XCTAssertFalse(DeployListChrome.showTrigger(canDeploy: true, deployEnabled: true, notConfigured: true))
        let allowed = try JSONDecoder().decode(DeployList.self, from: Data(#"{"runs":[],"deployEnabled":true,"canDeploy":{"prod":false,"dev":true},"rows":[{"service":"api","cells":[{"env":"prod","deployable":true},{"env":"dev","deployable":true}]}]}"#.utf8))
        XCTAssertEqual(allowed.canDeploy?["dev"], true)
        XCTAssertEqual(allowed.canDeploy?["prod"], false)
        XCTAssertFalse(DeployListChrome.showCellDeploy(canTrigger: true, deployable: true, env: "prod", canDeploy: allowed.canDeploy))
        XCTAssertTrue(DeployListChrome.showCellDeploy(canTrigger: true, deployable: true, env: "dev", canDeploy: allowed.canDeploy))
        XCTAssertEqual(DeployListChrome.triggerEnvironments(canTrigger: true, rows: allowed.rows, canDeploy: allowed.canDeploy), ["dev"])
        XCTAssertTrue(DeployListChrome.triggerEnvironments(canTrigger: false, rows: allowed.rows, canDeploy: allowed.canDeploy).isEmpty)
        let runCap = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"r2","status":"succeeded","canDeploy":false}"#.utf8))
        XCTAssertEqual(runCap.canDeploy, false)
        let missing = try JSONDecoder().decode(DeployList.self, from: Data(#"{"runs":[],"notConfigured":true,"deployEnabled":false}"#.utf8))
        XCTAssertEqual(missing.notConfigured, true)
        XCTAssertEqual(missing.deployEnabled, false)
    }

    func testPR11nDeployBoardRunLogAndManifestFields() throws {
        let board = try JSONDecoder().decode(DeployBoard.self, from: Data(#"{"lanes":[{"project":"app","repo":"acme/web","service":"api","env":"prod","hasCurrent":true,"currentUnknown":false,"runId":"r1","sha":"abc","subject":"ship api","actor":"Admin","age":"2h ago","latestStatus":"succeeded"},{"project":"app","service":"web","env":"dev","hasCurrent":false,"currentUnknown":true}],"truncated":true,"projects":1,"live":1,"attention":0}"#.utf8))
        XCTAssertEqual(board.projects, 1)
        XCTAssertEqual(board.live, 1)
        XCTAssertEqual(board.attention, 0)
        XCTAssertEqual(board.lanes.first?.repo, "acme/web")
        XCTAssertEqual(board.lanes.first?.subject, "ship api")
        XCTAssertEqual(board.lanes.first?.actor, "Admin")
        XCTAssertEqual(board.lanes.first?.age, "2h ago")
        XCTAssertEqual(board.lanes.first?.liveLabel, "live")
        XCTAssertEqual(board.lanes.last?.liveLabel, "no deploy in window")
        XCTAssertEqual(DeployBoardChrome.lanesHint(projects: 1), "across 1 project")
        let never = try JSONDecoder().decode(DeployLane.self, from: Data(#"{"project":"app","hasCurrent":false,"currentUnknown":false}"#.utf8))
        XCTAssertEqual(never.liveLabel, "never deployed")
        let run = try JSONDecoder().decode(DeployRun.self, from: Data(#"{"id":"d1","error":"step failed","steps":[{"name":"build","status":"failed","logTrunc":true}]}"#.utf8))
        XCTAssertEqual(run.error, "step failed")
        XCTAssertEqual(run.steps?.first?.logTrunc, true)
        let log = try JSONDecoder().decode(DeployLog.self, from: Data(#"{"log":"tail","clipped":true}"#.utf8))
        XCTAssertEqual(log.clipped, true)
        XCTAssertEqual(DeployListChrome.clippedTailNotice, "Showing the tail only")
        let list = try JSONDecoder().decode(DeployList.self, from: Data(#"{"runs":[],"manifestPath":".grokwork/deploy.yaml"}"#.utf8))
        XCTAssertEqual(list.manifestPath, ".grokwork/deploy.yaml")
        XCTAssertEqual(DeployListChrome.defaultManifestPath, ".grokwork/deploy.yaml")
    }

    func testPR11oBoundSessionBoardAndErrorFields() throws {
        let hit = try JSONDecoder().decode(BoundSession.self, from: Data(#"{"sessionId":"w_1","goal":"fix api","label":"open","ownerId":"member-1","ownerName":"Member","busy":true,"queueLen":2,"sessionKind":"pr_review"}"#.utf8))
        XCTAssertEqual(hit.displayOwner, "Member")
        XCTAssertEqual(hit.kindBadge, "review")
        XCTAssertEqual(hit.busy, true)
        XCTAssertEqual(hit.queueLen, 2)
        XCTAssertTrue(hit.reuseLabel.contains("busy"))
        let idOnly = try JSONDecoder().decode(BoundSession.self, from: Data(#"{"sessionId":"w_2","ownerId":"member-1"}"#.utf8))
        XCTAssertEqual(idOnly.displayOwner, "member-1")
        let imported = try JSONDecoder().decode(BoundSession.self, from: Data(#"{"sessionId":"w_3","sessionKind":"imported_pr"}"#.utf8))
        XCTAssertEqual(imported.kindBadge, "imported")
        let board = try JSONDecoder().decode(DeployBoard.self, from: Data(#"{"lanes":[],"truncated":true,"scanLimit":500}"#.utf8))
        XCTAssertEqual(board.scanLimit, 500)
        XCTAssertTrue(DeployBoardChrome.truncatedNotice(scanLimit: 500).contains("500"))
        XCTAssertEqual(hit.sessionId, "w_1")
        XCTAssertEqual(hit.label, "open")
    }

    func testPR11pSessionPRWorktreeIssueAndCancelFields() throws {
        XCTAssertEqual(SessionTitle.display("ship api", fallback: "w_1"), "ship api")
        let req = try JSONDecoder().decode(ReviewRequest.self, from: Data(#"{"id":"q1","reviewerName":"Kim","requesterId":"admin-1","requesterName":"Admin User","note":"please look"}"#.utf8))
        XCTAssertEqual(req.reviewerLabel, "Kim")
        XCTAssertEqual(req.fromLabel, "Admin User")
        XCTAssertEqual(req.note, "please look")
        let idOnly = try JSONDecoder().decode(ReviewRequest.self, from: Data(#"{"id":"q2","requesterId":"admin-1"}"#.utf8))
        XCTAssertEqual(idOnly.fromLabel, "admin-1")
        let job = try JSONDecoder().decode(MergeJob.self, from: Data(#"{"status":"running","phase":"fixing","fixThreadId":"w_fix"}"#.utf8))
        XCTAssertEqual(job.fixThreadId, "w_fix")
        let busy = try JSONDecoder().decode(WorktreeRow.self, from: Data(#"{"threadId":"w_1","busy":true}"#.utf8))
        XCTAssertFalse(busy.canPrune)
        let idle = try JSONDecoder().decode(WorktreeRow.self, from: Data(#"{"threadId":"w_2","busy":false}"#.utf8))
        XCTAssertTrue(idle.canPrune)
        let issue = try JSONDecoder().decode(IssueRow.self, from: Data(#"{"number":4,"tasklistDone":2,"tasklistTotal":3,"tasklist":[{"text":"one","checked":true},{"text":"two","checked":false},{"text":"three","checked":true}]}"#.utf8))
        XCTAssertEqual(issue.breakdownHeading, "Breakdown 2/3")
        XCTAssertEqual(req.id, "q1")
    }

    func testDeploysLayoutShortSHAAndManifestPath() throws {
        let named = try JSONDecoder().decode(DeployLane.self, from: Data(#"{"project":"demo","sha":"423eb88b519769cceec221d7644177bb0","shortSha":"423eb88","actor":"Admin","age":"1h ago"}"#.utf8))
        XCTAssertEqual(named.displaySHA, "423eb88")
        XCTAssertEqual(named.actor, "Admin")
        XCTAssertEqual(named.age, "1h ago")
        let fullOnly = try JSONDecoder().decode(DeployLane.self, from: Data(#"{"project":"demo","sha":"f98f54d6923c0a0a652b3dd312ae1adc0b54e738"}"#.utf8))
        XCTAssertEqual(fullOnly.displaySHA, "f98f54d")
        let list = try JSONDecoder().decode(DeployList.self, from: Data(#"{"runs":[],"manifestPath":".grokwork/deploy.yaml"}"#.utf8))
        XCTAssertEqual(list.manifestPath, ".grokwork/deploy.yaml")
        XCTAssertEqual(DeployListChrome.recentRunsHeading, "Recent runs")
        XCTAssertEqual(TabBarInset.bottom(focused: true), TabBarInset.listBottom + TabBarInset.focusBanner)
    }

    func testPR11qShipOwnerGoalAndBusyAbandon() throws {
        let named = try JSONDecoder().decode(ShipRow.self, from: Data(#"{"number":9,"ghOwner":"acme","ghRepo":"app","title":"Fix pay","ownerId":"member-1","ownerName":"Ada","goal":"ship api"}"#.utf8))
        XCTAssertEqual(named.displayOwner, "Ada")
        XCTAssertEqual(named.displayTitle, "Fix pay")
        let idOnly = try JSONDecoder().decode(ShipRow.self, from: Data(#"{"number":9,"ghOwner":"acme","ghRepo":"app","ownerId":"member-1","goal":"ship api"}"#.utf8))
        XCTAssertEqual(idOnly.displayOwner, "member-1")
        XCTAssertEqual(idOnly.displayTitle, "ship api")
        let refOnly = try JSONDecoder().decode(ShipRow.self, from: Data(#"{"number":9,"ghOwner":"acme","ghRepo":"app"}"#.utf8))
        XCTAssertEqual(refOnly.displayTitle, "acme/app#9")
        XCTAssertFalse(SessionAbandon.enabled(running: true))
        XCTAssertTrue(SessionAbandon.enabled(running: false))
        XCTAssertTrue(SessionAbandon.enabled(running: nil))
    }

    func testPR11rTerminalClaimReviewCaseFields() throws {
        XCTAssertFalse(SessionClaim.visible(label: "done"))
        XCTAssertFalse(SessionClaim.visible(label: "abandoned"))
        XCTAssertTrue(SessionClaim.visible(label: "open"))
        XCTAssertFalse(SessionAbandon.visible(label: "done"))
        XCTAssertFalse(SessionAbandon.enabled(running: false, label: "abandoned"))
        XCTAssertFalse(SessionAbandon.enabled(running: true, label: "open"))
        XCTAssertTrue(SessionAbandon.enabled(running: false, label: "open"))
        let request = TeamReviewPost.requestBody(reviewerId: "member-1", note: "please look", headSha: "abcdef0")
        XCTAssertEqual(request["note"] as? String, "please look")
        XCTAssertEqual(request["headSha"] as? String, "abcdef0")
        let review = TeamReviewPost.verdictBody(verdict: "commented", text: "looks fine", mirror: true, headSha: "abcdef0")
        XCTAssertEqual(review["verdict"] as? String, "commented")
        XCTAssertEqual(review["mirror"] as? Bool, true)
        XCTAssertEqual(review["headSha"] as? String, "abcdef0")
        let named = try JSONDecoder().decode(CaseDetail.self, from: Data(#"{"sessionId":"w_2","reporterName":"Pat","reporterId":"member-1"}"#.utf8))
        XCTAssertEqual(named.displayReporter, "Pat")
        let idOnly = try JSONDecoder().decode(CaseDetail.self, from: Data(#"{"sessionId":"w_2","reporterId":"member-1"}"#.utf8))
        XCTAssertEqual(idOnly.displayReporter, "member-1")
        let related = try JSONDecoder().decode(RelatedCase.self, from: Data(#"{"caseKey":"PROJ-2","title":"Retry loop","phase":"investigate","inbound":true}"#.utf8))
        XCTAssertEqual(related.displayLine, "PROJ-2 · references this · investigate · Retry loop")
    }

    func testPR11sCloseReviewHeadReviewerUpdateAndOpenPR() throws {
        XCTAssertEqual(CaseClosePost.body(note: "shipped", resolution: "fixed")["resolution"] as? String, "fixed")
        XCTAssertEqual(CaseClosePost.body(note: "", resolution: "nope")["resolution"] as? String, "answered")
        XCTAssertTrue(PRWriteGate.isOpen("OPEN"))
        XCTAssertFalse(PRWriteGate.isOpen("MERGED"))
        XCTAssertFalse(PRWriteGate.isOpen("CLOSED"))
        XCTAssertTrue(PRWriteGate.showDeepReview(canStart: true))
        XCTAssertFalse(PRWriteGate.showDeepReview(canStart: false))
        XCTAssertTrue(PRWriteGate.showOpenAgentAction(canStart: true, state: "OPEN"))
        XCTAssertFalse(PRWriteGate.showOpenAgentAction(canStart: true, state: "MERGED"))
        XCTAssertFalse(PRWriteGate.showOpenAgentAction(canStart: true, state: "CLOSED"))
        XCTAssertFalse(PRWriteGate.showOpenAgentAction(canStart: false, state: "OPEN"))
        XCTAssertEqual(UpdateBranchPost.body(method: "rebase", expectedHead: "abcdef0")["method"] as? String, "rebase")
        XCTAssertEqual(UpdateBranchPost.body(method: "", expectedHead: nil)["method"] as? String, "merge")
        XCTAssertEqual(UpdateBranchPost.body(method: "merge", expectedHead: "abcdef0")["expectedHead"] as? String, "abcdef0")
        let named = try JSONDecoder().decode(TeamReview.self, from: Data(#"{"id":"r1","reviewerName":"Ada","reviewerId":"member-1"}"#.utf8))
        XCTAssertEqual(named.displayReviewer, "Ada")
        let idOnly = try JSONDecoder().decode(TeamReview.self, from: Data(#"{"id":"r1","reviewerId":"member-1"}"#.utf8))
        XCTAssertEqual(idOnly.displayReviewer, "member-1")
        let pr = try JSONDecoder().decode(PRDetail.self, from: Data(#"{"state":"OPEN","headSha":"abcdef0"}"#.utf8))
        XCTAssertEqual(pr.headSha, "abcdef0")
    }

    func testPR11tTeamChangesRequestedAndExpectedHead() {
        XCTAssertEqual(TeamReviewPost.verdictBody(verdict: "changes_requested", text: "needs work", mirror: nil, headSha: "abcdef0")["verdict"] as? String, "changes_requested")
        XCTAssertEqual(UpdateBranchPost.body(method: "rebase", expectedHead: "abcdef0")["expectedHead"] as? String, "abcdef0")
        XCTAssertNil(UpdateBranchPost.body(method: "merge", expectedHead: "  ")["expectedHead"])
    }

    func testPR11iListGetOpenFieldsDecode() throws {
        let sessions = try JSONDecoder().decode(SessionList.self, from: Data(#"{"sessions":[{"sessionId":"w_1"}],"total":1,"unfilteredTotal":4}"#.utf8))
        XCTAssertEqual(sessions.unfilteredTotal, 4)
        let session = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","origin":"web","hasWorktree":false,"worktreeCleaned":true,"labelManual":true,"issues":[{"displayRef":"acme/app#12","keyword":"Fixes"}],"prs":[{"number":4,"state":"MERGED","isDraft":true,"title":"Fix pay"}],"turns":[{"n":1,"artifacts":[{"name":"report.txt","size":5}]}]}"#.utf8))
        XCTAssertEqual(session.origin, "web")
        XCTAssertEqual(session.hasWorktree, false)
        XCTAssertEqual(session.worktreeCleaned, true)
        XCTAssertEqual(session.labelManual, true)
        XCTAssertEqual(session.issues?.first?.displayRef, "acme/app#12")
        XCTAssertEqual(session.prs?.first?.isDraft, true)
        XCTAssertEqual(session.prs?.first?.title, "Fix pay")
        XCTAssertEqual(session.turns?.first?.artifacts?.first?.name, "report.txt")
        let ship = try JSONDecoder().decode(ShipBoard.self, from: Data(#"{"rows":[{"sessionId":"w_1","number":9,"label":"needs_review","labelManual":true}]}"#.utf8))
        XCTAssertEqual(ship.rows.first?.labelManual, true)
        let commits = try JSONDecoder().decode(CommitList.self, from: Data(#"{"commits":[],"openCherryPickJob":{"id":"cp_1","target":"staging"}}"#.utf8))
        XCTAssertEqual(commits.openCherryPickJob?.id, "cp_1")
        XCTAssertEqual(commits.openCherryPickJob?.target, "staging")
        let code = try JSONDecoder().decode(CodeList.self, from: Data(#"{"entries":[{"name":"link","path":"link","kind":"symlink","meta":"symlink"}],"query":"READ","matches":[{"name":"README","path":"README"}],"queryShown":1,"queryTotal":1}"#.utf8))
        XCTAssertEqual(code.entries?.first?.meta, "symlink")
        XCTAssertEqual(code.matches?.first?.path, "README")
        XCTAssertEqual(code.queryTotal, 1)
        let file = try JSONDecoder().decode(CodeRead.self, from: Data(#"{"path":"README","missingObject":true}"#.utf8))
        XCTAssertEqual(file.missingObject, true)
        let overview = try JSONDecoder().decode(ProjectOverview.self, from: Data(#"{"project":"proj","recent":[{"sessionId":"w_1"}],"recentShown":1}"#.utf8))
        XCTAssertEqual(overview.recentShown, 1)
        XCTAssertEqual(CodeQuery.build(owner: "acme", repo: "app", ref: "", commit: "", path: "", q: "READ")["q"], "READ")
    }

    func testPR11jBoundIssueLinksDiffGateAndQueuePosition() throws {
        let gh = try JSONDecoder().decode(BoundIssue.self, from: Data(#"{"displayRef":"acme/app#12","keyword":"Fixes","url":"https://github.com/acme/app/issues/12","owner":"acme","repo":"app","number":12}"#.utf8))
        XCTAssertEqual(BoundIssueOpen.target(project: "proj", issue: gh), .issue(number: 12, owner: "acme", repo: "app"))
        let lin = try JSONDecoder().decode(BoundIssue.self, from: Data(#"{"displayRef":"ENG-9","keyword":"Refs","provider":"linear","identifier":"ENG-9","url":"https://linear.app/acme/issue/ENG-9"}"#.utf8))
        XCTAssertEqual(BoundIssueOpen.target(project: "proj", issue: lin), .linear("ENG-9"))
        let cu = try JSONDecoder().decode(BoundIssue.self, from: Data(#"{"displayRef":"DEV-42","keyword":"Fixes","provider":"clickup","customId":"DEV-42","clickUpId":"9hx"}"#.utf8))
        XCTAssertEqual(BoundIssueOpen.target(project: "proj", issue: cu), .clickup("DEV-42"))
        let native = try JSONDecoder().decode(BoundIssue.self, from: Data(#"{"displayRef":"9hx","provider":"clickup","clickUpId":"9hx"}"#.utf8))
        XCTAssertEqual(BoundIssueOpen.target(project: "proj", issue: native), .clickup("9hx"))
        let urlOnly = try JSONDecoder().decode(BoundIssue.self, from: Data(#"{"displayRef":"https://example.test/t/1","url":"https://example.test/t/1"}"#.utf8))
        XCTAssertEqual(BoundIssueOpen.target(project: "proj", issue: urlOnly), .external("https://example.test/t/1"))
        XCTAssertEqual(gh.label, "acme/app#12 (Fixes)")
        XCTAssertEqual(WorktreeDiff.enabled(hasWorktree: false), false)
        XCTAssertEqual(WorktreeDiff.enabled(hasWorktree: true), true)
        XCTAssertEqual(WorktreeDiff.enabled(hasWorktree: nil), true)
        XCTAssertEqual(QueuePosition.label(2), "#2")
        XCTAssertNil(QueuePosition.label(nil))
        let detail = try JSONDecoder().decode(SessionDetail.self, from: Data(#"{"sessionId":"w_1","hasWorktree":false,"queue":[{"taskId":"t2","position":2}],"issues":[{"displayRef":"ENG-9","provider":"linear","identifier":"ENG-9"}]}"#.utf8))
        XCTAssertEqual(detail.hasWorktree, false)
        XCTAssertEqual(detail.queue?.first?.position, 2)
        XCTAssertEqual(detail.issues?.first?.identifier, "ENG-9")
    }

    func testPR11kFilesStorageSourceNoticesRowsAndOverwrite() throws {
        let drive = try JSONDecoder().decode(FileList.self, from: Data(#"{"files":[{"name":"notes.txt","key":"notes.txt","kindLabel":"TXT","openURL":"https://drive.google.com/file/d/fileNotes/view"},{"name":"Intake","key":"Intake","kindLabel":"Google file","cannotDownload":true,"openURL":"https://docs.google.com/forms/d/fileIntake/edit"}],"configured":true,"storageBackend":"gdrive","storageDriveFolderId":"0ABcdEfghIjKlMnOp","storageIsolation":"proj","storageInherited":true}"#.utf8))
        XCTAssertEqual(drive.sourceLine, "Drive · folder 0ABcdEfghIjKlMnOp · prefix proj · via global default")
        XCTAssertNil(drive.notice)
        XCTAssertEqual(FilesRowMeta.subtitle(file: drive.files[0]), "TXT")
        XCTAssertEqual(DriveFolderOpen.url(drive.files[0].openURL)?.absoluteString, "https://drive.google.com/file/d/fileNotes/view")
        XCTAssertEqual(FilesRowMeta.subtitle(file: drive.files[1]), "Cannot download")
        let gcs = try JSONDecoder().decode(FileList.self, from: Data(#"{"files":[],"configured":true,"storageBackend":"gcs","storageBucket":"company-bucket","storagePrefix":"gw","storageInherited":true}"#.utf8))
        XCTAssertEqual(gcs.sourceLine, "GCS · Bucket company-bucket · prefix gw · via global default")
        let disabled = try JSONDecoder().decode(FileList.self, from: Data(#"{"files":[],"configured":false,"storageDisabled":true,"storageNotConfigured":false}"#.utf8))
        XCTAssertEqual(disabled.notice, "Storage disabled for this project")
        let missing = try JSONDecoder().decode(FileList.self, from: Data(#"{"files":[],"configured":false,"storageDisabled":false,"storageNotConfigured":true}"#.utf8))
        XCTAssertEqual(missing.notice, "No file storage linked")
        let body = FilesUpload.body(key: "notes.txt", content: "YQ==", overwrite: true)
        XCTAssertEqual(body["overwrite"] as? Bool, true)
        XCTAssertEqual(FilesUpload.body(key: "notes.txt", content: "YQ==", overwrite: false)["overwrite"] as? Bool, false)
    }

    func testCommitRevertDecodeAndHideWhenNotAllowed() throws {
        let allowed = try JSONDecoder().decode(CommitRow.self, from: Data(#"{"sha":"abcdef123","revertTargets":[{"branch":"main","pullRequest":true},{"branch":"staging","pullRequest":false}]}"#.utf8))
        XCTAssertEqual(allowed.revertTargets?.count, 2)
        XCTAssertEqual(allowed.revertTargets?.first?.branch, "main")
        XCTAssertEqual(allowed.revertTargets?.first?.pullRequest, true)
        XCTAssertEqual(allowed.revertTargets?.first?.label, "main (opens a pull request)")
        XCTAssertEqual(allowed.revertTargets?.last?.branch, "staging")
        XCTAssertEqual(allowed.revertTargets?.last?.pullRequest, false)
        XCTAssertEqual(allowed.revertTargets?.last?.label, "staging (pushes directly)")
        XCTAssertTrue(CommitRevertGate.show(canRevert: true, targets: allowed.revertTargets))
        XCTAssertEqual(CommitRevertGate.selected("", targets: allowed.revertTargets ?? []), "main")
        XCTAssertEqual(CommitRevertGate.selected("staging", targets: allowed.revertTargets ?? []), "staging")

        let denied = try JSONDecoder().decode(CommitRow.self, from: Data(#"{"sha":"abcdef123","revertTargets":[]}"#.utf8))
        XCTAssertEqual(denied.revertTargets, [])
        XCTAssertFalse(CommitRevertGate.show(canRevert: true, targets: denied.revertTargets))
        XCTAssertFalse(CommitRevertGate.show(canRevert: false, targets: allowed.revertTargets))
        XCTAssertFalse(CommitRevertGate.show(canRevert: true, targets: nil))

        let viewer = Gates(who: WhoAmI(
            actorId: "u1",
            displayName: "Viewer",
            role: "viewer",
            projects: ["app"],
            features: .init(githubWrites: true, merge: true, startSessions: true, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(startSessions: true, githubWrites: true, merge: true, canShip: true)]
        ))
        XCTAssertFalse(viewer.canRevert("app"))
        XCTAssertFalse(CommitRevertGate.show(canRevert: viewer.canRevert("app"), targets: allowed.revertTargets))

        let investigator = Gates(who: WhoAmI(
            actorId: "u4",
            displayName: "Investigator",
            role: "member",
            projects: ["app"],
            features: .init(githubWrites: true, merge: false, startSessions: true, prReviews: true, deploy: true, storage: true),
            capabilities: ["app": .init(investigate: true, startSessions: true, canShip: false)]
        ))
        XCTAssertFalse(investigator.canRevert("app"))
        XCTAssertFalse(CommitRevertGate.show(canRevert: investigator.canRevert("app"), targets: allowed.revertTargets))

        let body = CommitRevertPost.body(target: " staging ", owner: "acme", repo: "app")
        XCTAssertEqual(body["target"] as? String, "staging")
        XCTAssertEqual(body["owner"] as? String, "acme")
        XCTAssertEqual(body["repo"] as? String, "app")
        XCTAssertNil(CommitRevertPost.body(target: "", owner: "", repo: "")["target"])

        let opened = try JSONDecoder().decode(CommitRevertResult.self, from: Data(#"{"ok":true,"status":"pr_opened","target":"main","sha":"abcdef123456","number":9,"url":"/prs/acme/app/9","pullRequest":"https://github.com/acme/app/pull/9"}"#.utf8))
        XCTAssertEqual(opened.status, "pr_opened")
        XCTAssertEqual(opened.number, 9)
        XCTAssertEqual(opened.url, "/prs/acme/app/9")
        XCTAssertEqual(CommitRevertCopy.message(opened), "Opened a pull request that reverts abcdef12 on main.")
        XCTAssertEqual(CommitRevertCopy.pullRequest(opened, owner: "", repo: ""), CommitRevertPR(owner: "acme", repo: "app", number: 9))
        let pushed = try JSONDecoder().decode(CommitRevertResult.self, from: Data(#"{"ok":true,"status":"pushed","target":"staging","from":"11111111aaaa","to":"22222222bbbb"}"#.utf8))
        XCTAssertEqual(CommitRevertCopy.message(pushed), "Reverted on staging (11111111 → 22222222).")
        let noop = try JSONDecoder().decode(CommitRevertResult.self, from: Data(#"{"ok":true,"status":"noop","target":"main"}"#.utf8))
        XCTAssertEqual(CommitRevertCopy.message(noop), "main no longer has this commit's changes. Nothing pushed.")
    }

    func testMarkdownBlocks() {
        let text = """
        # Title

        First line
        second line

        - [x] done
          - nested
        2. two

        ```go
        # not a heading
        - not a list
        ```

        > quoted
        > more

        | A | B |
        |---|:-:|
        | 1 | a \\| b |
        | 2 |

        ---
        """
        XCTAssertEqual(Markdown.blocks(in: text), [
            .heading(1, "Title"),
            .paragraph("First line\nsecond line"),
            .item(depth: 0, marker: "☑", text: "done"),
            .item(depth: 1, marker: "•", text: "nested"),
            .item(depth: 0, marker: "2.", text: "two"),
            .code("# not a heading\n- not a list"),
            .quote("quoted\nmore"),
            .table([["A", "B"], ["1", "a | b"], ["2", ""]]),
            .rule,
        ])
        // A reply still streaming may end inside a fence.
        XCTAssertEqual(Markdown.blocks(in: "```\nhalf"), [.code("half")])
        XCTAssertEqual(Markdown.blocks(in: "#42 is fixed"), [.paragraph("#42 is fixed")])
        XCTAssertEqual(Markdown.blocks(in: "**bold** start"), [.paragraph("**bold** start")])
    }

    func testMarkdownInlineLinks() {
        func links(_ text: String) -> [String] {
            Markdown.inline(text).runs.compactMap { $0.link?.absoluteString }
        }
        XCTAssertEqual(links("see https://github.com/a/b/pull/1 now"), ["https://github.com/a/b/pull/1"])
        XCTAssertEqual(links("[pr](https://example.com/x)"), ["https://example.com/x"])
        XCTAssertEqual(links("[tap](tel:123) [app](grokwork://session/1)"), [])
        XCTAssertEqual(links("`https://example.com`"), [])
        XCTAssertEqual(String(Markdown.inline("**b** `c`").characters), "b c")
    }

    func testGitHubBodyKeepsMarkdownLinksWhole() {
        let text = "see [the docs](https://example.com/a) and https://example.com/b end"
        XCTAssertEqual(GitHubBody.parts(in: text), [.text(text)])
    }

    func testDownloadNamesStayInTheirFolder() throws {
        XCTAssertEqual(DownloadedFile.safeName("../../etc/passwd"), "passwd")
        XCTAssertEqual(DownloadedFile.safeName(".."), "download")
        XCTAssertEqual(DownloadedFile.safeName(""), "download")
        let one = try DownloadedFile.save(Data("1".utf8), name: "a.txt")
        let two = try DownloadedFile.save(Data("2".utf8), name: "a.txt")
        XCTAssertNotEqual(one, two)
        XCTAssertEqual(try Data(contentsOf: one), Data("1".utf8))
    }

    func testDiffLineNumbersFromHeader() throws {
        let json = #"{"header":"@@ -10,3 +20,3 @@ func x","lines":[" a","-b","+c","\\ No newline"," d"]}"#
        let hunk = try JSONDecoder().decode(DiffHunk.self, from: Data(json.utf8))
        XCTAssertEqual(hunk.numbered.map(\.old), [10, 11, nil, nil, 12])
        XCTAssertEqual(hunk.numbered.map(\.new), [20, nil, 21, nil, 22])
    }

    func testDiffViewedMarksDropWhenFileChanges() throws {
        let store = try XCTUnwrap(UserDefaults(suiteName: "gw-test-\(UUID().uuidString)"))
        func file(_ adds: Int) throws -> DiffFile {
            try JSONDecoder().decode(DiffFile.self, from: Data(#"{"path":"Sources/A.swift","adds":\#(adds),"dels":0}"#.utf8))
        }
        let kind = DiffKind.pr("o", "r", 1)
        DiffViewed.save([DiffViewed.mark(try file(1))], for: kind, in: store)
        XCTAssertTrue(DiffViewed.load(kind, from: store).contains(DiffViewed.mark(try file(1))))
        XCTAssertFalse(DiffViewed.load(kind, from: store).contains(DiffViewed.mark(try file(2))))
        XCTAssertTrue(DiffViewed.load(.pr("o", "r", 2), from: store).isEmpty)
        XCTAssertEqual(DiffViewed.filtered([try file(1)], by: "a.SW").count, 1)
        XCTAssertEqual(DiffViewed.filtered([try file(1)], by: "zzz").count, 0)
    }

    func testTargetsModelsLiveAskAndSettingsDecode() throws {
        let commit = try JSONDecoder().decode(CommitRow.self, from: Data(#"{"sha":"abc","revertTargets":[{"branch":"main","pullRequest":true},{"branch":"staging","pullRequest":false}],"cherryPickTargets":["staging"]}"#.utf8))
        XCTAssertEqual(commit.cherryPickTargets, ["staging"])
        let catalog = try JSONDecoder().decode(ModelCatalog.self, from: Data(#"{"groups":[{"agent":"grok","label":"Grok","models":[{"value":"m","label":"M","limits":"L"}]}],"defaults":{"task":{"label":"m","limits":"D"}}}"#.utf8))
        XCTAssertEqual(catalog.defaultLabel(.task), "Default (m)")
        XCTAssertEqual(catalog.defaultLabel(.review), "Default")
        XCTAssertEqual(catalog.limits(for: "m", kind: .task), "L")
        XCTAssertEqual(catalog.limits(for: "", kind: .task), "D")

        let live = try JSONDecoder().decode(LiveRun.self, from: Data(#"{"sessionId":"w_1","running":false,"queueLen":1,"liveText":"hi"}"#.utf8))
        XCTAssertTrue(live.busy)
        let none = try JSONDecoder().decode(LiveRun.self, from: Data(#"{"turns":[],"running":false,"queueLen":0}"#.utf8))
        XCTAssertFalse(none.busy)

        let settings = try JSONDecoder().decode(AccountSettings.self, from: Data(#"{"available":true,"cursorKeySet":true,"cursorKeySavedAt":"2026-12-25T01:02:03Z","wakeOn":false}"#.utf8))
        XCTAssertEqual(settings.status, "A key is set (saved 2026-12-25). It is never shown again.")
        let code = CodeColor.text([[["kw", "package"], ["", " a"]], [], [["com", "// x"]]])
        XCTAssertEqual(String(code.characters), "package a\n\n// x")
    }

    func testStatusChipTextAndTone() {
        XCTAssertEqual(StatusStyle.label("needs_review"), "Needs review")
        XCTAssertEqual(StatusStyle.label("CHANGES_REQUESTED"), "Changes requested")
        XCTAssertEqual(StatusStyle.label("PR 2"), "PR 2")
        XCTAssertEqual(StatusStyle.label("#128 CI failing"), "#128 CI failing")
        XCTAssertEqual(StatusStyle.tone("CHANGES_REQUESTED"), .bad)
        XCTAssertEqual(StatusStyle.tone("unapproved"), .warning)
        XCTAssertEqual(StatusStyle.tone("incomplete"), .neutral)
        XCTAssertEqual(StatusStyle.tone("MERGED"), .merged)
        XCTAssertEqual(StatusStyle.tone("SLA · first response 2h over"), .bad)
        XCTAssertEqual(StatusStyle.tone("SLA · resolution 41h left"), .warning)
        XCTAssertEqual(StatusStyle.tone("SLA · met"), .good)
        XCTAssertEqual(StatusStyle.tone("medium"), .neutral)
    }

    func testDisplayDateKeepsTextThatIsNotATimestamp() throws {
        let now = try XCTUnwrap(DisplayDate.parse("2026-12-25T10:00:00Z"))
        XCTAssertNotNil(DisplayDate.parse("2026-12-25T10:00:00.123456Z"))
        XCTAssertNotNil(DisplayDate.parse("2026-12-25T10:00:00+07:00"))
        XCTAssertEqual(DisplayDate.text("2d ago", now: now), "2d ago")
        XCTAssertNotEqual(DisplayDate.text("2026-12-25T08:00:00Z", now: now), "2026-12-25T08:00:00Z")
    }

    func testSessionLabelPickerKeepsAnUnknownCurrentLabel() {
        XCTAssertEqual(SessionLabels.choices(current: ""), SessionLabels.all)
        XCTAssertEqual(SessionLabels.choices(current: "blocked"), SessionLabels.all)
        XCTAssertEqual(SessionLabels.choices(current: "odd").first, "odd")
    }

    func testProjectHidesScreensThatAreOff() throws {
        func overview(_ json: String) throws -> ProjectOverview {
            try JSONDecoder().decode(ProjectOverview.self, from: Data(json.utf8))
        }
        let off = try overview(#"{"project":"app","linearEnabled":false,"clickUpEnabled":false,"deployEnabled":false,"storageEnabled":false,"errorSources":[]}"#)
        XCTAssertEqual([off.showsLinear, off.showsClickUp, off.showsErrors, off.showsDeploys, off.showsFiles], Array(repeating: false, count: 5))
        let on = try overview(#"{"project":"app","linearEnabled":true,"clickUpEnabled":true,"deployEnabled":true,"storageEnabled":true,"errorSources":[{"src":"sentry","label":"Sentry"}]}"#)
        XCTAssertEqual([on.showsLinear, on.showsClickUp, on.showsErrors, on.showsDeploys, on.showsFiles], Array(repeating: true, count: 5))
        let old = try overview(#"{"project":"app"}"#)
        XCTAssertTrue(old.showsLinear && old.showsClickUp && old.showsErrors && old.showsDeploys && old.showsFiles)
    }

    func testOpeningAScreenAlreadyOpenGoesBackToIt() {
        let pr = Route.pr("acme", "webapp", 128), session = Route.session("1")
        XCTAssertEqual(RoutePath.opening(session, on: []), [session])
        XCTAssertEqual(RoutePath.opening(pr, on: [session]), [session, pr])
        XCTAssertEqual(RoutePath.opening(session, on: [session, pr]), [session])
    }

    @MainActor
    func testLinksOpenInTheTabThePersonIsIn() {
        let router = Router()
        router.tab = .inbox
        router.open(DeepLink.session("1"))
        XCTAssertEqual(router.tab, .inbox)
        XCTAssertEqual(router.paths[.inbox], [.session("1")])
        XCTAssertTrue(router.showsActionBar)
        router.open(DeepLink.unknown)
        XCTAssertEqual(router.paths[.inbox], [.session("1")])
        router.tab = .projects
        router.open(DeepLink.inbox)
        XCTAssertEqual(router.tab, .inbox)
        XCTAssertEqual(router.paths[.inbox], [])
    }

    func testActiveRunOpensItsOwnScreen() throws {
        func route(_ json: String) throws -> Route { try JSONDecoder().decode(ActiveRun.self, from: Data(json.utf8)).route }
        XCTAssertEqual(try route(#"{"sessionId":"1","project":"webapp"}"#), .session("1"))
        XCTAssertEqual(try route(#"{"sessionId":"1","project":"webapp","sessionKind":"project_agent"}"#), .projectAgent("webapp"))
        XCTAssertEqual(try route(#"{"sessionId":"1","project":"webapp","sessionKind":"pr_ask","askPrKey":"acme/webapp#12"}"#), .prAsk("webapp", "acme", "webapp", 12))
        XCTAssertEqual(try route(#"{"sessionId":"1","project":"webapp","sessionKind":"pr_ask"}"#), .session("1"))
    }

    func testWaitingItemWithoutASessionOpensItsPullRequest() throws {
        let item = try JSONDecoder().decode(TodayItem.self, from: Data(#"{"kind":"review","prNumber":7,"prUrl":"https://github.com/acme/webapp/pull/7"}"#.utf8))
        XCTAssertEqual(item.route, .pr("acme", "webapp", 7))
    }

    func testStartSheetPicksAProjectThePersonMayUse() {
        XCTAssertEqual(StartProject.initial(asked: "api", last: "webapp", allowed: ["webapp", "api"]), "api")
        XCTAssertEqual(StartProject.initial(asked: nil, last: "webapp", allowed: ["webapp", "api"]), "webapp")
        XCTAssertEqual(StartProject.initial(asked: nil, last: "gone", allowed: ["webapp", "api"]), "")
        XCTAssertEqual(StartProject.initial(asked: nil, last: "", allowed: ["api"]), "api")
    }

    func testRefreshKeepsWhatIsOnScreen() {
        var state = LoadState<Int>.loaded(1)
        state.begin()
        guard case .loaded(1) = state else { return XCTFail("a refresh dropped the content") }
        state = .failed("offline")
        state.begin()
        guard case .loading = state else { return XCTFail("a retry shows no progress") }
    }

    func testPRReadinessSaysWhatIsMissing() throws {
        func rows(_ json: String) throws -> [PRReadiness.Row] { PRReadiness.rows(try JSONDecoder().decode(PRDetail.self, from: Data(json.utf8))) }
        let blocked = try rows(#"{"checks":"✓ 4 · ✗ 1","reviewDecision":"CHANGES_REQUESTED","mergeable":"CONFLICTING"}"#)
        XCTAssertEqual(blocked.map(\.text), ["4 passed, 1 failed", "Changes requested", "Needs a resolution"])
        XCTAssertTrue(blocked.allSatisfy { $0.tone == .bad })
        let ready = try rows(#"{"checks":"✓ 6","reviewDecision":"APPROVED","mergeable":"MERGEABLE"}"#)
        XCTAssertTrue(ready.allSatisfy { $0.tone == .good })
        XCTAssertEqual(try rows(#"{"checks":"· 2 pending"}"#).first?.tone, .warning)
        XCTAssertEqual(try rows("{}").first?.tone, .neutral)
    }

    func testFactLineShowsEachStateOnce() {
        let line = FactLine.text(states: ["running", "", nil, "Running", "needs_review"], facts: ["webapp", "—", nil, "2m"])
        XCTAssertEqual(String(line.characters), "Running · Needs review · webapp · 2m")
    }

    @MainActor
    func testRequestPathIsEscapedOnce() throws {
        let client = APIClient(baseURL: try XCTUnwrap(URL(string: "https://grok.example.com/base/")), token: "gl_x")
        let request = try client.makeRequest(path: UserAPI.path("sessions", "1", "artifacts", "my report.pdf"), method: "GET", query: [:], body: nil)
        XCTAssertEqual(request.url?.absoluteString, "https://grok.example.com/base/api/user/v1/sessions/1/artifacts/my%20report.pdf")
    }

    func testMemoryAndProjectFilesDecode() throws {
        let notes = try JSONDecoder().decode(NoteList.self, from: Data(#"{"enabled":true,"limit":50,"notes":[{"name":"db","description":"Setup","revision":3,"createdAt":"","createdBy":{"actorId":"1"},"updatedAt":"","updatedBy":{"actorId":"1","sessionId":"9"}}]}"#.utf8))
        XCTAssertEqual(notes.notes.first?.updatedBy?.label, "An agent")
        let past = try JSONDecoder().decode(FolderHistory.self, from: Data(#"{"changes":[{"id":"a","at":"","kind":"person","actorName":"mint","shared":false,"files":[{"path":"spec.md","status":"deleted"}]}]}"#.utf8))
        XCTAssertEqual(past.changes.first?.by, "mint")
        XCTAssertEqual(past.changes.first?.deleted("spec.md"), true)
        XCTAssertEqual(past.changes.first?.deleted("other.md"), false)
        XCTAssertEqual(past.changes.first?.filesTitle, "spec.md")
    }

    func testFolderUploadTrimsSlashesAndNamesTheDestination() throws {
        XCTAssertEqual(FolderUpload.into(""), "")
        XCTAssertEqual(FolderUpload.into("  /design-spec/  "), "design-spec")
        XCTAssertEqual(FolderUpload.into("//a/b//"), "a/b")
        XCTAssertEqual(FolderUpload.path(folder: "", name: "cart.md"), "cart.md")
        XCTAssertEqual(FolderUpload.path(folder: " /spec/ ", name: "cart.md"), "spec/cart.md")
        XCTAssertEqual(FolderUpload.title(for: ["cart.md"]), "Upload cart.md")
        XCTAssertEqual(FolderUpload.title(for: ["a.md", "b.md"]), "Upload 2 files")
        XCTAssertEqual(FolderUpload.replaceMessage(noHistory: false), "Sessions see the new file at once. The old version stays in the history.")
        XCTAssertEqual(FolderUpload.replaceMessage(noHistory: true), "Sessions see the new file at once. The old one is too large for the history, so it is lost.")
        let many = try JSONDecoder().decode(FolderChange.self, from: Data(#"{"id":"a","files":[{"path":"a.md","status":"changed"},{"path":"b.md","status":"added"}]}"#.utf8))
        XCTAssertEqual(many.filesTitle, "2 files")
    }
}
