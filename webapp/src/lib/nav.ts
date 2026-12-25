import { goto } from '$app/navigation';
import { page } from '$app/state';
import { withQuery, type Query } from './api';

export const BASE = '/app';

/** An address inside the app. */
export const to = (p: string, query?: Query) => BASE + withQuery(p, query);

export const open = (p: string, query?: Query) => goto(to(p, query));

/** The current path without the /app prefix. */
export const here = () => page.url.pathname.slice(BASE.length) || '/';

/** Changes one query value in place. Filters and the selected row live in the
 * address, so a reload or a shared link shows the same thing. */
export function setParam(key: string, value: string | undefined) {
	const url = new URL(page.url.href);
	if (value) url.searchParams.set(key, value);
	else url.searchParams.delete(key);
	return goto(url, { replace: true, reset: false });
}

export const param = (key: string) => page.url.searchParams.get(key) ?? '';

const MIRRORED = [
	/^\/sessions\/[^/]+$/,
	/^\/prs\/[^/]+\/[^/]+\/\d+$/,
	/^\/projects\/[^/]+(\/(issues|linear|clickup|commits|deploys)\/[^/]+|\/errors\/[^/]+\/[^/]+|\/(agent|ship|deploys|cases|issues|linear|clickup|errors|commits|files|spend|worktrees|sessions))?$/
];

/** Server records link to the pages of the first web UI. Most have a twin here at
 * the same path; the rest still open there. */
export function fromServer(href: string | undefined): string {
	if (!href) return '';
	let url: URL;
	try {
		url = new URL(href, location.origin);
	} catch {
		return '';
	}
	if (url.protocol !== 'https:' && url.protocol !== 'http:') return '';
	if (!href.startsWith('/') && url.host !== location.host) return url.href;
	const p = url.pathname.replace(/^\/c\/([^/]+)$/, '/cases/$1').replace(/^\/projects\/[^/]+\/cases\/([^/]+)$/, '/cases/$1');
	if (!MIRRORED.some((re) => re.test(p)) && !/^\/cases\/[^/]+$/.test(p)) return url.pathname + url.search;
	url.searchParams.delete('back');
	return BASE + p + url.search;
}

export const isExternal = (href: string) => !href.startsWith(BASE + '/');

export const sessionPath = (id: string) => `/sessions/${encodeURIComponent(id)}`;
export const prPath = (o?: string, r?: string, n?: number) => `/prs/${o}/${r}/${n}`;
