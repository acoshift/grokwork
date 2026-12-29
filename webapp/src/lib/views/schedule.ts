import type { Schedule } from '#lib/types.ts';

export const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export const stateOf = (s: Schedule) => (s.stopped ? 'stopped' : s.paused ? 'paused' : s.runs.some((r) => r.running) ? 'running' : 'on');

/** The next start by the reader's clock, which is not always the schedule's. */
export function nextText(s: Schedule): string {
	if (!s.nextAt) return '';
	const at = new Date(s.nextAt);
	if (at.getTime() <= Date.now()) return 'now';
	return at.toLocaleString('en', { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
}
