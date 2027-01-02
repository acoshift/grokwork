export type Tone = 'good' | 'active' | 'warning' | 'bad' | 'merged' | 'neutral';

/** How a pull request or an issue is written everywhere: "webapp#128", and "#128" without
 * a repository. */
export const refName = (repo?: string, n?: number | string) => (n ? `${repo ?? ''}#${n}` : (repo ?? ''));

/** The server's "acme/webapp#128" in that form. Anything else stays as it is. */
export const shortRef = (s: string) => s.replace(/^[\w.-]+\/([\w.-]+#\d+)$/, '$1');

/** Whether a fact begins with the project's name, which often is the repository's. */
export const namesProject = (fact?: string, project?: string) => fact?.split(/[ #]/)[0] === project;

/** The server's status words in reading form: CHANGES_REQUESTED, needs_review. */
export function label(raw: string | undefined): string {
	const words = (raw ?? '').replaceAll('_', ' ').trim();
	if (words.toLowerCase() === 'ci') return 'CI';
	const plain = words === words.toUpperCase() && !/\d/.test(words) ? words.toLowerCase() : words;
	return plain.charAt(0).toUpperCase() + plain.slice(1);
}

// Same words, same order as StatusStyle.tone in the iOS app.
export function tone(raw: string | undefined): Tone {
	const t = (raw ?? '').toLowerCase().replaceAll('_', ' ');
	const has = (...words: string[]) => words.some((w) => t.includes(w));
	if (has('fail', 'breach', 'critical', 'error', 'changes requested', 'blocked', 'missing', '✗')) return 'bad';
	if (t.startsWith('sla')) {
		if (t.endsWith('met')) return 'good';
		if (t.endsWith('over')) return 'bad';
	}
	if (has('merged')) return 'merged';
	if (has('unapproved', 'queue', 'pending', 'high', 'need', 'head moved', 'stale', 'past ttl', 'uncommitted', 'cancelling', 'interrupted', 'held', 'sla')) return 'warning';
	if (has('running', 'live', 'progress', 'fixing', 'shipping', 'investigate', 'busy', 'unread')) return 'active';
	if (has('done', 'success', 'succeeded', 'approved', 'pass', 'open', 'answered', '✓') || t === 'ok') return 'good';
	return 'neutral';
}

const rel = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });
const tiny = new Intl.RelativeTimeFormat('en', { numeric: 'auto', style: 'narrow' });
const short = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric' });
const long = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', year: 'numeric' });
const full = new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeStyle: 'short' });

/** "2 hours ago" for the last week, a date before that. Compact is for rows: "2h". Text that is not a
 * timestamp stays as the server wrote it. */
export function ago(raw: string | undefined, compact = false): string {
	if (!raw) return '';
	const at = new Date(raw);
	if (!/^\d{4}-/.test(raw) || Number.isNaN(at.getTime())) return compact ? raw.replace(/^just now$/, 'now').replace(/ ago$/, '') : raw;
	const s = (at.getTime() - Date.now()) / 1000;
	const a = Math.abs(s);
	if (a < 45) return compact ? 'now' : 'just now';
	if (compact && s < 0 && a < 7 * 86400) return a < 3600 ? `${Math.max(1, Math.round(a / 60))}m` : a < 86400 ? `${Math.round(a / 3600)}h` : `${Math.round(a / 86400)}d`;
	const by = compact ? tiny : rel;
	if (a < 3600) return by.format(Math.round(s / 60), 'minute');
	if (a < 86400) return by.format(Math.round(s / 3600), 'hour');
	if (a < 7 * 86400) return by.format(Math.round(s / 86400), 'day');
	return (at.getFullYear() === new Date().getFullYear() ? short : long).format(at);
}

export function exact(raw: string | undefined): string {
	const at = new Date(raw ?? '');
	return Number.isNaN(at.getTime()) ? (raw ?? '') : full.format(at);
}

/** A goal is sometimes a whole prompt. Shows its first readable line. */
export function title(raw: string | undefined, fallback = ''): string {
	const text = (raw ?? '').trim();
	if (!text) return fallback;
	if (!text.includes('\n') && !text.startsWith('#')) return text;
	const lines: string[] = [];
	for (const line of text.split('\n').map((l) => l.trim())) {
		if (!line || /^#|^(url|state|status):|^https?:/i.test(line)) {
			if (lines.length) break;
			continue;
		}
		lines.push(line);
	}
	const one = (lines.join(' ') || text).replace(/\s+/g, ' ');
	return one.length <= 100 ? one : one.slice(0, 99).replace(/\s+\S*$/, '') + '…';
}

/** Markdown as one line of plain text, for a preview. The text may be cut in the
 * middle of a link. */
export function plain(raw: string | undefined): string {
	return (raw ?? '')
		.replace(/^\s*(```|~~~).*$/gm, '')
		.replace(/!?\[([^\]]*)\]\([^)]*\)?/g, '$1')
		.replace(/^\s*(#{1,6}|>|[-*+]|\d+[.)])\s+/gm, '')
		.replace(/^\s*\|?[\s:|-]+\|[\s:|-]*$/gm, '')
		.replace(/\*\*|__|`/g, '')
		.replace(/\\([\\`*_{}[\]()#+.!|<>~-])/g, '$1')
		.replace(/\s*\|\s*/g, ' ')
		.replace(/\s+/g, ' ')
		.trim();
}

export const plural = (n: number | undefined, one: string, many = one + 's') => `${n ?? 0} ${n === 1 ? one : many}`;

export function tokens(n: number | undefined): string {
	const v = n ?? 0;
	if (v >= 1e6) return `${(v / 1e6).toFixed(1)}M`;
	if (v >= 1e3) return `${Math.round(v / 1e3)}k`;
	return String(v);
}

/** Cost with the server's honesty kept: a dash when no turn had a price, "at
 * least" when only some did. */
export function cost(row: { dollars?: number; priced?: number; unpriced?: number; hasCost?: boolean; partial?: boolean } | undefined): string {
	if (!row) return '';
	const priced = row.hasCost ?? (row.priced ?? 0) > 0;
	if (!priced) return '—';
	const amount = '$' + (row.dollars ?? 0).toFixed(2);
	return row.partial || (row.unpriced ?? 0) > 0 ? 'At least ' + amount : amount;
}

export function bytes(n: number | undefined): string {
	if (n === undefined) return '';
	if (n < 1024) return `${n} B`;
	if (n < 1024 ** 2) return `${Math.round(n / 1024)} KB`;
	return `${(n / 1024 ** 2).toFixed(1)} MB`;
}

export const sha7 = (s: string | undefined) => (s ?? '').slice(0, 7);

/** People arrive as "mint#0" from Discord's old name format. */
export const person = (name: string | undefined, id?: string) => (name || id || '').replace(/#0$/, '');

/** Whether this is a name, and not the ID that stands in for one. */
export const named = (name: string | undefined, id?: string) => !!name?.trim() && name !== id && !/^(\d{5,}|[a-z]+:\S+)$/.test(name);
