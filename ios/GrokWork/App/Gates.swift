import Foundation

struct Gates: Equatable, Sendable {
    var role: String
    var features: WhoAmI.Features
    var capabilities: [String: WhoAmI.Caps]
    var actorId: String

    init(who: WhoAmI) {
        role = who.role
        features = who.features
        capabilities = who.capabilities
        actorId = who.actorId
    }

    var isViewer: Bool { role == "viewer" || role == "member" || role == "admin" }
    var isMember: Bool { role == "member" || role == "admin" }
    var isAdmin: Bool { role == "admin" }

    func caps(_ project: String) -> WhoAmI.Caps {
        capabilities[project] ?? WhoAmI.Caps()
    }

    func canStart(_ project: String) -> Bool {
        isMember && features.startSessions && (caps(project).startSessions ?? false)
    }

    func canContinue(_ project: String) -> Bool {
        isMember && features.startSessions
    }

    /// Question answers use the same gate as continue: member + startSessions.
    func canAnswerQuestion(_ project: String) -> Bool {
        canContinue(project)
    }

    func canEditModelRates() -> Bool {
        isAdmin
    }

    func canAdminConfig() -> Bool {
        isAdmin
    }

    func canControl(_ project: String) -> Bool {
        isMember && features.startSessions
    }

    func canShip(_ project: String) -> Bool {
        caps(project).canShip ?? false
    }

    func canStartFixMode(_ project: String) -> Bool {
        canStart(project) && canShip(project)
    }

    func canGenerateDeploy(_ project: String) -> Bool {
        canStart(project) && canShip(project)
    }

    func canGitHubWrite(_ project: String) -> Bool {
        isMember && features.githubWrites && (caps(project).githubWrites ?? false)
    }

    /// Web team-review mirror checkbox: CanGitHubWrite is feature + member.
    func canMirrorTeamReview() -> Bool {
        isMember && features.githubWrites
    }

    func canTeamReview() -> Bool {
        isMember && features.prReviews
    }

    /// Same gate as the web Merge button: member, merge feature, and
    /// `canMergePRs` (GitHub writes or the merge flag).
    func canMerge(_ project: String) -> Bool {
        isMember && features.merge && (caps(project).canMergePRs ?? false)
    }

    func canDeploy() -> Bool {
        isMember && features.deploy
    }

    func canStorageWrite(_ project: String) -> Bool {
        let c = caps(project)
        return isMember && features.storage && ((c.fileEscalation ?? false) || (c.safeOps ?? false) || canShip(project))
    }

    func canWatch() -> Bool { isMember }

    func canProjectAgent() -> Bool {
        isMember && (features.projectAgent ?? false)
    }

    /// A note steers later runs that ship, so changing one needs that right.
    func canEditNotes(_ project: String) -> Bool { isMember && canShip(project) }

    /// Suggested notes use the web's start-and-ship gate.
    func canDecideNotes(_ project: String) -> Bool { canStartFixMode(project) }

    /// Run checks on a session: its owner, or anyone who can start a fix.
    /// Matches the web details rail: `controls || canStartFix`.
    func canRunSessionChecks(_ project: String, controls: Bool) -> Bool {
        canContinue(project) && (controls || canStartFixMode(project))
    }

    func canFetch() -> Bool { isMember }

    func canCherryPick(_ project: String) -> Bool {
        isMember && canShip(project)
    }

    /// Web revert: member role and CanShip. The commit GET still lists
    /// revertTargets, and the rail hides Revert when that list is empty.
    func canRevert(_ project: String) -> Bool {
        isMember && canShip(project)
    }

    func canCaseWrite(_ project: String) -> Bool {
        isMember && features.startSessions
    }

    func canCaseOpen(_ project: String) -> Bool {
        let c = caps(project)
        return canCaseWrite(project) && ((c.investigate ?? false) || (c.fileEscalation ?? false) || (c.startSessions ?? false))
    }

    func canEscalate(_ project: String) -> Bool {
        isMember && features.startSessions && ((caps(project).fileEscalation ?? false) || (caps(project).investigate ?? false) || canShip(project))
    }

    func canDraft(_ project: String) -> Bool {
        let c = caps(project)
        return isMember && features.startSessions && ((c.draftCustomerReply ?? false) || (c.fileEscalation ?? false) || (c.githubWrites ?? false) || (c.startSessions ?? false))
    }
}
