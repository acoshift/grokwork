import { goto } from '$app/navigation';
import { page } from '$app/state';
import { path, withQuery, type Query } from './api';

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

/** A session's page. Inside a project it is the project's own, so its menu stays
 * selected and the list beside the session stays that project's. */
export const sessionPath = (id: string, project = page.params.project ?? '') => (project ? path('projects', project, 'sessions', id) : path('sessions', id));
/** The pull request page for a GitHub pull request address, or nothing when the
 * repository is not one of repos: grokwork has no page for those. An address that
 * goes on, to a comment or a commit, stays on GitHub, which can show that spot. */
export function prFromGitHub(href: string, repos: { owner: string; repo: string }[]) {
	const m = /^https:\/\/github\.com\/([^/?#]+)\/([^/?#]+)\/pull\/(\d+)\/?$/i.exec(href);
	if (!m) return;
	const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();
	const r = repos.find((r) => same(r.owner, m[1]) && same(r.repo, m[2]));
	return r && { path: prPath(r.owner, r.repo, +m[3]), label: `${r.owner}/${r.repo}#${m[3]}` };
}

export const prPath = (o?: string, r?: string, n?: number) => `/prs/${o}/${r}/${n}`;
