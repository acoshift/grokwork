import { fileURL, path } from '#lib/api.ts';
import type { Resource } from '#lib/query.svelte.ts';
import type { ConversationList, GitHubRepoRef, InboxList, NavCounts, PersonPicture, ProjectList } from '#lib/types.ts';

const FROM = 'from';
function load(): Record<string, string> {
	try {
		return JSON.parse(sessionStorage.getItem(FROM) ?? '{}');
	} catch {
		return {};
	}
}

/** What the frame around every page shares with the pages in it. */
class Shell {
	/** Below this width the sidebar would leave no room, so it slides over. */
	narrow = $state(false);
	sidebar = $state(false);
	/** Pages with a bar of their own at the bottom, which takes the tab bar's place. */
	docked = $state(0);
	projects = $state.raw<Resource<ProjectList>>();
	inbox = $state.raw<Resource<InboxList>>();
	messages = $state.raw<Resource<ConversationList>>();
	/** Numbers for the navigation. Only where the navigation shows them. */
	counts = $state.raw<Resource<NavCounts>>();
	repos = $state.raw<Resource<{ repos: GitHubRepoRef[] }>>();
	// Each read makes a new list, and every message on a page depends on this one.
	#repoKey = $derived(JSON.stringify(this.repos?.data?.repos ?? []));
	/** The repositories whose pull requests have a page here. */
	repoList = $derived(JSON.parse(this.#repoKey) as GitHubRepoRef[]);
	people = $state.raw<Resource<{ people: PersonPicture[] }>>();
	#pictures = $derived.by(() => {
		const all = new Map<string, string>();
		for (const p of this.people?.data?.people ?? []) {
			const src = fileURL(path('people', p.id, 'picture'), { v: p.version });
			all.set(p.id, src);
			if (p.githubLogin) all.set('@' + p.githubLogin.toLowerCase(), src);
		}
		return all;
	});
	/** The address of somebody's picture, by account or by GitHub login, if there is one. */
	picture = (id = '', login = '') => this.#pictures.get(id.replace(/^discord:/, '')) ?? this.#pictures.get('@' + login.toLowerCase());
	/** True until it is known who has one. */
	get picturesComing() {
		return !!this.people && !this.people.data && !this.people.error;
	}
	/** The page before this one, for Back: its path, and its whole address with filters.
	 * Empty when the app was opened here. */
	previous = $state('');
	previousURL = $state('');
	/** Where each page was opened from, by path. A page that somebody returns to, from its
	 * changes for example, still leads back there. */
	#from: Record<string, string> = load();

	/** Notes a step to another page. */
	went(from: URL, at: URL) {
		if (from.pathname === at.pathname) return;
		this.#from[at.pathname] = from.pathname + from.search;
		try {
			sessionStorage.setItem(FROM, JSON.stringify(this.#from));
		} catch {
			// Without storage it is forgotten on a reload.
		}
		this.arrived(at);
	}

	/** Sets the page before this one, after a step back or a reload. */
	arrived(at: URL) {
		this.previousURL = this.#from[at.pathname] ?? '';
		this.previous = this.previousURL.split('?')[0];
	}

	/** Where Back leads from the page at path, or nothing when it was opened by its address.
	 * Pages below it, such as its changes, are no way back, and neither is the form that
	 * made it. */
	cameTo = (path: string) => (this.previous.startsWith(path + '/') || /\/(new|start)$/.test(this.previous) ? '' : this.previousURL);

	/** Runs going now in the projects the viewer may see. The server sends all
	 * of them, so this and the Running page agree. */
	get running() {
		return this.projects?.data?.runs?.length ?? 0;
	}

	/** Open pull requests in the active projects. */
	get openPRs() {
		return (this.projects?.data?.projects ?? []).reduce((n, p) => n + (p.inactive ? 0 : (p.openPRs ?? 0)), 0);
	}

	/** Notices without the ones about messages, which have a list of their own. */
	get notices() {
		return this.inbox?.data?.items.filter((i) => i.kind !== 'message.new') ?? [];
	}

	get unreadNotices() {
		return this.notices.filter((i) => i.unread).length;
	}

	get unreadMessages() {
		return this.messages?.data?.unread ?? 0;
	}

	get unread() {
		return this.unreadNotices + this.unreadMessages;
	}
}

export const shell = new Shell();
