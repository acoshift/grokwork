import { label, plural, type Tone } from '#lib/format.ts';
import type { ChecksRun, ServerCheck } from '#lib/types.ts';

/** Nothing more will happen to a check run, or to one check. */
export const checksEnded = (status?: string) => status !== 'queued' && status !== 'running';

/** What was checked: a pull request, the files of a session, or a commit that was pushed. */
export const checksOf = (r: ChecksRun) => (r.session ? 'From a session' : r.number ? `${r.repo} ${r.number}` : `${r.repo} ${r.branch ?? ''}`.trim());

/** The result of a run in a few words: "api failed", "2 of 5 done", "Passed". */
export function checksResult(r: ChecksRun): string {
	const failed = r.checks.filter((c) => c.status === 'failed');
	if (failed.length) return failed.length === 1 ? `Failed in ${failed[0].name}` : `${plural(failed.length, 'check')} failed`;
	if (r.status === 'running' && r.checks.length) return `${r.checks.filter((c) => checksEnded(c.status)).length} of ${r.checks.length} done`;
	return label(r.status);
}
/** A run that goes on is blue, also when one of its checks has failed already. */
export const checksTone = (r: ChecksRun): Tone | undefined => (r.status === 'running' && !r.checks.some((c) => c.status === 'failed') ? 'active' : undefined);

/** One check that the change did not need is no result. */
export const checkWord = (c: ServerCheck) => (c.status === 'skipped' ? 'Not needed' : label(c.status));
export const checkTone = (c: ServerCheck): Tone | undefined => (c.status === 'skipped' ? 'neutral' : undefined);

/** "3m 20s", or nothing when it has not started. */
export function took(seconds?: number): string {
	if (!seconds) return '';
	const m = Math.floor(seconds / 60);
	return m ? [`${m}m`, seconds % 60 ? `${seconds % 60}s` : ''].join(' ').trim() : `${seconds}s`;
}
