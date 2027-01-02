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

	/** Without a bot, links to Discord threads and its settings are left out. */
	get discord() {
		return !!this.who?.discordEnabled;
	}

	/** Write to people on a project they are on. */
	get canWrite() {
		return this.isMember && !!this.who?.authEnabled;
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
	/** A role that writes to GitHub or has `merge`, as the merge endpoint allows.
	 * The project `merge` capability gates only the project agent's merges, so do
	 * not ask for it here. */
	canMerge = (p?: string) => this.isMember && !!this.#features?.merge && !!this.#caps(p).canMergePRs;
	get canDeploy() {
		return this.isMember && !!this.#features?.deploy;
	}
	canShip = (p?: string) => !!this.#caps(p).canShip;
	canStart = (p?: string) => this.canControl && !!this.#caps(p).startSessions;
	canStartFix = (p?: string) => this.canStart(p) && this.canShip(p);
	canGitHub = (p?: string) => this.isMember && !!this.#features?.githubWrites && !!this.#caps(p).githubWrites;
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
		return this.canControl && !!(c.fileEscalation || c.githubWrites || c.startSessions);
	};
	canDraft = (p?: string) => {
		const c = this.#caps(p);
		return this.canControl && !!(c.draftCustomerReply || c.fileEscalation || c.githubWrites || c.startSessions);
	};
	/** The server lets an owner, a co-owner, or a web admin stop and abandon a
	 * session. */
	controls = (ownerId?: string, coOwnerIds?: string[]) =>
		this.canControl &&
		(this.isAdmin || !ownerId || ownerId === this.id || !!coOwnerIds?.includes(this.id));
}

export const me = new Me();
