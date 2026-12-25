import { title } from './format';
import { prPath, sessionPath } from './nav';
import type { ActiveRun } from './types';

// A run can be the viewer's own private conversation, which has its own page.
export function runName(r: ActiveRun) {
	if (r.sessionKind === 'project_agent') return 'Your agent chat';
	return title(r.goal, r.sessionId);
}

export function runPath(r: ActiveRun) {
	if (r.sessionKind === 'project_agent') return `/projects/${encodeURIComponent(r.project ?? '')}/agent`;
	const ask = r.sessionKind === 'pr_ask' && /^([^/]+)\/([^#]+)#(\d+)$/.exec(r.askPrKey ?? '');
	return ask ? `${prPath(ask[1], ask[2], +ask[3])}/ask` : sessionPath(r.sessionId);
}

/** Newest first, so a row does not move while its run goes on. */
export const newestRuns = (runs: ActiveRun[]) => runs.toSorted((a, b) => (b.startedAt ?? '').localeCompare(a.startedAt ?? ''));
