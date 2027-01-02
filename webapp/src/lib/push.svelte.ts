import { ApiError, get, post } from './api';
import { device } from './device.svelte';
import { me } from './me.svelte';
import type { PushInfo } from './types';
import { homeScreen } from './ui/files';

/** What notices can do on this device. */
export type PushState =
	| 'checking'
	| 'unavailable' // not on this server, or not for this sign-in
	| 'install' // an iPhone or iPad, outside the Home Screen app
	| 'unsupported'
	| 'address' // the app is open at another address than the one in the settings
	| 'blocked'
	| 'off'
	| 'on';

/** What this browser had, so that one that lost it can say so. */
interface Mine {
	actor: string;
	endpoint: string;
}
const KEY = 'push';
const LATER = 'push-later';

const ios = /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
const supported = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;

function mine(): Mine | undefined {
	try {
		return JSON.parse(localStorage.getItem(KEY) ?? 'null') ?? undefined;
	} catch {
		return undefined;
	}
}

const bytes = (key: string) => Uint8Array.from(atob(key.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
const same = (a: ArrayBuffer | null | undefined, b: Uint8Array) => !!a && a.byteLength === b.length && new Uint8Array(a).every((v, i) => v === b[i]);

async function subscription() {
	if (!supported) return null;
	return (await (await navigator.serviceWorker.getRegistration('/'))?.pushManager.getSubscription()) ?? null;
}

/** A name for the list of devices. */
function deviceName(): string {
	const ua = navigator.userAgent;
	const on = /iPhone/.test(ua) ? 'iPhone' : ios ? 'iPad' : /Android/.test(ua) ? 'Android' : /Macintosh/.test(ua) ? 'Mac' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : '';
	if (homeScreen) return on;
	const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'Browser';
	return on ? `${browser} on ${on}` : browser;
}

function register(sub: PushSubscription, replaces?: string) {
	const { endpoint, keys } = sub.toJSON();
	return post<{ id: string }>('/account/push', { endpoint, p256dh: keys?.p256dh, auth: keys?.auth, name: deviceName(), replaces });
}

/** Notices of the inbox on this device. */
class Push {
	info = $state.raw<PushInfo>();
	/** This device's id on the server; empty when it is off. */
	id = $state('');
	error = $state('');
	/** It was on here and ended without the person asking for that on this page. */
	stopped = $state(false);
	later = $state(!!localStorage.getItem(LATER));
	#permission = $state(supported ? Notification.permission : 'default');
	#checked = $state(false);

	readonly ios = ios;
	/** What to call this device in a sentence. */
	get here() {
		return device.phone && ios ? 'this iPhone' : ios ? 'this iPad' : 'this device';
	}

	get state(): PushState {
		if (!this.info || !this.#checked) return 'checking';
		if (!this.info.available) return 'unavailable';
		if (ios && !homeScreen) return 'install';
		// A page that is not secure has no push either, and its address says why.
		if (this.info.origin !== location.origin) return 'address';
		if (!supported) return 'unsupported';
		if (this.#permission === 'denied') return 'blocked';
		return this.id && this.#permission === 'granted' ? 'on' : 'off';
	}

	/** Tells the server that the app is open here, once for each load. Nothing is asked
	 * on a device that never had notices. */
	start = async () => {
		const had = mine();
		try {
			const sub = await subscription();
			if (sub && had?.actor === me.id && had.endpoint !== sub.endpoint) {
				// The browser replaced it and the service worker could not say so.
				this.id = (await register(sub, had.endpoint)).id;
			} else if (sub) this.id = (await post<{ id: string }>('/account/push/seen', { endpoint: sub.endpoint })).id;
			if (sub && this.id) localStorage.setItem(KEY, JSON.stringify({ actor: me.id, endpoint: sub.endpoint }));
			else if (sub || had) await this.#lost(sub, had);
		} catch (err) {
			// Without an answer it is not known to be off, so nothing is thrown away.
			if (err instanceof ApiError && err.status === 404) await this.#lost(await subscription(), had);
		}
		this.#checked = true;
	};

	async #lost(sub: PushSubscription | null, had: Mine | undefined) {
		this.id = '';
		this.stopped = had?.actor === me.id;
		if (this.stopped) this.#setLater(false);
		localStorage.removeItem(KEY);
		await sub?.unsubscribe().catch(() => {});
	}

	load = async () => {
		if (supported) this.#permission = Notification.permission;
		try {
			this.info = await get<PushInfo>('/account/push');
			this.error = '';
			// Removed from another device while this page was open.
			if (this.id && !this.info.devices.some((d) => d.id === this.id)) await this.#lost(await subscription(), mine());
		} catch (err) {
			this.error = (err as Error).message;
		}
	};

	/** Has to run straight from a tap: iOS asks for permission only then. */
	turnOn = async () => {
		const asked = Notification.requestPermission();
		const key = this.info?.publicKey;
		this.#permission = await asked;
		if (this.#permission === 'denied') throw new Error('Notifications are blocked for this app.');
		if (this.#permission !== 'granted' || !key) throw new Error('Notifications stay off, because the question was closed.');
		await navigator.serviceWorker.register('/sw.js');
		const reg = await navigator.serviceWorker.ready;
		const applicationServerKey = bytes(key);
		let sub = await reg.pushManager.getSubscription();
		if (sub && !same(sub.options.applicationServerKey, applicationServerKey)) {
			await sub.unsubscribe();
			sub = null;
		}
		try {
			sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey });
		} catch {
			throw new Error('The browser could not reach its push service. Check your connection, and try again.');
		}
		try {
			this.id = (await register(sub)).id;
		} catch (err) {
			await sub.unsubscribe().catch(() => {});
			throw err;
		}
		localStorage.setItem(KEY, JSON.stringify({ actor: me.id, endpoint: sub.endpoint }));
		this.stopped = false;
		await this.load();
	};

	remove = async (id: string) => {
		await post('/account/push/remove', { id });
		if (id === this.id) {
			this.id = '';
			localStorage.removeItem(KEY);
			await (await subscription())?.unsubscribe().catch(() => {});
			void navigator.clearAppBadge?.().catch(() => {});
		}
		await this.load();
	};

	test = async (id: string) => {
		const res = await post<{ ok: boolean; service: string; problem?: string; gone?: boolean }>('/account/push/test', { id });
		await this.load();
		return res;
	};

	/** Hides the offer in the inbox. */
	notNow = () => this.#setLater(true);
	#setLater(on: boolean) {
		this.later = on;
		if (on) localStorage.setItem(LATER, '1');
		else localStorage.removeItem(LATER);
	}
}

export const push = new Push();
