import { dialogs } from './dialogs.svelte';

/** The server's limit for one request's files, before encoding. */
const MAX = 50 * 1024 * 1024;

export interface Attachment {
	name: string;
	content: string;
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

export function saveAs(blob: Blob, name: string) {
	const url = URL.createObjectURL(blob);
	const a = document.createElement('a');
	a.href = url;
	a.download = name;
	a.click();
	setTimeout(() => URL.revokeObjectURL(url), 10_000);
}
