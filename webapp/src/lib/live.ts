// One event stream per tab. The server names a domain when something in it
// changed; pages that show that domain read their data again.

export type Domain = 'dashboard' | 'ship' | 'cases' | 'history' | 'worktrees' | 'config' | 'deploy' | 'inbox' | 'memory' | 'messages' | 'schedules' | 'checks' | 'chats';
const DOMAINS: Domain[] = ['dashboard', 'ship', 'cases', 'history', 'worktrees', 'config', 'deploy', 'inbox', 'memory', 'messages', 'schedules', 'checks', 'chats'];

const listeners = new Map<Domain, Set<() => void>>(DOMAINS.map((d) => [d, new Set()]));
let source: EventSource | undefined;
let seen: Partial<Record<Domain, string>> = {};

export function onChange(domains: Domain[], fn: () => void): () => void {
	for (const d of domains) listeners.get(d)!.add(fn);
	return () => {
		for (const d of domains) listeners.get(d)!.delete(fn);
	};
}

function notify(changed: Domain[]) {
	const fns = new Set(changed.flatMap((d) => [...listeners.get(d)!]));
	for (const fn of fns) fn();
}

/** Reads again what shows domain, after this page changed something in it. The server
 * says so too, but up to two seconds later. */
export const changed = (domain: Domain) => notify([domain]);

export function connect() {
	if (source) return;
	source = new EventSource('/events');
	// The hello carries every revision, so a reconnect can tell what it missed.
	source.onmessage = (ev) => {
		const revs = (JSON.parse(ev.data).revs ?? {}) as Record<string, string>;
		const now: Partial<Record<Domain, string>> = {};
		for (const d of DOMAINS) now[d] = revs[d];
		const changed = DOMAINS.filter((d) => seen[d] !== undefined && seen[d] !== now[d]);
		seen = now;
		notify(changed);
	};
	for (const d of DOMAINS) {
		source.addEventListener(d, (ev) => {
			seen[d] = JSON.parse((ev as MessageEvent).data).rev;
			notify([d]);
		});
	}
	source.onerror = () => {
		// The browser retries by itself unless the server refused the request,
		// which is what a session that ended looks like.
		if (source?.readyState !== EventSource.CLOSED) return;
		source = undefined;
		setTimeout(connect, 10_000);
	};
}

// A page kept for the Back button would keep its stream open too, and a browser
// allows a server only six connections: enough such pages and nothing loads.
addEventListener('pagehide', () => {
	source?.close();
	source = undefined;
});
addEventListener('pageshow', (ev) => {
	if (ev.persisted) connect();
});
