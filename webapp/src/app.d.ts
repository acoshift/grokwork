declare global {
	namespace App {
		interface PageState {
			/** The quick view that is open over the page (ui/quicklook.svelte.ts). */
			quick?: number;
		}
	}
}

export {};
