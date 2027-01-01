import { ago, label, person, type Tone } from '#lib/format.ts';
import type { CaseDetail, SLAClock } from '#lib/types.ts';

export const RESOLUTIONS = [
	{ value: 'answered', label: 'Answered' },
	{ value: 'fixed', label: 'Fixed' },
	{ value: 'duplicate', label: 'Duplicate' },
	{ value: 'wontfix', label: 'Won’t fix' },
	{ value: 'escalated_external', label: 'Escalated outside' }
];
export const resolution = (v: string | undefined) => RESOLUTIONS.find((r) => r.value === v)?.label ?? label(v);

/** The way an open case goes. Before someone decides, it can end in an answer or in a fix. */
export function steps(phase = ''): { names: string[]; now: number } {
	const middle = phase === 'fixing' || phase === 'shipping' ? ['Fixing', 'Shipping'] : phase === 'answered' ? ['Answered'] : ['Answer or fix'];
	const names = ['Intake', 'Investigate', ...middle, 'Closed'];
	return { names, now: Math.max(0, names.indexOf(label(phase))) };
}

/** What has to happen next on an open case, in one line. */
export function next(c: CaseDetail): string {
	if (c.running) return 'The agent is working on this now.';
	if (c.openQuestions?.some((q) => (q.status || 'open') === 'open')) return 'The agent needs a decision before it can go on.';
	if (c.phase === 'answered') return 'Waiting for the customer. Close the case when it is solved.';
	if (c.events?.[0]?.kind === 'run' && c.events[0].status === 'error') return 'The last run failed. Open the session to try again.';
	if (c.phase === 'fixing' || c.phase === 'shipping') return fixing(c);
	if (c.lastReply || c.dossier?.summary) return 'The agent looked into this. Answer the customer, or escalate to engineering.';
	if (c.events?.some((e) => e.kind === 'run')) return 'The agent has not answered yet. Open the session to ask again.';
	return 'Nobody has looked into this yet. Open the session and ask the agent to investigate.';
}

function fixing(c: CaseDetail): string {
	const done = 'When it is live, tell the customer and close the case.';
	const open = (c.prs ?? []).filter((p) => p.state?.toUpperCase() === 'OPEN');
	if (open.length) {
		const names = open.map((p) => `#${p.number}`).join(', ');
		if (open.some((p) => p.failing)) return `The fix is in ${names}, and a check fails.`;
		return `The fix is in ${names}. ${open.some((p) => p.isDraft) ? 'It is still a draft.' : 'It waits for a review and a merge.'}`;
	}
	if (c.shipBlocked) return 'The fix was not pushed. Open the session to see why.';
	if (c.prs?.some((p) => p.state?.toUpperCase() === 'MERGED')) return `The fix is merged. ${done}`;
	const last = c.events?.find((e) => ['shipped', 'escalated', 'reopened'].includes(e.kind));
	if (last?.kind === 'shipped') return `The fix is on the main branch. ${done}`;
	if (c.prs?.length) return 'The pull request was closed without a merge. The case still needs a fix.';
	if (c.needsEngineer) return 'Waiting for an engineer to take this case.';
	return `${person(c.engineerName) || 'Engineering'} has this case. There is no fix yet.`;
}

const span = (min: number) => (min < 60 ? `${min} min` : min < 48 * 60 ? `${Math.floor(min / 60)} h` : `${Math.floor(min / 1440)} days`);

/** One SLA clock in words. */
export function clock(k: SLAClock): { text: string; as?: Tone } {
	const took = `${span(k.elapsedMinutes)} of ${span(k.targetMinutes)}`;
	if (k.stopped) return k.breached ? { text: `Late, ${took}`, as: 'bad' } : { text: `On time, ${took}`, as: 'good' };
	if (k.held) return { text: `On hold, ${took} used`, as: k.breached ? 'bad' : 'warning' };
	return k.breached ? { text: `Was due ${ago(k.dueAt)}`, as: 'bad' } : { text: `Due ${ago(k.dueAt)}` };
}
