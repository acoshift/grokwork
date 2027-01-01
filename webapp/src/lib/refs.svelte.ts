// What links in Markdown point to now: whether a pull request is merged, a session
// runs, a check failed. The server answers (internal/web/refs.go) in its own short
// form of an address, which refOf makes.
import { SvelteMap } from 'svelte/reactivity';
import { post } from './api';
import { onChange } from './live';
import type { Tone } from './format';

export interface RefInfo {
	/** The same for every way to write one thing. */
	key: string;
	kind: string;
	status?: string;
	tone?: Tone;
	title?: string;
	href?: string;
	/** The repository has no such number. */
	missing?: boolean;
}

// By project and reference, because a number belongs to a project.
const known = new SvelteMap<string, RefInfo | null>();
const shown = new Map<string, number>();
const id = (project: string, ref: string) => project + ' ' + ref;
const KEEP = 2000;
const AT_ONCE = 100;

let queue = new Set<string>();
let timer: ReturnType<typeof setTimeout> | undefined;
let due = Infinity;

function ask(ids: Iterable<string>, wait = 30) {
	for (const k of ids) queue.add(k);
	// A page that opens does not wait for the slower reading after a change.
	if (!queue.size || Date.now() + wait >= due) return;
	clearTimeout(timer);
	due = Date.now() + wait;
	timer = setTimeout(flush, wait);
}

function flush() {
	due = Infinity;
	const byProject = Map.groupBy(queue, (k) => k.slice(0, k.indexOf(' ')));
	queue = new Set();
	for (const [project, ids] of byProject) {
		for (let i = 0; i < ids.length; i += AT_ONCE) void read(project, ids.slice(i, i + AT_ONCE).map((k) => k.slice(project.length + 1)));
	}
}

async function read(project: string, refs: string[], wait = false) {
	let got: { refs: Record<string, RefInfo>; pending: string[] };
	try {
		got = await post('/refs', { project, refs, wait });
	} catch {
		return; // The links work without it, and the next change asks again.
	}
	const later = new Set(got.pending);
	for (const ref of refs) {
		if (got.refs[ref]) keep(id(project, ref), got.refs[ref]);
		// What GitHub has still to say, or does not say now, stays what it was.
		else if (!later.has(ref) && !wait) keep(id(project, ref), null);
	}
	if (later.size) await read(project, got.pending, true);
}

function keep(k: string, info: RefInfo | null) {
	if (JSON.stringify(known.get(k)) === JSON.stringify(info)) return;
	if (known.size >= KEEP) for (const old of known.keys()) if (!shown.has(old)) known.delete(old);
	known.set(k, info);
}

export const refInfo = (project: string, ref: string) => known.get(id(project, ref)) ?? undefined;

/** Keeps the status of refs current for as long as they are on the page. */
export function watchRefs(project: string, refs: string[]): () => void {
	const ids = refs.map((r) => id(project, r));
	for (const k of ids) shown.set(k, (shown.get(k) ?? 0) + 1);
	// Going back shows the last answer at once, and asks again behind it.
	ask(ids);
	return () => {
		for (const k of ids) {
			const n = shown.get(k)! - 1;
			if (n) shown.set(k, n);
			else shown.delete(k);
		}
	};
}

// Changes come in bursts, and each one may be about something else.
const again = () => {
	if (document.visibilityState === 'visible') ask(shown.keys(), 1000);
};
onChange(['ship', 'cases', 'history', 'deploy', 'checks'], again);
// A session that starts sends only a dashboard change, which comes every two seconds
// while anything runs. What changes on GitHub sends nothing.
setInterval(again, 60_000);
document.addEventListener('visibilitychange', again);

/** Has GitHub asked about open pull requests, for lists of them. What it says about one
 * that ended goes to the server's own record, which refreshes the list. */
export const watchPRs = (rows: () => { ghOwner?: string; ghRepo?: string; number?: number; state?: string }[] | undefined) => {
	// As text, because every read makes new rows.
	const key = $derived(
		(rows() ?? [])
			.filter((r) => r.ghOwner && r.ghRepo && r.number && !['MERGED', 'CLOSED'].includes(r.state ?? ''))
			.map((r) => number(r.ghOwner!, r.ghRepo!, String(r.number)))
			.join(' ')
	);
	$effect(() => (key ? watchRefs('', key.split(' ')) : undefined));
};

