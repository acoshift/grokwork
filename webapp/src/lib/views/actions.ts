import { label, type Tone } from '#lib/format.ts';
/** Words for a GitHub Actions run, job, or step: what it ended with, or where it is. */
interface Ended {
	status?: string;
	conclusion?: string;
}
export const actionFailed = (conclusion?: string) => /^(failure|timed_out|startup_failure|action_required)$/i.test(conclusion ?? '');
export const actionWord = (r: Ended) => {
	const c = (r.conclusion ?? '').toLowerCase();
	return c === 'success' ? 'Passed' : c === 'failure' ? 'Failed' : c ? label(c) : r.status === 'in_progress' ? 'Running' : label(r.status);
};
export const actionTone = (r: Ended): Tone | undefined => (r.conclusion === 'success' ? 'good' : actionFailed(r.conclusion) ? 'bad' : r.conclusion ? 'neutral' : undefined);
