import { goto } from '$app/navigation';
import { page } from '$app/state';
import { refName } from './format';
import { path, withQuery, type Query } from './api';
import { homeScreen } from './ui/files';

/** An address inside the app. */
export const to = (p: string, query?: Query) => withQuery(p, query);

export const open = (p: string, query?: Query) => goto(to(p, query));

export const here = () => page.url.pathname;

/** Changes one query value in place. Filters and the selected row live in the
 * address, so a reload or a shared link shows the same thing. */
export const setParam = (key: string, value: string | undefined) => setParams({ [key]: value });

/** Changes several at once, for values that only make sense together. */
export function setParams(values: Record<string, string | undefined>) {
	const url = new URL(page.url.href);
	for (const [key, value] of Object.entries(values)) {
		if (value) url.searchParams.set(key, value);
		else url.searchParams.delete(key);
	}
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

const offSite = (href: string) => /^https?:/i.test(href) && new URL(href).origin !== location.origin;

/** What a link to another site needs so that it does not replace the app. */
export const newTab = (href?: string) => (href && offSite(href) ? { target: '_blank', rel: 'noopener noreferrer' } : {});

/** iOS shows links from a Home Screen app in a small browser on top of it, where the
 * person may not be signed in. This scheme opens Safari itself. It came with iOS 17,
 * as URL.canParse did, and Apple does not document it. Discord is left out because its
 * links open the Discord app, which Safari would keep from happening. */
const inSafari = (href: string) => (homeScreen && offSite(href) && /^https:\/\/(?!([\w-]+\.)?discord\.com\/)/i.test(href) && 'canParse' in URL ? 'x-safari-' + href : '');

/** Opens another site from code. */
export function leave(href: string) {
	const safari = inSafari(href);
	if (safari) location.href = safari;
	else window.open(href, '_blank', 'noopener');
}

/** Sends every link to another site to Safari in the Home Screen app. */
export function leaveByLink(ev: MouseEvent) {
	const a = (ev.target as Element).closest?.('a');
	const safari = a && !ev.defaultPrevented && !a.hasAttribute('download') && inSafari(a.href);
	if (!safari) return;
	ev.preventDefault();
	location.href = safari;
}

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
	return r && { path: prPath(r.owner, r.repo, +m[3]), label: refName(r.repo, m[3]) };
}

export const prPath = (o?: string, r?: string, n?: number) => `/prs/${o}/${r}/${n}`;
