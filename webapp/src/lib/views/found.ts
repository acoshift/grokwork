import { label, type Tone } from '#lib/format.ts';
import type { SearchHit } from '#lib/types.ts';

const STATUS = new Map<string, { text: string; tone: Tone }>([
	['needs_review', { text: 'Needs review', tone: 'warning' }],
	['blocked', { text: 'Blocked', tone: 'bad' }],
	['in_progress', { text: 'In progress', tone: 'active' }],
	['intake', { text: 'New', tone: 'warning' }],
	['investigate', { text: 'Investigating', tone: 'active' }],
	['fixing', { text: 'Being fixed', tone: 'active' }],
	['shipping', { text: 'Being shipped', tone: 'active' }],
	...['open', 'done', 'abandoned', 'answered', 'closed', 'merged'].map((s) => [s, { text: label(s), tone: 'neutral' }] as const)
]);

/** What a result says under its title. The server sends the details as one line, and the
 * status in it as the word that is stored. */
export function found(h: SearchHit, q: string): { status?: { text: string; tone: Tone }; facts: string[] } {
	let status: { text: string; tone: Tone } | undefined;
	const facts: string[] = [];
	const number = /^#(\d+)$/.exec(h.mono ?? '')?.[1];
	for (const part of (h.detail ?? '').split(' · ').filter(Boolean)) {
		const known = h.kind === 'commit' ? undefined : STATUS.get(part.toLowerCase());
		if (known && !status) status = known;
		else if (number && /^[\w.-]+\/[\w.-]+$/.test(part)) facts.unshift(`${part.split('/')[1]} ${number}`);
		else facts.push(part);
	}
	// A session's id says nothing, unless it is what somebody searched for.
	if (h.mono && !(h.kind === 'session' && !h.mono.toLowerCase().includes(q.toLowerCase())) && !(number && facts.some((f) => f.endsWith(' ' + number)))) facts.unshift(number ?? h.mono);
	return { status, facts };
}
