import { ago, label, type Tone } from '#lib/format.ts';
import type { DeployWorkflow } from '#lib/types.ts';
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

export const deployName = (d: DeployWorkflow) => `${d.workflow} to ${d.env}`;
/** What GitHub said about a workflow that deploys. on is whether the error watch runs. */
export function deployState(d: DeployWorkflow, on: boolean): { status?: string; tone?: Tone; text: string } {
	if (!on) return { text: 'Read once the error watch is on' };
	if (d.error) return { status: 'Cannot be read', tone: 'bad', text: d.error };
	if (!d.checkedAt) return { text: 'Not read yet' };
	if (!d.lastRunAt) return { status: 'No run matches', tone: 'warning', text: `no good run on ${d.branches?.join(' or ') || 'the main branch'}${d.title ? ` with “${d.title}” in its title` : ''} among the last 50` };
	return { text: `Last good run ${ago(d.lastRunAt)}` };
}
/** Nothing that this workflow deploys is seen. */
export const deployMissed = (d: DeployWorkflow) => !!d.error || (!!d.checkedAt && !d.lastRunAt);
