import { goto } from '$app/navigation';
import { page } from '$app/state';
import { fileURL, getBlob } from '#lib/api.ts';

export interface QuickFile {
	name: string;
	size?: number;
	/** Reads the bytes. Their type is whatever somebody uploaded: see quick/kind.ts. A File
	 * brings the name to save it under, when that is another one. */
	load: (signal: AbortSignal, progress: (bytes: number) => void) => Promise<Blob>;
	/** Where a browser can download it without loading it here first. */
	url?: string;
}

/** A file that the API serves as it is. */
export const servedFile = (at: string, name: string, size?: number): QuickFile => ({ name, size, url: fileURL(at), load: (signal, progress) => getBlob(at, signal, progress) });

/** The one quick view, drawn by the root layout. It is open while the page's state names
 * it, so Back closes it and leaves the page under it alone. */
class Quick {
	files = $state.raw<QuickFile[]>([]);
	at = $state(0);
	// From the clock, because history entries from before a reload still name theirs.
	#n = $state(Date.now());
	#opener: Element | null = null;
	#closing = false;

	readonly open = $derived(page.state.quick === this.#n && this.files.length > 0);

	look = async (files: QuickFile[], at = 0) => {
		if (!files.length || this.open) return;
		this.#opener = document.activeElement;
		this.files = files;
		this.at = Math.max(0, at);
		this.#closing = false;
		await goto(location.href, { shallow: true, state: { quick: ++this.#n } });
	};

	close = () => {
		// A second tap before the browser has gone back would leave the page too.
		if (!this.open || this.#closing) return;
		this.#closing = true;
		history.back();
	};

	/** After it has closed, however that happened. */
	closed = () => {
		this.#closing = false;
		if (this.#opener instanceof HTMLElement && this.#opener.isConnected) this.#opener.focus({ preventScroll: true });
	};

	step = (by: number) => {
		const to = this.at + by;
		if (to >= 0 && to < this.files.length) this.at = to;
	};
}

export const quick = new Quick();
