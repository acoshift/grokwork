import type { AuditRow } from '#lib/types.ts';

/** Who did it. Rows without an account are from failed sign-ins, from Grok Work
 * itself, and from servers without sign-in. */
export const who = (r: AuditRow) => (r.actor === 'anonymous' ? 'No account' : r.actorName?.replace(/#0$/, '') || r.actor);

export const outcomeTone = (r: AuditRow) => (r.outcome === 'failed' ? 'bad' : r.outcome === 'refused' ? 'warning' : 'good');

const recent = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
const older = new Intl.DateTimeFormat('en', { dateStyle: 'medium' });

/** The time of day matters in a log. The year only once a date could mean two. */
export function stamp(raw: string): string {
	const at = new Date(raw);
	return (Date.now() - at.getTime() < 300 * 86400e3 ? recent : older).format(at);
}

/** The start of a day in this browser's time zone, as the server wants it. */
export function dayStart(day: string, plus = 0): string | undefined {
	const m = /^(\d{4})-(\d\d)-(\d\d)$/.exec(day);
	if (!m) return;
	const at = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]) + plus);
	return Number.isNaN(at.getTime()) ? undefined : at.toISOString();
}
