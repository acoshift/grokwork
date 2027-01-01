import type { Tone } from '#lib/format.ts';

/** How closely a person has to read a pull request before they merge it. */
export type Need = 'none' | 'look' | 'review' | 'wait';

interface Words {
	/** For a list. */
	short: string;
	title: string;
	sub: string;
	tone: Tone;
}

const words = new Map<string, Words>([
	['none', { short: 'No review needed', title: 'Can merge without review', sub: 'Small and low risk, and nothing was found. Changed code passed its tests.', tone: 'good' }],
	['look', { short: 'Quick look', title: 'Take a quick look', sub: 'Probably fine, but check this before you merge:', tone: 'warning' }],
	['review', { short: 'Needs a review', title: 'Needs a review', sub: 'Read it before you merge, because:', tone: 'bad' }],
	['wait', { short: 'Waiting for checks', title: 'Waiting for checks', sub: 'Nothing else asks for a review so far.', tone: 'active' }]
]);

export const needWords = (need?: string) => words.get(need ?? '');
