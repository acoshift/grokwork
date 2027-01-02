import type { Tone } from '#lib/format.ts';
import type { Schedule, ScheduleRun } from '#lib/types.ts';
import { usd } from './spend.ts';

export const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export const stateOf = (s: Schedule) => (s.stopped ? 'stopped' : s.paused ? 'paused' : s.runs.some((r) => r.running) ? 'running' : 'on');

/** The next start by the reader's clock, which is not always the schedule's. */
export function nextText(s: Schedule): string {
	if (!s.nextAt) return '';
	const at = new Date(s.nextAt);
	if (at.getTime() <= Date.now()) return 'now';
	return at.toLocaleString('en', { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
}

const STATES: Record<ReturnType<typeof stateOf>, { text: string; tone: Tone }> = {
	stopped: { text: 'Stopped', tone: 'bad' },
	paused: { text: 'Paused', tone: 'warning' },
	running: { text: 'Running', tone: 'active' },
	on: { text: 'On', tone: 'neutral' }
};
export const statusOf = (s: Schedule) => STATES[stateOf(s)];

/** What it cost this month. The cost of a run without a price is not in it. */
export const spentText = (s: Schedule) => (s.spentUsd === undefined || (!s.spentUsd && s.unpriced?.length) ? 'Not known' : (s.unpriced?.length ? 'At least ' : '') + usd(s.spentUsd));
/** What one run cost, or nothing when nobody knows of a cost. */
export const runCost = (r: ScheduleRun) => (r.costUsd ? (r.unpriced?.length ? 'At least ' : '') + usd(r.costUsd) : r.unpriced?.length ? 'Cost not known' : r.costUsd === undefined ? undefined : usd(0));