const number = (owner: string, repo: string, n: string) => `${owner}/${repo}#${n}`;

/** The server's name for what an address shows, or nothing for a page without a
 * status. href is as fromServer returns it. */
export function refOf(href: string, project = ''): string {
	const gh = /^https:\/\/github\.com\/([\w.-]+)\/([\w.-]+)\/(pull|issues|actions\/runs)\/(\d+)\/?(#.*)?$/i.exec(href);
	if (gh) return gh[3].toLowerCase().startsWith('actions') ? `actions:${gh[1]}/${gh[2]}/${gh[4]}` : number(gh[1], gh[2], gh[4]);
	if (!href.startsWith('/')) return '';
	const url = new URL(href, 'https://x');
	let at: string[];
	try {
		at = url.pathname.split('/').filter(Boolean).map(decodeURIComponent);
	} catch {
		return '';
	}
	if (at[0] === 'prs' && at.length === 4) return number(at[1], at[2], at[3]);
	if (at[0] === 'c' && at.length === 2) return 'case:' + at[1];
	let of = project;
	if (at[0] === 'projects') {
		of = at[1];
		at = at.slice(2);
	}
	if (at.length !== 2 || at[1] === 'new') return '';
	const [page, what] = at;
	if (page === 'sessions') return 'session:' + what;
	if (page === 'cases') return 'case:' + what;
	if (page === 'deploys' || page === 'checks') return `${page === 'deploys' ? 'deploy' : page}:${of}/${what}`;
	if (page !== 'issues' && page !== 'actions') return '';
	const q = url.searchParams;
	const owner = q.get('owner');
	const repo = owner ? `${owner}/${q.get('repo')}` : q.get('repo') || q.get('repo_full') || '';
	// Without a repository the page shows the project's first, and only the project
	// that is asked for can say which one that is.
	if (!repo && of !== project) return '';
	return page === 'issues' ? `${repo}#${what}` : `actions:${repo ? repo + '/' : ''}${what}`;
}

export interface Mention {
	/** Where it is in the text. */
	at: number;
	text: string;
	/** What to ask the server. */
	ref: string;
	n: string;
	/** What the words before it say it is. */
	kind?: 'pr' | 'issue';
}

const MENTION = /(?<![\w/#&.-])(?:(?:([\w.-]+)\/)?([A-Za-z][\w.-]*))?#(\d{1,6})(?![\w-]|\.\d)/g;
const PR_WORD = /(^|[^\p{L}])(prs?|pulls?|pull requests?)\s*$/iu;
const ISSUE_WORD = /(^|[^\p{L}])issues?\s*$/iu;
const FIX_WORD = /(^|[^\p{L}])(fix(es|ed)?|close[sd]?|resolve[sd]?|refs?|merged?|reverts?|reverted)\s*:?\s*$/iu;

/** Numbers in plain text that may be issues or pull requests: #42, PR #42, web#42. */
export function mentions(text: string): Mention[] {
	const out: Mention[] = [];
	for (const m of text.matchAll(MENTION)) {
		let [whole, owner, repo, n] = m;
		let at = m.index;
		let before = text.slice(Math.max(0, at - 30), at);
		if (!owner && repo && /^(prs?|issues?|gh)$/i.test(repo)) {
			// "PR#42" is a word and a number, and not a repository.
			before = repo;
			at += repo.length;
			whole = '#' + n;
			repo = '';
		}
		const kind = PR_WORD.test(before) ? 'pr' : ISSUE_WORD.test(before) ? 'issue' : undefined;
		const named = owner ? `${owner}/${repo}` : (repo ?? '');
		// A number alone can be the third of something, so only one that grokwork knows
		// becomes a link.
		const sure = named || kind || FIX_WORD.test(before);
		out.push({ at, text: whole, ref: `${sure ? '' : '~'}${named}#${n}`, n, kind });
	}
	return out;
}
