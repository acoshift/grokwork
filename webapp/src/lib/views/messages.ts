import { plain } from '#lib/format.ts';
import type { ConversationRow, PersonMessage } from '#lib/types.ts';

/** What a new conversation is about. At most one of these. */
export interface About {
	sessionId?: string;
	caseKey?: string;
	pr?: string;
	issue?: string;
}

/** An id for one sending. The same text gets it again, so a second try after a lost
 * answer does not send twice. */
export function sendKey() {
	let of = '';
	let key = '';
	return (what: string) => {
		if (what !== of || !key) {
			of = what;
			// randomUUID needs https, which a private network may not have.
			key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
		}
		return key;
	};
}

const DID: Record<string, string> = { accepted: 'accepted the hand-over', declined: 'declined the hand-over', withdrawn: 'took the offer back' };

export const eventText = (m: { name: string; event?: string }) => `${m.name} ${DID[m.event ?? ''] ?? ''}`.trim();

/** The line under a conversation's subject. */
export function preview(c: ConversationRow, me: string): string {
	const { last } = c;
	const who = last.from === me ? 'You' : last.name;
	if (last.event) return eventText({ name: who, event: last.event }) + (last.text ? `: ${plain(last.text)}` : '');
	return `${who}: ${plain(last.text)}`;
}

/** The others in a conversation. */
export const others = (c: ConversationRow, me: string) =>
	c.people
		.filter((p) => p.id !== me)
		.map((p) => p.name)
		.join(', ');

/** Whose picture a conversation has: the other person who wrote last, or the first one. */
export const face = (c: ConversationRow, me: string) => c.people.find((p) => p.id !== me && p.id === c.last.from) ?? c.people.find((p) => p.id !== me);

export const byline = (m: PersonMessage) => (m.via ? `written by ${m.mine ? 'your' : 'their'} ${m.via}` : '');
