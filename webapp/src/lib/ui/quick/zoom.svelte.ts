interface Grip {
	el: Element;
	x: number;
	y: number;
}

/** Zoom of a scrolling stage: pinch, trackpad, buttons. It writes --z on the stage, and the
 * content takes its size from that, so text stays sharp and scrolling stays native. */
export class Zoom {
	z = $state(1);
	max = $state(5);
	#stage?: HTMLElement;
	#find: (x: number, y: number) => Element | null | undefined = () => undefined;

	/** A point of the content, as a share of the element that is under it. */
	#grip(x: number, y: number): Grip | undefined {
		const el = this.#find(x, y);
		if (!el) return;
		const r = el.getBoundingClientRect();
		return { el, x: (x - r.left) / r.width, y: (y - r.top) / r.height };
	}

	#set(z: number, grip: Grip | undefined, x: number, y: number) {
		const stage = this.#stage!;
		this.z = Math.min(this.max, Math.max(1, z));
		stage.style.setProperty('--z', String(this.z));
		if (!grip) return;
		const r = grip.el.getBoundingClientRect();
		stage.scrollLeft += r.left + grip.x * r.width - x;
		stage.scrollTop += r.top + grip.y * r.height - y;
	}

	to = (z: number, x?: number, y?: number) => {
		if (!this.#stage) return;
		const r = this.#stage.getBoundingClientRect();
		x ??= r.left + r.width / 2;
		y ??= r.top + r.height / 2;
		this.#set(z, this.#grip(x, y), x, y);
	};
	in = () => this.to(this.z * 1.4);
	out = () => this.to(this.z / 1.4);

	/** find gives the element under a point that grows with the zoom. */
	attach(stage: HTMLElement, find: (x: number, y: number) => Element | null | undefined): () => void {
		this.#stage = stage;
		this.#find = find;
		this.#set(1, undefined, 0, 0);
		const off = new AbortController();
		const on = (type: string, fn: (ev: never) => void) => stage.addEventListener(type, fn as EventListener, { passive: false, signal: off.signal });
		let from: { gap: number; z: number; grip: Grip | undefined } | undefined;
		const two = ({ touches: [a, b] }: TouchEvent) => ({ gap: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY), x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2 });
		let tap = { at: 0, x: 0, y: 0 };
		on('touchstart', (ev: TouchEvent) => {
			from = undefined;
			if (ev.touches.length !== 2) {
				if (ev.touches.length > 2) tap.at = 0;
				return;
			}
			tap.at = 0;
			ev.preventDefault();
			const t = two(ev);
			from = { gap: t.gap || 1, z: this.z, grip: this.#grip(t.x, t.y) };
		});
		on('touchmove', (ev: TouchEvent) => {
			if (!from || ev.touches.length !== 2) return;
			ev.preventDefault();
			const t = two(ev);
			this.#set((from.z * t.gap) / from.gap, from.grip, t.x, t.y);
		});
		on('touchend', (ev: TouchEvent) => {
			if (from || ev.touches.length) return void (from = undefined);
			const { clientX: x, clientY: y } = ev.changedTouches[0];
			const again = ev.timeStamp - tap.at < 300 && Math.hypot(x - tap.x, y - tap.y) < 30;
			tap = { at: again ? 0 : ev.timeStamp, x, y };
			if (!again) return;
			ev.preventDefault();
			this.to(this.z > 1.05 ? 1 : 2.5, x, y);
		});
		// A trackpad's pinch: a wheel with Control held, and events of its own in Safari.
		on('wheel', (ev: WheelEvent) => {
			if (!ev.ctrlKey) return;
			ev.preventDefault();
			this.to(this.z * Math.exp(-Math.max(-50, Math.min(50, ev.deltaY)) / 100), ev.clientX, ev.clientY);
		});
		type Gesture = MouseEvent & { scale: number };
		let was = 1;
		on('gesturestart', (ev: Gesture) => {
			ev.preventDefault();
			was = this.z;
		});
		on('gesturechange', (ev: Gesture) => {
			ev.preventDefault();
			if (!navigator.maxTouchPoints) this.to(was * ev.scale, ev.clientX, ev.clientY);
		});
		return () => {
			off.abort();
			this.#stage = undefined;
			stage.style.removeProperty('--z');
		};
	}
}

/** What the bar under a file can do. The file's view fills it in. */
export class Bar {
	page = $state(0);
	pages = $state(0);
	go = $state.raw<(page: number) => void>();
	zoom = $state.raw<Zoom>();

	reset() {
		this.page = this.pages = 0;
		this.go = this.zoom = undefined;
	}
}
