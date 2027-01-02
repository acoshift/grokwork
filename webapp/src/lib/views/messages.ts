import { plain, plural } from '#lib/format.ts';
import { post } from '#lib/api.ts';
import type { ConversationRow, PersonMessage } from '#lib/types.ts';

/** What a new conversation is about. At most one of these. */
export interface About {
	sessionId?: string;
	caseKey?: string;
	pr?: string;
	issue?: string;
}

/** Posts a message with an id for this sending. After an error the same message gets the
 * same id again, so a second try after a lost answer does not send twice. */
export function sender() {
	let of = '';
	let key = '';
	return async <T>(at: string, body: Record<string, unknown>): Promise<T> => {
		const what = at + JSON.stringify(body);
		if (what !== of) {
			of = what;
			// randomUUID needs https, which a private network may not have.
			key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
		}
		const r = await post<T>(at, { ...body, idempotencyKey: key });
		of = ''; // from here on the same words are a new message
		return r;
	};
}

/** After how many days to say that nobody has answered. */
export const REMIND = [
	{ value: '', label: 'Off' },
	{ value: '1', label: 'Tomorrow' },
	{ value: '3', label: 'In 3 days' },
	{ value: '7', label: 'In a week' }
];
/** The choice as a part of a request. */
export const remind = (days: string) => (days ? { remindAfterDays: +days } : {});

const DID: Record<string, string> = { accepted: 'accepted the hand-over', declined: 'declined the hand-over', withdrawn: 'took the offer back' };

export const eventText = (m: { name: string; event?: string }) => `${m.name} ${DID[m.event ?? ''] ?? ''}`.trim();

/** The line under a conversation's subject. */
export function preview(c: ConversationRow, me: string): string {
	const { last } = c;
	const who = last.from === me ? 'You' : last.name;
	if (last.event) return eventText({ name: who, event: last.event }) + (last.text ? `: ${plain(last.text)}` : '');
	return `${who}: ${plain(last.text) || plural(last.files, 'file')}`;
}

/** The same line for what a search found. */
export function found(c: ConversationRow, me: string): string {
	const m = c.match;
	return m ? `${m.from === me ? 'You' : m.name}: ${plain(m.text) || m.file}` : preview(c, me);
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
