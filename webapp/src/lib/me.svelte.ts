import { get, setCSRF } from './api';
import type { Caps, WhoAmI } from './types';

/** Who is signed in and what the server will let them do. Hiding a control here
 * is a courtesy; every endpoint checks again. */
class Me {
	who = $state.raw<WhoAmI>();
	error = $state('');

	load = async () => {
		this.error = '';
		try {
			const who = await get<WhoAmI>('/whoami');
			setCSRF(who.csrf);
			this.who = who;
		} catch (err) {
			this.error = (err as Error).message;
		}
	};

	#caps(project: string | undefined): Partial<Caps> {
		return this.who?.capabilities[project ?? ''] ?? {};
	}
	get #features() {
		return this.who?.features;
	}

	get id() {
		return this.who?.actorId ?? '';
	}
	get isAdmin() {
		return this.who?.role === 'admin';
	}
	get isMember() {
		return this.isAdmin || this.who?.role === 'member';
	}

	/** Continue, stop, label, answer: any member, once sessions are on. */
	get canControl() {
		return this.isMember && !!this.#features?.startSessions;
	}
	get canAgent() {
		return this.isMember && !!this.#features?.projectAgent;
	}
	get canTeamReview() {
		return this.isMember && !!this.#features?.prReviews;
	}
	get canMirrorReview() {
		return this.isMember && !!this.#features?.githubWrites;
	}
	/** Any member, as the merge endpoint allows. The project `merge` capability
	 * gates only the project agent's merges, so do not ask for it here. */
	get canMerge() {
		return this.isMember && !!this.#features?.merge;
	}
	get canDeploy() {
		return this.isMember && !!this.#features?.deploy;
	}
	canShip = (p?: string) => !!this.#caps(p).canShip;
	canStart = (p?: string) => this.canControl && !!this.#caps(p).startSessions;
	canStartFix = (p?: string) => this.canStart(p) && this.canShip(p);
	canGitHub = (p?: string) => this.canMirrorReview && !!this.#caps(p).githubWrites;
	canPick = (p?: string) => this.isMember && this.canShip(p);
	canStore = (p?: string) => {
		const c = this.#caps(p);
		return this.isMember && !!this.#features?.storage && !!(c.fileEscalation || c.safeOps || c.canShip);
	};
	canCase = (p?: string) => {
		const c = this.#caps(p);
		return this.canControl && !!(c.investigate || c.fileEscalation || c.startSessions);
	};
	canEscalate = (p?: string) => {
		const c = this.#caps(p);
		return this.canControl && !!(c.fileEscalation || c.investigate || c.canShip);
	};
	canDraft = (p?: string) => {
		const c = this.#caps(p);
		return this.canControl && !!(c.draftCustomerReply || c.fileEscalation || c.githubWrites || c.startSessions);
	};
	/** The server lets an owner, a co-owner, a project admin, or a web admin stop
	 * and abandon a session. */
	controls = (p: string | undefined, ownerId?: string, coOwnerIds?: string[]) =>
		this.canControl &&
		(this.isAdmin || !!this.#caps(p).adminProject || !ownerId || ownerId === this.id || !!coOwnerIds?.includes(this.id));
}

export const me = new Me();
