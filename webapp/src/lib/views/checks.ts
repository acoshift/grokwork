import { label, plural, refName, type Tone } from '#lib/format.ts';
import type { ChecksRun, PRCheckRun, ServerCheck } from '#lib/types.ts';

/** Nothing more will happen to a check run, or to one check. */
export const checksEnded = (status?: string) => status !== 'queued' && status !== 'running';

/** What was checked: a pull request, the files of a session, or a commit that was pushed. */
export const checksOf = (r: ChecksRun) => (r.session ? 'From a session' : r.number ? refName(r.repo, r.number) : `${r.repo} ${r.branch ?? ''}`.trim());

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
export const serverCheckWord = (c: ServerCheck) => (c.status === 'skipped' ? 'Not needed' : label(c.status));
export const serverCheckTone = (c: ServerCheck): Tone | undefined => (c.status === 'skipped' ? 'neutral' : undefined);

/** "3m 20s", or nothing when it has not started. */
export function took(seconds?: number): string {
	if (!seconds) return '';
	const m = Math.floor(seconds / 60);
	return m ? [`${m}m`, seconds % 60 ? `${seconds % 60}s` : ''].join(' ').trim() : `${seconds}s`;
}

const WORDS = new Map<string, { text: string; as: Tone }>([
	['pass', { text: 'Passed', as: 'good' }],
	['fail', { text: 'Failed', as: 'bad' }],
	['pending', { text: 'Running', as: 'active' }],
	['skipping', { text: 'Skipped', as: 'neutral' }],
	['cancel', { text: 'Stopped', as: 'neutral' }]
]);
/** How a check on GitHub went. One that has not begun only waits. */
export function checkWord(c: PRCheckRun): { text: string; as: Tone } {
	if (c.result === 'pending' && !c.startedAt) return { text: 'Waiting', as: 'neutral' };
	return WORDS.get(c.result) ?? { text: label(c.state), as: 'neutral' };
}

/** How long a check on GitHub took, once it has ended. */
export function checkTook(c: PRCheckRun): string {
	const s = Math.round((Date.parse(c.finishedAt ?? '') - Date.parse(c.startedAt ?? '')) / 1000);
	return s > 0 ? took(s) : '';
}

/** The page of a check. Whoever sent the status chose its address. */
export const checkLog = (c: PRCheckRun) => (c.url?.startsWith('https://') ? c.url : undefined);
