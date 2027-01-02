import type { WhoAmI } from './types';

const BASE = '/api/web/v1';

export class ApiError extends Error {
	constructor(
		readonly status: number,
		readonly code: string,
		message: string
	) {
		super(message);
	}
}

export type Query = Record<string, string | number | boolean | undefined | null>;

let csrf = '';
export function setCSRF(token: string) {
	csrf = token;
}

/** Joins path segments, escaping each one. */
export function path(...segments: (string | number)[]): string {
	return '/' + segments.map((s) => encodeURIComponent(String(s))).join('/');
}

export function withQuery(p: string, query?: Query): string {
	const q = new URLSearchParams();
	for (const [k, v] of Object.entries(query ?? {})) {
		if (v !== undefined && v !== null && v !== '' && v !== false) q.set(k, v === true ? '1' : String(v));
	}
	const s = q.toString();
	return s ? `${p}?${s}` : p;
}

/** The address of a file endpoint, for a link or an <img>. */
export const fileURL = (p: string, query?: Query) => BASE + withQuery(p, query);

/** Leaves the app for the server's login page and comes back to this page after. */
export function toLogin() {
	location.assign('/login?next=' + encodeURIComponent(location.pathname + location.search));
}

async function send(method: string, p: string, body: unknown, signal?: AbortSignal): Promise<Response> {
	const headers: Record<string, string> = {};
	if (method !== 'GET') {
		headers['Content-Type'] = 'application/json';
		headers['X-CSRF-Token'] = csrf;
	}
	try {
		return await fetch(BASE + p, {
			method,
			headers,
			signal,
			body: method === 'GET' ? undefined : JSON.stringify(body ?? {})
		});
	} catch (err) {
		if (signal?.aborted) throw err;
		throw new ApiError(0, 'offline', 'Can’t reach the server. Check your connection and try again.');
	}
}

async function decode<T>(res: Response): Promise<T> {
	const data = await res.json().catch(() => null);
	if (res.ok) return data as T;
	const e = data?.error ?? {};
	throw new ApiError(res.status, e.code ?? '', friendly(res.status, e.message ?? ''));
}

function friendly(status: number, message: string): string {
	if (status === 403 && (!message || message === 'forbidden')) return 'You don’t have permission to do that.';
	if (status === 404) return 'This was not found, or you can’t see it.';
	if (status === 429) return 'Too many requests. Wait a minute and try again.';
	if (!message) return `The server answered with an error (${status}).`;
	return message.charAt(0).toUpperCase() + message.slice(1);
}

async function request<T>(method: string, p: string, body?: unknown, signal?: AbortSignal): Promise<T> {
	let res = await send(method, p, body, signal);
	if (method !== 'GET' && res.status === 403) {
		// Signing in again in another tab replaces the token this page holds.
		const err = await res
			.clone()
			.json()
			.catch(() => null);
		if (err?.error?.code === 'bad_csrf') {
			setCSRF((await get<WhoAmI>('/whoami')).csrf);
			res = await send(method, p, body, signal);
		}
	}
	if (res.status === 401) {
		toLogin();
		throw new ApiError(401, 'unauthorized', 'You are signed out.');
	}
	return decode<T>(res);
}

/** Reads a file endpoint's bytes. progress gets how many have arrived. */
export async function getBlob(p: string, signal?: AbortSignal, progress?: (bytes: number) => void): Promise<Blob> {
	const res = await send('GET', p, undefined, signal);
	if (res.status === 401) {
		toLogin();
		throw new ApiError(401, 'unauthorized', 'You are signed out.');
	}
	if (!res.ok) return decode<never>(res);
	if (!progress || !res.body) return res.blob();
	const parts: Uint8Array<ArrayBuffer>[] = [];
	const reader = res.body.getReader();
	for (let n = 0; ; ) {
		const { done, value } = await reader.read();
		if (done) return new Blob(parts, { type: res.headers.get('Content-Type') ?? '' });
		parts.push(value);
		progress((n += value.length));
	}
}

export const get = <T>(p: string, signal?: AbortSignal) => request<T>('GET', p, undefined, signal);
export const post = <T = unknown>(p: string, body?: Record<string, unknown>) => request<T>('POST', p, body);
