import { goto } from '$app/navigation';
import { page } from '$app/state';
import { withQuery, type Query } from './api';

/** An address inside the app. */
export const to = (p: string, query?: Query) => withQuery(p, query);

export const open = (p: string, query?: Query) => goto(to(p, query));

export const here = () => page.url.pathname;

/** Changes one query value in place. Filters and the selected row live in the
 * address, so a reload or a shared link shows the same thing. */
export function setParam(key: string, value: string | undefined) {
	const url = new URL(page.url.href);
	if (value) url.searchParams.set(key, value);
	else url.searchParams.delete(key);
	return goto(url, { replace: true, reset: false });
}

export const param = (key: string) => page.url.searchParams.get(key) ?? '';

/** Links in server records, which may be written by an agent or copied from
 * anywhere. Only web addresses pass. One that points here opens in the app, and the
 * server redirects an address the app does not have (webAppMoved in web_app.go). */
export function fromServer(href: string | undefined): string {
	if (!href) return '';
	let url: URL;
	try {
		url = new URL(href, location.origin);
	} catch {
		return '';
	}
	if (url.protocol !== 'https:' && url.protocol !== 'http:') return '';
	if (url.origin !== location.origin) return url.href;
	url.searchParams.delete('back');
	return url.pathname + url.search + url.hash;
}

export const isExternal = (href: string) => !href.startsWith('/') || /^\/(\/|api\/)/.test(href);

export const sessionPath = (id: string) => `/sessions/${encodeURIComponent(id)}`;
export const prPath = (o?: string, r?: string, n?: number) => `/prs/${o}/${r}/${n}`;
