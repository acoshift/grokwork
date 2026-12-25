import { untrack } from 'svelte';
import { get } from './api';
import { onChange, type Domain } from './live';

// The last answer for each address, so going back shows a page at once and
// refreshes it behind. Oldest out first.
const cache = new Map<string, unknown>();
const CACHE_MAX = 60;

function remember(key: string, value: unknown) {
	cache.delete(key);
	cache.set(key, value);
	if (cache.size > CACHE_MAX) cache.delete(cache.keys().next().value!);
}

export function dropCache() {
	cache.clear();
}

export interface QueryOptions<T> {
	/** Read again when the server says one of these changed. */
	live?: Domain[];
	/** Read again after this many milliseconds. 0 stops. */
	poll?: (data: T | undefined) => number;
}

/** A GET that follows its address, keeps itself fresh, and drops late answers. */
export class Resource<T> {
	data = $state.raw<T>();
	error = $state('');
	loading = $state(false);
	#path = $state<string | null>(null);
	#seq = 0;
	#busy: Promise<void> | undefined;
	#again = false;

	constructor(path: () => string | null, opts: QueryOptions<T> = {}) {
		$effect(() => {
			const p = path();
			untrack(() => {
				this.#path = p;
				this.#seq++;
				this.#busy = undefined;
				this.#again = false;
				this.error = '';
				this.data = p === null ? undefined : (cache.get(p) as T | undefined);
				if (p !== null) void this.reload();
			});
		});
		if (opts.live) {
			const live = opts.live;
			$effect(() => onChange(live, () => void this.refresh()));
		}
		$effect(() => {
			const back = () => {
				if (document.visibilityState === 'visible') void this.refresh();
			};
			document.addEventListener('visibilitychange', back);
			return () => document.removeEventListener('visibilitychange', back);
		});
		if (opts.poll) {
			const poll = opts.poll;
			$effect(() => {
				const ms = this.#path === null ? 0 : poll(this.data);
				if (!ms) return;
				const t = setInterval(() => void this.refresh(), ms);
				return () => clearInterval(t);
			});
		}
	}

	/** Background read: skipped in a hidden tab, never two at once. */
	refresh(): Promise<void> {
		if (document.visibilityState === 'hidden') return Promise.resolve();
		if (this.#busy) {
			this.#again = true;
			return this.#busy;
		}
		return this.#load(true);
	}

	/** Read now, after a write or a tap on Try again. */
	reload = (): Promise<void> => this.#load(false);

	#load(quiet: boolean): Promise<void> {
		const p = this.#path;
		if (p === null) return Promise.resolve();
		const seq = ++this.#seq;
		if (!quiet) this.loading = true;
		const run = (async () => {
			try {
				const data = await get<T>(p);
				if (seq !== this.#seq) return;
				remember(p, data);
				this.data = data;
				this.error = '';
			} catch (err) {
				if (seq !== this.#seq) return;
				// A failed background read keeps what is on screen.
				if (!quiet || this.data === undefined) this.error = (err as Error).message;
			} finally {
				if (seq === this.#seq) {
					this.loading = false;
					this.#busy = undefined;
					if (this.#again) {
						this.#again = false;
						void this.refresh();
					}
				}
			}
		})();
		this.#busy = run;
		return run;
	}
}
