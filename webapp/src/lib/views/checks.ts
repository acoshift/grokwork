import type { ChecksRun } from '#lib/types.ts';

/** Nothing more will happen to a check run, or to one check. */
export const checksEnded = (status?: string) => status !== 'queued' && status !== 'running';

/** What was checked: a pull request, the files of a session, or a commit that was pushed. */
export const checksOf = (r: ChecksRun) => (r.session ? 'Session' : r.number ? `${r.repo}#${r.number}` : `${r.repo} ${r.branch ?? ''}`.trim());

/** "3m 20s", or nothing when it has not started. */
export function took(seconds?: number): string {
	if (!seconds) return '';
	const m = Math.floor(seconds / 60);
	return m ? `${m}m ${seconds % 60}s` : `${seconds}s`;
}
