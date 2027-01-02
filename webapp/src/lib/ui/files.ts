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
	return pickFiles(have, named(have, fits));
}

const EXT: Record<string, string> = { 'image/jpeg': 'jpg', 'image/png': 'png', 'image/gif': 'gif', 'image/webp': 'webp', 'image/heic': 'heic', 'image/heif': 'heif', 'image/tiff': 'tiff' };

/** Browsers call every pasted picture, and every photo just taken, "image". Each gets a
 * name of its own, so that they can be told apart. */
function named(have: File[], add: File[]): File[] {
	let n = Math.max(0, ...have.map((f) => Number(/^Photo (\d+)\./.exec(f.name)?.[1] ?? 0)));
	return add.map((f) => {
		const own = /^(?:image|blob|unnamed)?(?:\.(\w+))?$/i.exec(f.name);
		if (!own || !f.type.startsWith('image/')) return f;
		return new File([f], `Photo ${++n}.${EXT[f.type] ?? own[1] ?? 'png'}`, { type: f.type });
	});
}

/** Agents cannot open the format that an iPhone keeps its photos in, so such a picture
 * becomes a JPEG. One that this browser cannot read stays as it is. */
export const readable = (files: File[]): Promise<File[]> =>
	Promise.all(
		files.map(async (f) => {
			if (!/^image\/(hei[cf]|tiff)/.test(f.type) && !/\.hei[cf]$/i.test(f.name)) return f;
			try {
				const pic = await createImageBitmap(f);
				const by = Math.min(1, 4096 / Math.max(pic.width, pic.height)); // iOS draws no canvas above 16 megapixels
				const c = document.createElement('canvas');
				c.width = Math.round(pic.width * by);
				c.height = Math.round(pic.height * by);
				c.getContext('2d')!.drawImage(pic, 0, 0, c.width, c.height);
				pic.close();
				const jpeg = await new Promise<Blob | null>((done) => c.toBlob(done, 'image/jpeg', 0.9));
				return jpeg ? new File([jpeg], `${f.name.replace(/\.\w+$/, '')}.jpg`, { type: 'image/jpeg' }) : f;
			} catch {
				return f;
			}
		})
	);

/** The files of a paste, or none when it has text to paste. Office apps add a picture of
 * the cells or words that were copied, and that must not take their place. */
export function pastedFiles(data: DataTransfer | null): File[] {
	const files = [...(data?.files ?? [])];
	if (!data || !files.length) return files;
	// Safari hides the plain text when there are files, but not the HTML.
	const html = data.getData('text/html');
	if (html && new DOMParser().parseFromString(html, 'text/html').body.textContent?.trim()) return [];
	// A copied file brings its name, and a picture from a page its address.
	const names = new Set(files.map((f) => f.name));
	const text = data.getData('text/plain').trim();
	return !text || /^[a-z]+:\S+$/i.test(text) || text.split(/[\r\n]+/).every((l) => names.has(l.trim())) ? files : [];
}

/** Whether a tap can paste a photo. A long press in a text box pastes one too, but few
 * people look for a photo there, so on touch screens there is a button for it. */
export const canPastePhoto = () => navigator.maxTouchPoints > 0 && typeof navigator.clipboard?.read === 'function';

/** The photo that was copied. Call it in the tap itself, before anything is awaited. */
export async function copiedPhoto(): Promise<File[]> {
	// Safari's clipboard.read knows only PNG, and a copied photo is a JPEG or HEIC. A paste
	// event has those too, and the command makes one without moving the focus. Both ask the
	// person at most once. Other browsers refuse the command.
	let got: File[] = [];
	const take = (ev: ClipboardEvent) => {
		ev.preventDefault();
		ev.stopImmediatePropagation();
		got = [...(ev.clipboardData?.files ?? [])];
	};
	addEventListener('paste', take, { capture: true });
	try {
		document.execCommand('paste');
	} finally {
		removeEventListener('paste', take, { capture: true });
	}
	if (got.length) return got;
	let items: ClipboardItem[];
	try {
		items = await navigator.clipboard.read();
	} catch {
		throw new Error('Nothing was pasted. Allow it when you are asked, or choose the photo instead.');
	}
	for (const item of items) {
		const type = item.types.find((t) => /^image\/(png|jpeg|gif|webp)$/.test(t));
		if (type) got.push(new File([await item.getType(type)], 'image', { type }));
	}
	if (!got.length) throw new Error('There is no photo to paste. Copy one first.');
	return got;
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
