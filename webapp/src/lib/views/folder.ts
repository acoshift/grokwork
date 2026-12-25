import type { FolderChange } from '#lib/types.ts';

/** Files over this have no history. The server's projfiles.MaxFileBytes. */
export const NO_HISTORY = 20 * 1024 * 1024;

/** Who made a change of the project files, in a few words. */
export function changedBy(c: FolderChange): string {
	if (c.kind === 'run') return c.shared ? 'A session, or one next to it' : 'A session';
	if (c.kind === 'person') return c.actorName || c.actorId || 'Someone';
	return c.shared ? 'A session that was running, or outside Grok Work' : 'Outside Grok Work';
}
