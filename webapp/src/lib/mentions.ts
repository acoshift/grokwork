// What a message can name: pull requests, issues, cases, sessions, skills, and files of a project. All
// but the files are read once and searched here, so that the list keeps up with typing.
import { get, path, post } from './api';
import type { Tone } from './format';
import type { RefInfo } from './refs.svelte';
import type { IssueList } from './types';

export interface MentionRow {
	kind: string;
	/** What goes into the message. */
	insert: string;
	ref?: string;
	title: string;
	status?: string;
	tone?: Tone;
}

interface Loaded {
	at: number;
	rows: Promise<MentionRow[]>;
	issues?: Promise<MentionRow[]>;
	skills: Promise<MentionRow[]>;
}

const KEEP = 60_000;
const all = new Map<string, Loaded>();

/** The rows of a project, and its open issues, which come from GitHub and so later. */
export function load(project: string): Loaded {
	const old = all.get(project);
	if (old && Date.now() - old.at < KEEP) return old;
	const answer = get<{ rows: MentionRow[]; repos: number }>(path('projects', project, 'mentions'));
	const now: Loaded = {
		at: Date.now(),
		rows: answer.then((a) => a.rows),
		// The list of issues is one repository's, and with several nobody could tell whose.
		issues: answer
			.then((a) => (a.repos === 1 ? get<IssueList>(path('projects', project, 'issues')) : undefined))
			.then((l) => (l?.issues ?? []).map((i) => ({ kind: 'issue', insert: `#${i.number}`, ref: `#${i.number}`, title: i.title ?? '', status: 'Open', tone: 'good' as const })))
			.catch(() => []),
		skills: get<{ rows: MentionRow[] }>(path('projects', project, 'skills')).then((a) => a.rows)
	};
	now.skills.catch(() => all.delete(project));
	now.rows.catch(() => all.delete(project));
	all.set(project, now);
	return now;
}

/** A number that is not in the list, such as an old pull request. */
export async function lookUp(project: string, ref: string): Promise<MentionRow | undefined> {
	const got = await post<{ refs: Record<string, RefInfo> }>('/refs', { project, refs: [ref], wait: true });
	const i = got.refs[ref];
	if (i && !i.missing) return { kind: i.kind, insert: ref, ref, title: i.title ?? '', status: i.status, tone: i.tone };
}

/** Files by their name or path, and without a query the ones that were changed last. */
export const findFiles = (project: string, q: string, session?: string) =>
	get<{ rows: MentionRow[] }>(`${path('projects', project, 'mention-files')}?${new URLSearchParams({ q, ...(session ? { session } : {}) })}`).then((a) => a.rows);

export interface Wanted {
	/** Where the text to replace starts. It ends at the caret. */
	from: number;
	/** What to search for, and for a number the repository before it. */
	q: string;
	repo: string;
	/** What it was typed with: only what has a number fits #, only skills fit /, and only
	 * files fit @. */
	by: '#' | '/' | '@' | '';
}

const HASH = /(?<![\w/&#.-])((?:[\w.-]+\/)?[A-Za-z][\w.-]*)?#([^\s#]*)$/;
// Not in and/or, and not after another part of an address or a folder.
const SLASH = /(?<![^\s(])\/([\w:.-]*)$/;
// Not in an email address.
const AT = /(?<![^\s(])@([^\s@`]*)$/;

/** What somebody is typing. forced is for the keys that ask for the list. */
export function wanted(before: string, forced: boolean): Wanted | undefined {
	const m = HASH.exec(before);
	if (m) return { from: m.index, repo: m[1] ?? '', q: m[2], by: '#' };
	const s = SLASH.exec(before);
	if (s) return { from: s.index, repo: '', q: s[1], by: '/' };
	const f = AT.exec(before);
	if (f) return { from: f.index, repo: '', q: f[1], by: '@' };
	if (!forced) return;
	const word = /[^\s([{"']*$/.exec(before)!;
	return { from: word.index, repo: '', q: word[0], by: '' };
}

const MAX = 30;
const EACH = 5;

export function search(rows: MentionRow[], w: Wanted): MentionRow[] {
	const q = w.q.toLowerCase();
	// The server has ranked them. This drops what an older answer has and no longer fits.
	if (w.by === '@') return rows.filter((r) => r.insert.toLowerCase().includes(q));
	if (w.by === '/') {
		// By name only: what starts with a slash is often an address, and Return in such a
		// sentence must not pick a skill that has the word in its description.
		const at = (r: MentionRow) => ` ${r.insert.slice(1).toLowerCase()}`.replace(/[:._-]/g, ' ').indexOf(` ${q.replace(/[:._-]/g, ' ')}`);
		const all = rows.filter((r) => r.kind === 'skill' && at(r) >= 0);
		return q ? all.sort((a, b) => Math.min(at(a), 1) - Math.min(at(b), 1)) : all;
	}
	const repo = w.repo.toLowerCase();
	const fits = rows.filter((r) => (w.by !== '#' || r.kind === 'pr' || r.kind === 'issue') && (!repo || r.ref?.toLowerCase().split('#')[0].endsWith(repo)));
	if (!q) {
		if (w.by) return fits.slice(0, MAX);
		// A few of each kind, because the first would fill the list.
		const n: Record<string, number> = {};
		return fits.filter((r) => (n[r.kind] = (n[r.kind] ?? 0) + 1) <= EACH);
	}
	const score = (r: MentionRow) => {
		const ref = (r.ref ?? '').toLowerCase();
		const n = ref.slice(ref.indexOf('#') + 1);
		if (n === q || ref === q) return 0;
		if (n.startsWith(q) || ref.startsWith(q)) return 1;
		const title = r.title.toLowerCase();
		const at = title.indexOf(q);
		if (at < 0) return -1;
		return at === 0 || /[^\p{L}\p{N}]/u.test(title[at - 1]) ? 2 : 3;
	};
	return fits
		.map((r) => ({ r, s: score(r) }))
		.filter((x) => x.s >= 0)
		.sort((a, b) => a.s - b.s)
		.slice(0, MAX)
		.map((x) => x.r);
}
