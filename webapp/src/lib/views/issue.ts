import { label, tone, type Tone } from '#lib/format.ts';

/** The one status of an issue or a ticket: a session that works on it says more than
 * the state it has on GitHub, Linear, or ClickUp. */
export function issueState(i: { state?: string; status?: string; workState?: string }): { text: string; tone: Tone } {
	if (/^fixing$/i.test(i.workState ?? '')) return { text: 'Being fixed', tone: 'active' };
	const text = label(i.workState || i.state || i.status);
	return { text, tone: /^(open|closed|done)$/i.test(text) ? 'neutral' : tone(text) };
}
