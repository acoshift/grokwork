// What the phone's keyboard changes for a page.

/** Where the part of the page that one can see starts and ends, as getBoundingClientRect
 * counts. While the keyboard is open, iOS counts `top` of a fixed element from another
 * place than that, so add `shift` to a position before it goes in there. It is measured
 * with pop, which has to be shown already, and is put at the top for that. */
export function seen(pop: HTMLElement) {
	pop.style.top = '0';
	pop.style.translate = 'none';
	const zero = pop.getBoundingClientRect().top;
	const top = zero + (visualViewport?.offsetTop ?? 0);
	return { top, end: top + (visualViewport?.height ?? innerHeight), shift: -zero };
}

/** For buttons next to a text box: pressing one leaves the focus there, or the keyboard
 * would go. iOS also takes a tap close to the cursor as one on the text, and then there is
 * no click. So while somebody writes, the button handles the touch itself. */
export function keepKeys(el: HTMLElement) {
	const stay = (ev: Event) => ev.preventDefault();
	let from: Element | null | undefined;
	const start = (ev: TouchEvent) => {
		from = document.activeElement?.matches('textarea, input') ? (ev.target as Element).closest('button') : null;
		if (from) ev.preventDefault();
	};
	const end = (ev: TouchEvent) => {
		const t = ev.changedTouches[0];
		if (from && document.elementFromPoint(t.clientX, t.clientY)?.closest('button') === from) (from as HTMLElement).click();
		from = null;
	};
	el.addEventListener('pointerdown', stay);
	el.addEventListener('mousedown', stay);
	el.addEventListener('touchstart', start, { passive: false });
	el.addEventListener('touchend', end);
	return () => {
		el.removeEventListener('pointerdown', stay);
		el.removeEventListener('mousedown', stay);
		el.removeEventListener('touchstart', start);
		el.removeEventListener('touchend', end);
	};
}
