import type { Resource } from '#lib/query.svelte.ts';
import type { InboxList, ProjectList } from '#lib/types.ts';

/** What the frame around every page shares with the pages in it. */
class Shell {
	/** Below this width the sidebar would leave no room, so it slides over. */
	narrow = $state(false);
	sidebar = $state(false);
	projects = $state.raw<Resource<ProjectList>>();
	inbox = $state.raw<Resource<InboxList>>();
	/** Path of the page before this one, for Back. */
	previous = $state('');

	/** Runs going now in the projects the viewer may see. The server sends all
	 * of them, so this and the Running page agree. */
	get running() {
		return this.projects?.data?.runs?.length ?? 0;
	}

	get unread() {
		return this.inbox?.data?.items.filter((i) => i.unread).length ?? 0;
	}
}

export const shell = new Shell();
