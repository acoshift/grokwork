import { dialogs } from './dialogs.svelte';

/** The server's limits for one request's files, before encoding. */
const MAX = 50 * 1024 * 1024;
const ONE = 25 * 1024 * 1024;
const COUNT = 10;

export interface Attachment {
	name: string;
	content: string;
}

/** The files that go along with a message or a task, which is stricter than pickFiles.
 * What does not fit is left out, and said. */
export function attachFiles(have: File[], add: File[]): File[] {
	const big = add.filter((f) => f.size > ONE);
	if (big.length) dialogs.say(`${big.map((f) => f.name).join(', ')} ${big.length > 1 ? 'are' : 'is'} too big. One file can have up to 25 MB.`, true);
	const fits = add.filter((f) => f.size <= ONE);
	if (have.length + fits.length > COUNT) {
		dialogs.say(`You can attach up to ${COUNT} files.`, true);
		return have;
	}
	return pickFiles(have, fits);
}

export function pickFiles(have: File[], add: File[]): File[] {
	const all = [...have, ...add];
	if (all.reduce((n, f) => n + f.size, 0) > MAX) {
		dialogs.say('Attachments can be up to 50 MB together.', true);
		return have;
	}
	return all;
}

export function base64(file: Blob): Promise<string> {
	return new Promise((resolve, reject) => {
		const r = new FileReader();
		r.onload = () => resolve((r.result as string).split(',', 2)[1] ?? '');
		r.onerror = () => reject(new Error('The file could not be read.'));
		r.readAsDataURL(file);
	});
}

export const encodeAll = (files: File[]): Promise<Attachment[]> =>
	Promise.all(files.map(async (f) => ({ name: f.name, content: await base64(f) })));

export function fromBase64(content: string, type: string): Blob {
	return new Blob([Uint8Array.from(atob(content), (c) => c.charCodeAt(0))], { type });
}

/** Whether this is the app on an iPhone or iPad Home Screen. A download there
 * covers the whole app with a file viewer that has no way back. */
export const homeScreen = (navigator as Navigator & { standalone?: boolean }).standalone === true && navigator.maxTouchPoints > 0;

export async function saveAs(blob: Blob, name: string) {
	if (homeScreen) return share(new File([blob], name, { type: blob.type }));
	// Only to download: under its own type it could open as a page of this site.
	const url = URL.createObjectURL(new Blob([blob], { type: 'application/octet-stream' }));
	const a = document.createElement('a');
	a.href = url;
	a.download = name;
	a.click();
	setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

async function share(file: File) {
	const data = { files: [file] };
	if (!navigator.canShare?.(data)) throw new Error('This file can’t be saved from the Home Screen app. Open this page in Safari to download it.');
	try {
		await navigator.share(data);
	} catch (err) {
		const { name } = err as Error;
		if (name === 'AbortError') return; // The person closed the share sheet.
		if (name !== 'NotAllowedError') throw err;
		// The download outlasted the tap that allows sharing, so ask for another.
		if (await dialogs.confirm({ title: 'The file is ready', message: file.name, ok: 'Save or share' })) {
			await navigator.share(data).catch((e: Error) => {
				if (e.name !== 'AbortError') throw e;
			});
		}
	}
}
