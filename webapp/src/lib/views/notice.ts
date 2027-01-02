import { label, tone, type Tone } from '#lib/format.ts';
import type { InboxItem } from '#lib/types.ts';

export interface NoticeText {
	title: string;
	status?: string;
	tone: Tone;
	where?: string;
	/** What else the notice says. */
	text?: string;
}

// In these the body names the work, and the subject says what happened to it.
const NAMED = new Set(['run.done', 'pr.ready', 'pr.deep_review', 'sla.breached']);
const TONES = new Map<string, Tone>([
	['error.watch', 'bad'],
	['sla.breached', 'bad'],
	['pr.merge.failed', 'bad'],
	['ship.blocked', 'bad'],
	['schedule.stopped', 'bad'],
	['secret.found', 'bad'],
	['next_step.stopped', 'warning'],
	['pr.ready', 'good'],
	['review.requested', 'warning'],
	['spend.limit', 'warning'],
	['checks.disk', 'warning'],
	['pr.deep_review', 'neutral'],
	['weekly.summary', 'neutral'],
	['memory.suggested', 'neutral']
]);
const pr = (s: string) => s.replace(/^[\w.-]+\/([\w.-]+)#(\d+)$/, '$1 $2');

/** "What happened: where", in its parts. Older notices have a middot between them. */
function parts(i: InboxItem): string[] {
	const s = i.subject || label(i.kind);
	if (s.includes(' · ')) return s.split(' · ');
	if (i.kind === 'run.done') return s.split(', ');
	const last = s.lastIndexOf(', ');
	// "Deep review: 2 findings, acme/web#9" and "Suggested notes: 2, web"
	if (i.kind === 'pr.deep_review' || /^Suggested notes: \d/.test(s)) return last < 0 ? [s] : [s.slice(0, last), s.slice(last + 2)];
	const at = s.indexOf(': ');
	if (at < 0) return [s];
	const rest = s.slice(at + 2);
	// "SLA: first response 2h over, WEB-14"
	if (i.kind === 'sla.breached' && last > at) return [s.slice(0, at), s.slice(at + 2, last), s.slice(last + 2)];
	return [s.slice(0, at), rest];
}

/** A notice as a row. Its subject is one line, "what happened: where", because Discord and
 * notifications show it alone. A form that is not known stays as it was written. */
export function notice(i: InboxItem): NoticeText {
	const deploy = i.kind === 'deploy.done' && /^Deploy (.+) → (\S+) (\S+)$/.exec(i.subject ?? '');
	if (deploy) return { title: `${deploy[1]} to ${deploy[2]}`, status: `Deploy ${deploy[3]}`, tone: tone(deploy[3]), where: i.project, text: i.body };
	const [first, ...others] = parts(i);
	const rest = others.filter((p) => p !== i.project).map(pr);
	const status = first === 'SLA' && rest.length ? label(rest.shift()) : first === 'Run done' ? 'Run finished' : first;
	let as = TONES.get(i.kind) ?? tone(status);
	if (i.kind === 'run.done') as = /failed/.test(status) ? 'bad' : 'neutral';
	if (i.kind === 'pr.deep_review' && /: failed$/.test(status)) as = 'bad';
	// The repository's name often is the project's.
	const where = (facts: string[]) => [...facts, facts.some((f) => f.split(' ')[0] === i.project) ? '' : i.project].filter(Boolean).join(', ');

	if (NAMED.has(i.kind) && i.body) {
		// "2 findings: Title", or "Needs a review: 1 finding (1 high): Title"
		const m = i.kind === 'pr.ready' && /^((?:[^:·]+: )?(?:no findings|\d+ findings?)(?: \(\d+ high\))?(?:, deep review suggested)?)(?: ·|:) (.+)$/s.exec(i.body);
		return { title: m ? m[2] : i.body, status, tone: as, where: where(rest), text: m ? label(m[1]) : undefined };
	}
	if (!rest.length) return { title: status, tone: as, where: where([]), text: i.body };
	return { title: rest.join(' · '), status, tone: as, where: where([]), text: i.body };
}
