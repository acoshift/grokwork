import { shortRef } from '#lib/format.ts';
import type { AuditRow } from '#lib/types.ts';

/** Who did it. Rows without an account are from failed sign-ins, from Grok Work
 * itself, and from servers without sign-in. */
export const who = (r: AuditRow) => (r.actor === 'anonymous' ? 'No account' : r.actorName?.replace(/#0$/, '') || r.actor);

/** What it was done to. The log names a pull request as owner/repo#12. */
export const about = (r: AuditRow) => r.about && shortRef(r.about);

export const outcomeTone = (r: AuditRow) => (r.outcome === 'failed' || r.outcome === 'refused' ? 'bad' : 'neutral');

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

const clock = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' });
export const timeIn = (raw: string) => clock.format(new Date(raw));

const weekday = new Intl.DateTimeFormat('en', { weekday: 'short', month: 'short', day: 'numeric' });
const dated = new Intl.DateTimeFormat('en', { dateStyle: 'medium' });

/** Rows under the day they are from, in the order they come. */
export function byDay(rows: AuditRow[]): { name: string; rows: AuditRow[] }[] {
	const now = new Date();
	const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
	const out: { name: string; rows: AuditRow[] }[] = [];
	for (const r of rows) {
		const at = new Date(r.time);
		// Rounded, because a day with a clock change is not 24 hours long.
		const days = Math.round((start - new Date(at.getFullYear(), at.getMonth(), at.getDate()).getTime()) / 86400e3);
		const name = days <= 0 ? 'Today' : days === 1 ? 'Yesterday' : (days < 300 ? weekday : dated).format(at);
		if (out.at(-1)?.name === name) out.at(-1)!.rows.push(r);
		else out.push({ name, rows: [r] });
	}
	return out;
}
