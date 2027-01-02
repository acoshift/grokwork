import type { Tone } from '#lib/format.ts';
import type { Conf } from './schema';

export const AGENTS = ['Claude', 'Grok', 'Gemini'];
export const EFFORTS = [
	['low', 'Low', 'low'],
	['medium', 'Med', 'medium'],
	['high', 'High', 'high'],
	['xhigh', 'Extra', 'extra high'],
	['max', 'Max', 'max']
] as const;

export interface Model {
	value: string;
	label: string;
	agent: string;
	priced?: boolean;
}
export type Groups = { group: string; options: { value: string; label: string }[] }[];

export function split(name: string) {
	const m = /^(.+)-(low|medium|high|xhigh|max)$/.exec(name);
	return m ? { base: m[1], effort: m[2] } : { base: name, effort: '' };
}

/** The model name without its maker and effort, for people. A name that an admin typed in another form stays as it is. */
export function baseName(base: string): string {
	const claude = /^(grok-)?claude-([a-z]+)((?:-\d+)*)$/.exec(base);
	if (claude) return `${cap(claude[2])}${claude[3] ? ' ' + claude[3].slice(1).replaceAll('-', '.') : ''}${claude[1] ? ' on Grok' : ''}`;
	if (base === 'grok-4.7-build-fast') return 'Grok 4.7 Fast';
	if (/^(grok|gemini)(-[a-z0-9.]+)+$/.test(base)) return cap(base.replaceAll('-', ' '));
	return base;
}
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export function modelName(name: string): string {
	const { base, effort } = split(name);
	const nice = baseName(base);
	return nice === base ? name : [nice, EFFORTS.find(([e]) => e === effort)?.[2]].filter(Boolean).join(' ');
}

export const strings = (v: unknown) => (v as string[] | null | undefined) ?? [];
export const modelsOf = (c: Conf) => (c.modelOptions as Model[] | undefined) ?? [];
export const offModels = (c: Conf) => strings(c.disabledModels);

/** Why a stored model is not used, or nothing. */
export const notUsed = (c: Conf, name: string) => (!name || name === 'auto' ? '' : offModels(c).includes(name) ? 'turned off, so not used' : modelsOf(c).some((m) => m.value === name) ? '' : 'not in the list');

interface Auto {
	standard?: string[];
	light?: string[];
	hard?: string[];
	classifierModel?: string;
	maxUsedPercent?: number;
}
export const autoOf = (c: Conf) => (c.autoModel as Auto | undefined) ?? {};

/** The settings that hold a model, as the page calls them. The ones for Auto count while
 * it is off too, as on the server. */
export function usesOf(c: Conf, is: (name: string) => boolean): string[] {
	const a = autoOf(c);
	const places: [string, unknown[]][] = [
		['Tasks', [c.model, ...strings(a.standard), ...strings(a.light), ...strings(a.hard), a.classifierModel]],
		['Quick reviews', [c.quickReviewModel, ...strings(c.quickReviewBackupModels)]],
		['Deep reviews', [c.reviewModel, ...strings(c.reviewBackupModels)]],
		['Questions on a pull request', [c.askModel, ...strings(c.askBackupModels)]],
		['Project agent', [c.projectAgentModel]],
		['Session titles', [c.summarizeModel, ...strings(c.summarizeBackupModels)]]
	];
	return places.filter(([, names]) => names.some((n) => typeof n === 'string' && n && is(n))).map(([label]) => label);
}

export interface Quota {
	account: string;
	agent: string;
	projects: string[];
	windows: { name: string; usedPercent: number; resetsAt?: string }[];
	observedAt?: string;
	blocked: boolean;
	blockedUntil?: string;
	signedOut?: boolean;
	down?: boolean;
}
export const quotasOf = (c: Conf) => (c.quotas as Quota[] | null | undefined) ?? [];

const clock = new Intl.DateTimeFormat('en-GB', { hour: 'numeric', minute: '2-digit' });
const weekday = new Intl.DateTimeFormat('en', { weekday: 'long' });
const date = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric' });
/** "tomorrow, 11:54" */
export function when(raw: string): string {
	const at = new Date(raw);
	if (Number.isNaN(at.getTime())) return raw;
	const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
	const days = Math.round((midnight(at) - midnight(new Date())) / 86_400_000);
	return `${days === 0 ? 'today' : days === 1 ? 'tomorrow' : days > 1 && days < 7 ? weekday.format(at) : date.format(at)}, ${clock.format(at)}`;
}

/** Whether an account has room, in words. */
export function room(q: Quota, limit?: number): { text: string; tone: Tone } {
	if (q.signedOut) return { text: 'Not signed in', tone: 'bad' };
	if (q.blocked) return { text: 'Full', tone: 'bad' };
	if (q.down) return { text: 'Not reachable', tone: 'bad' };
	if (!q.windows.length) return { text: 'Not known yet', tone: 'neutral' };
	if (limit && q.windows.some((w) => w.usedPercent >= limit)) return { text: 'Auto passes over it', tone: 'warning' };
	return { text: 'Has room', tone: 'neutral' };
}

/** The plan that pays for a model, in a sentence for its row. */
export function planOf(c: Conf, name: string, limit?: number): { text: string; tone: Tone } {
	const why = notUsed(c, name);
	if (why) return { text: cap(why), tone: 'warning' };
	const agent = modelsOf(c).find((m) => m.value === name)?.agent ?? '';
	const q = quotasOf(c).find((x) => x.agent === agent && !x.projects.length);
	if (!q) return { text: agent, tone: 'neutral' };
	const r = room(q, limit);
	const text =
		r.text === 'Full' ? `${agent} is full${q.blockedUntil ? ` until ${when(q.blockedUntil)}` : ''}`
		: r.text === 'Has room' ? `${agent} has room`
		: r.text === 'Not known yet' ? `${agent}, use not known yet`
		: r.tone === 'warning' ? `${agent} is over the mark`
		: `${agent} is ${r.text.toLowerCase()}`;
	return { text, tone: r.tone };
}
