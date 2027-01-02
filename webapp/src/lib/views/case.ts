import { label, person, type Tone } from '#lib/format.ts';
import { leadPR, trackedWork } from '#lib/slashes.ts';
import type { CaseDetail, CaseRow, SLAClock } from '#lib/types.ts';

export const RESOLUTIONS = [
	{ value: 'answered', label: 'Answered' },
	{ value: 'fixed', label: 'Fixed' },
	{ value: 'duplicate', label: 'Duplicate' },
	{ value: 'wontfix', label: 'Won’t fix' },
	{ value: 'escalated_external', label: 'Escalated outside' }
];
export const resolution = (v: string | undefined) => RESOLUTIONS.find((r) => r.value === v)?.label ?? label(v);

const hours = (c: { slaBadge?: string }) => /(<?\d+[mhd]) (over|left)$/.exec(c.slaBadge ?? '')?.[1];

/** The one thing to say about a case in a list. */
export function caseStatus(c: CaseRow): { text: string; tone: Tone } {
	if (c.phase === 'closed') return { text: c.resolution ? `Closed, ${resolution(c.resolution).toLowerCase()}` : 'Closed', tone: 'neutral' };
	if (c.slaBreached) return { text: late(c.slaBadge), tone: 'bad' };
	return caseStep(c);
}

/** What happens with a case now. */
export function caseStep(c: CaseRow): { text: string; tone: Tone } {
	if (c.phase === 'closed') return caseStatus(c);
	if (c.phase === 'answered') return { text: 'Waits for the customer', tone: 'neutral' };
	if (c.needsEngineer) return { text: 'Needs an engineer', tone: 'warning' };
	if (c.prChecksFailing) return { text: 'Checks failed', tone: 'bad' };
	const pr = /^(fixing|shipping)$/.test(c.phase ?? '') ? leadPR(c.prs) : undefined;
	const fix = pr && trackedWork(pr);
	if (fix?.tone === 'bad') return { text: fix.text, tone: 'bad' };
	if (fix?.steps[3] === 'ok') return { text: 'Fix can be merged', tone: fix.tone };
	if (fix?.text === 'Merged') return { text: 'Fix is merged', tone: 'good' };
	if (c.phase === 'fixing') return { text: 'Being fixed', tone: 'active' };
	if (c.phase === 'shipping') return { text: 'Fix is shipping', tone: 'active' };
	if (c.phase === 'investigate') return { text: 'Investigating', tone: 'active' };
	return c.running ? { text: 'Agent is on it', tone: 'active' } : { text: 'New', tone: 'neutral' };
}

/** A deadline that has passed, from the server's badge. */
export function late(badge = ''): string {
	const by = hours({ slaBadge: badge });
	if (/first response/.test(badge)) return by ? `Answer is ${by} late` : 'Answer is late';
	return by ? `${by} late` : 'Late';
}

/** What is left until the next deadline of a case in a list. */
export function deadline(c: CaseRow): string {
	if (c.phase === 'closed' || !c.slaBadge) return '';
	if (c.slaBreached) return late(c.slaBadge);
	if (c.slaHeld) return 'Paused';
	const left = hours(c);
	return left ? `${left} left` : 'On time';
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
		const names = open.map((p) => `${p.repo ?? ''} ${p.number}`.trim()).join(', ');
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

const span = (min: number) => (min < 60 ? `${Math.max(0, min)}m` : min < 48 * 60 ? `${Math.floor(min / 60)}h` : `${Math.floor(min / 1440)}d`);

/** One deadline in words. */
export function clock(k: SLAClock): { text: string; as?: Tone } {
	const took = `${span(k.elapsedMinutes)} of ${span(k.targetMinutes)}`;
	const rest = k.dueAt ? Math.trunc((Date.parse(k.dueAt) - Date.now()) / 60_000) : k.targetMinutes - k.elapsedMinutes;
	if (k.stopped) return k.breached ? { text: `Late, ${took}`, as: 'bad' } : { text: `On time, ${took}` };
	if (k.held) return { text: `Paused, ${took} used`, as: k.breached ? 'bad' : undefined };
	return k.breached ? { text: `${span(-rest)} late`, as: 'bad' } : { text: `${span(rest)} left` };
}
