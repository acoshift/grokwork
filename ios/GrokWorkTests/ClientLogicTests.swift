import XCTest
@testable import GrokWork

final class ClientLogicTests: XCTestCase {
    func testUploadLimitsMatchUserAPI() {
        XCTAssertEqual(UserAPILimit.requestBytes, 1 << 20)
        XCTAssertEqual(UserAPILimit.decodedUploadBytes, 50 << 20)
    }

    func testUserAPIPrefixMatchesBackend() {
        XCTAssertEqual(UserAPI.prefix, "/api/user/v1")
        XCTAssertEqual(UserAPI.path("devices", "phone-1"), "/api/user/v1/devices/phone-1")
        XCTAssertEqual(UserAPI.path("projects", "app", "code", "file"), "/api/user/v1/projects/app/code/file")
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
    }

    func testAutoFocusOnlyWhenExactlyOneOwnedOrWatchedRun() {
        let mine = SessionRow(sessionId: "a", project: "app", goal: nil, label: nil, mode: nil, ownerId: "me", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: nil, watching: nil, caseKey: nil)
        let watched = SessionRow(sessionId: "b", project: "app", goal: nil, label: nil, mode: nil, ownerId: "other", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: ["me"], watching: nil, caseKey: nil)
        let visible = SessionRow(sessionId: "c", project: "app", goal: nil, label: nil, mode: nil, ownerId: "other", ownerName: nil, running: true, updatedAt: nil, url: nil, watcherIds: [], watching: false, caseKey: nil)
        XCTAssertEqual(AutoFocus.candidate(sessions: [mine, visible], actorId: "me", currentlyFocused: nil), "a")
        XCTAssertNil(AutoFocus.candidate(sessions: [mine, watched], actorId: "me", currentlyFocused: nil))
        XCTAssertNil(AutoFocus.candidate(sessions: [visible], actorId: "me", currentlyFocused: nil))
        XCTAssertNil(AutoFocus.candidate(sessions: [mine], actorId: "me", currentlyFocused: "a"))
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
    }
}
