import type { SpendReportRow } from '#lib/types.ts';

export const usd = (n: number) => '$' + n.toFixed(2);

/** What is known of a cost. Runs without a price make it the least that it can be, and the
 * words say so: a part that is not known must never read as an exact figure. */
export function money(r: Pick<SpendReportRow, 'dollars' | 'priced' | 'unpriced'>): string {
	if (!r.priced) return r.unpriced ? 'Not known' : usd(0);
	return (r.unpriced ? 'At least ' : '') + usd(r.dollars ?? 0);
}
