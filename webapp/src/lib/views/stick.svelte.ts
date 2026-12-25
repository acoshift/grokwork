import { tick } from 'svelte';

/** Opens a chat at its newest message and keeps it there while text streams in,
 * unless the reader has scrolled up. Call during component setup. */
export function stick(scroller: () => HTMLElement | undefined, key: () => string) {
	let follow = true;
	const now = async () => {
		follow = true;
		await tick();
		const el = scroller();
		el?.scrollTo({ top: el.scrollHeight });
	};
	$effect(() => {
		key();
		follow = true;
		const el = scroller();
		const content = el?.firstElementChild;
		if (!el || !content) return;
		const onscroll = () => (follow = el.scrollHeight - el.scrollTop - el.clientHeight < 60);
		const grow = new ResizeObserver(() => {
			if (follow) el.scrollTo({ top: el.scrollHeight });
		});
		el.addEventListener('scroll', onscroll, { passive: true });
		grow.observe(content);
		grow.observe(el);
		return () => {
			el.removeEventListener('scroll', onscroll);
			grow.disconnect();
		};
	});
	return { now };
}
