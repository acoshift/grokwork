import { device } from '#lib/device.svelte.ts';
import { setParam } from '#lib/nav.ts';

/** For a row's link in a list that has its detail beside it: a click shows the record
 * there, and a second click, Return, or a phone opens its own page. */
export function pick(ev: MouseEvent, key: string) {
	if (device.phone || ev.detail !== 1 || ev.button || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
	ev.preventDefault();
	void setParam('sel', key);
}

/** The arrow keys go through the rows, and show each one beside the list. */
export function arrows(list: HTMLElement) {
	const key = (ev: KeyboardEvent) => {
		const step = { ArrowDown: 1, ArrowUp: -1 }[ev.key];
		const links = [...list.querySelectorAll<HTMLElement>('a.title')];
		const at = links.indexOf(ev.target as HTMLElement);
		const next = step && at >= 0 && links[at + step];
		if (!next) return;
		ev.preventDefault();
		next.focus();
		if (device.phone) return;
		// A row that cannot be shown beside the list would open its page here.
		next.addEventListener('click', (ev) => ev.preventDefault(), { once: true });
		next.dispatchEvent(new MouseEvent('click', { detail: 1, bubbles: true, cancelable: true }));
	};
	list.addEventListener('keydown', key);
	return () => list.removeEventListener('keydown', key);
}
