import { ago, label, person, type Tone } from '#lib/format.ts';
import type { DeployLane, DeployRun, DeployStep } from '#lib/types.ts';

/** Nothing more will happen to a deploy, or to one of its steps. */
export const deployEnded = (s?: string) => ['succeeded', 'failed', 'cancelled', 'interrupted', 'blocked'].includes(s ?? '');

/** "Failed at rollout", "Step 2 of 4", "Done". */
export function deployWord(r: DeployRun): string {
	const at = r.steps?.findIndex((s) => s.status === 'failed') ?? -1;
	if (r.status === 'failed' && at >= 0) return `Failed at ${(r.steps![at].name || `step ${at + 1}`).toLowerCase()}`;
	if (r.status === 'running' && r.steps?.length) return `Step ${Math.min((r.currentStep ?? 0) + 1, r.steps.length)} of ${r.steps.length}`;
	return r.status === 'succeeded' ? 'Done' : label(r.status);
}
const BAD = ['failed', 'blocked'];
export const deployTone = (status?: string): Tone | undefined => (status === 'running' ? 'active' : status === 'cancelled' ? 'neutral' : BAD.includes(status ?? '') ? 'bad' : undefined);

export const stepWord = (s: DeployStep, over: boolean) => (s.status === 'succeeded' ? 'Done' : over && !deployEnded(s.status) && s.status !== 'skipped' ? 'Did not run' : !s.status || s.status === 'pending' ? 'Waiting' : label(s.status));
export const stepTone = (s: DeployStep, over: boolean): Tone | undefined => (!deployEnded(s.status) && (over || s.status !== 'running') ? 'neutral' : deployTone(s.status));

/** What one service in one environment is at: what is live, or what became of the newest
 * deploy when that is not the live one. */
export function laneState(l: DeployLane): { text: string; tone: Tone; rest: string } {
	const sha = l.shortSha || l.sha?.slice(0, 7) || '';
	const live = l.hasCurrent ? `${sha} is live` : l.currentUnknown ? '' : 'Nothing is live yet';
	const now = l.latest;
	if (now && !deployEnded(now.status)) return { text: now.step && now.stepCount ? `Step ${now.step} of ${now.stepCount}` : label(now.status), tone: 'active', rest: [person(now.actorName), ago(now.startedAt || now.queuedAt, true)].filter(Boolean).join(', ') };
	if (l.latestStatus && l.latestStatus !== 'succeeded') return { text: l.hasCurrent && l.latestStatus === 'failed' ? 'Last deploy failed' : label(l.latestStatus), tone: deployTone(l.latestStatus) ?? 'warning', rest: live };
	if (l.hasCurrent) return { text: 'Live', tone: 'good', rest: [sha, ago(l.age, true)].filter(Boolean).join(', ') };
	return { text: l.currentUnknown ? 'Not known' : 'Nothing live', tone: 'neutral', rest: '' };
}

export const laneId = (l: DeployLane) => `${l.project}|${l.repo}|${l.service}|${l.env}`;
export const laneRun = (l: DeployLane) => l.latestRunId || l.runId || '';

// The way a change goes: development first, production last, and others by name between.
const ORDER = [/^dev/i, /^test|^qa/i, /^(stag|uat|pre)/i, /^$/, /^(prod|live)/i];
const rank = (e: string) => {
	const i = ORDER.findIndex((r) => r.test(e));
	return i < 0 ? 3 : i;
};
export const envOrder = (envs: (string | undefined)[]) => [...new Set(envs.map((e) => e ?? ''))].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
