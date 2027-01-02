<script lang="ts">
	import { flushSync, onMount } from 'svelte';
	import { fromServer, isExternal } from '#lib/nav.ts';
	import Btn from '../Btn.svelte';
	import Spinner from '../Spinner.svelte';
	import { AnnotationMode, openPDF, PasswordResponses, TextLayer, type PDFDocumentProxy, type PDFPageProxy, type RenderTask } from './pdf';
	import { Zoom, type Bar } from './zoom.svelte';
	// A PDF as one column of pages. iOS shows only the first page of one in a frame, so the
	// pages are drawn here, and only those near the screen: it limits the memory for that.
	let { blob, name, stage, bar, onfail }: { blob: Blob; name: string; stage: HTMLElement; bar: Bar; onfail: (why: string) => void } = $props();

	const zoom = new Zoom();
	/** Pixels of one page, and of all pages that are drawn. */
	const PAGE_MAX = 8_000_000;
	const ALL_MAX = 32_000_000;
	const WIDEST = 920;

	interface Link {
		box: string;
		label: string;
		href?: string;
		dest?: unknown;
	}
	let doc: PDFDocumentProxy | undefined;
	let sizes = $state.raw<{ w: number; h: number }[]>([]);
	let links = $state.raw<Record<number, Link[]>>({});
	let failed = $state.raw<Record<number, true>>({});
	let width = $state(0);
	let password = $state.raw<{ wrong: boolean; send: (p: string) => void }>();
	let secret = $state('');
	let column = $state<HTMLElement>();
	const near = new Set<number>();
	const drawn = new Map<number, { page: PDFPageProxy; canvas?: HTMLCanvasElement; text?: InstanceType<typeof TextLayer>; px: number }>();
	let task: { i: number; render: RenderTask } | undefined;
	let gone = false;

	const el = (i: number) => column?.children[i] as HTMLElement | undefined;

	/** The page in the middle of the stage. */
	function current(): number {
		const s = stage.getBoundingClientRect();
		const mid = s.top + s.height / 2;
		let lo = 0;
		let hi = sizes.length - 1;
		while (lo < hi) {
			const at = (lo + hi) >> 1;
			if (el(at)!.getBoundingClientRect().bottom < mid) lo = at + 1;
			else hi = at;
		}
		return lo;
	}

	/** Changes sizes without moving what is on screen. */
	function still(change: () => void) {
		const at = el(current());
		const r = at?.getBoundingClientRect();
		const top = stage.getBoundingClientRect().top;
		flushSync(change);
		if (!at || !r?.height) return;
		const now = at.getBoundingClientRect();
		const share = Math.max(0, (top - r.top) / r.height);
		stage.scrollTop += now.top + share * now.height - (r.top + share * r.height);
	}

	function go(i: number) {
		const at = el(Math.max(0, Math.min(sizes.length - 1, i)));
		if (at) stage.scrollTop += at.getBoundingClientRect().top - stage.getBoundingClientRect().top - 12;
	}

	/** How many pixels wide to draw a page: sharp on this screen, inside the limits. */
	function pixels(i: number): number {
		const { w, h } = sizes[i];
		const most = Math.min(PAGE_MAX, ALL_MAX / Math.max(1, near.size));
		return Math.max(1, Math.floor(Math.min(width * zoom.z * devicePixelRatio, Math.sqrt((most * w) / h), 8192, (8192 * w) / h)));
	}

	/** A small difference stays, because the share of each page moves with every scroll. */
	const stale = (i: number) => Math.abs((drawn.get(i)?.px ?? 0) / pixels(i) - 1) > 0.15;

	function free(i: number) {
		const d = drawn.get(i);
		if (!d) return;
		drawn.delete(i);
		d.text?.cancel();
		// iOS keeps the memory of a canvas until it has no size.
		if (d.canvas) d.canvas.width = d.canvas.height = 0;
		el(i)?.querySelector('.draw')?.replaceChildren();
		el(i)?.querySelector('.textLayer')?.replaceChildren();
		d.page.cleanup();
	}

	async function draw(i: number) {
		const page = drawn.get(i)?.page ?? (await doc!.getPage(i + 1));
		if (gone || !near.has(i)) return;
		const one = page.getViewport({ scale: 1 });
		if (one.width !== sizes[i].w || one.height !== sizes[i].h) still(() => (sizes = sizes.with(i, { w: one.width, h: one.height })));
		const px = pixels(i);
		const viewport = page.getViewport({ scale: px / one.width });
		const canvas = document.createElement('canvas');
		canvas.width = px;
		canvas.height = Math.max(1, Math.floor(viewport.height));
		task = { i, render: page.render({ canvas, viewport, annotationMode: AnnotationMode.ENABLE }) };
		try {
			await task.render.promise;
		} catch (err) {
			canvas.width = canvas.height = 0;
			throw err;
		} finally {
			task = undefined;
		}
		const box = el(i);
		if (gone || !box || !near.has(i)) return void (canvas.width = canvas.height = 0);
		const had = drawn.get(i);
		box.querySelector('.draw')!.replaceChildren(canvas);
		if (had?.canvas) had.canvas.width = had.canvas.height = 0;
		const now = { page, canvas, px, text: had?.text };
		drawn.set(i, now);
		if (had) return;
		// Once for each page: text and links follow the zoom by themselves.
		now.text = new TextLayer({ textContentSource: page.streamTextContent(), container: box.querySelector<HTMLElement>('.textLayer')!, viewport: one });
		now.text.render().catch(() => {});
		if (!links[i]) links = { ...links, [i]: await linksOf(page, one) };
	}

	async function linksOf(page: PDFPageProxy, view: ReturnType<PDFPageProxy['getViewport']>): Promise<Link[]> {
		const found = await page.getAnnotations().catch(() => []);
		return found.flatMap((a): Link[] => {
			if (a.subtype !== 'Link') return [];
			// As with any link that somebody else wrote: only to web addresses.
			const href = fromServer(a.url);
			if (!href && !a.dest) return [];
			const [x1, y1] = view.convertToViewportPoint(a.rect[0], a.rect[1]);
			const [x2, y2] = view.convertToViewportPoint(a.rect[2], a.rect[3]);
			const part = (n: number, of: number) => `${(100 * n) / of}%`;
			const box = `left:${part(Math.min(x1, x2), view.width)};top:${part(Math.min(y1, y2), view.height)};width:${part(Math.abs(x2 - x1), view.width)};height:${part(Math.abs(y2 - y1), view.height)}`;
			return [href ? { box, href, label: href } : { box, dest: a.dest, label: 'Go to another page' }];
		});
	}

	async function jump(dest: unknown) {
		const to = typeof dest === 'string' ? await doc?.getDestination(dest) : (dest as unknown[]);
		const ref = to?.[0];
		if (typeof ref === 'number') go(ref);
		else if (ref) go(await doc!.getPageIndex(ref as Parameters<PDFDocumentProxy['getPageIndex']>[0]));
	}

	let busy = false;
	/** Draws what is near, closest to the middle first, one page at a time. */
	async function pump() {
		if (busy || gone || !doc) return;
		busy = true;
		for (;;) {
			const mid = current();
			const next = [...near].filter((i) => !failed[i] && stale(i)).sort((a, b) => Math.abs(a - mid) - Math.abs(b - mid))[0];
			if (gone || next === undefined) break;
			try {
				await draw(next);
			} catch (err) {
				if (!gone && (err as Error).name !== 'RenderingCancelledException') failed = { ...failed, [next]: true };
			}
		}
		busy = false;
	}

	$effect(() => {
		void zoom.z;
		void width;
		const wait = setTimeout(pump, 200);
		return () => clearTimeout(wait);
	});
	onMount(() => {
		const host = stage;
		const measure = () => (width = Math.max(40, Math.min(WIDEST, host.clientWidth - 16)));
		measure();
		const off = zoom.attach(host, (x, y) => document.elementsFromPoint(x, y).find((e) => e.matches('[data-page]')) ?? el(current()));
		const sized = new ResizeObserver(() => still(measure));
		sized.observe(host);
		let frame = 0;
		const scrolled = () => {
			cancelAnimationFrame(frame);
			frame = requestAnimationFrame(() => (bar.page = current() + 1));
		};
		host.addEventListener('scroll', scrolled, { passive: true });
		const seen = new IntersectionObserver(
			(all) => {
				for (const e of all) {
					const i = +(e.target as HTMLElement).dataset.page!;
					if (e.isIntersecting) near.add(i);
					else {
						near.delete(i);
						if (task?.i === i) task.render.cancel();
						free(i);
					}
				}
				void pump();
			},
			{ root: host, rootMargin: '80% 0px' }
		);
		let opening: ReturnType<typeof openPDF> | undefined;
		const open = async () => {
			const data = await blob.arrayBuffer();
			if (gone) return;
			opening = openPDF(data);
			opening.onPassword = (send: (p: string) => void, why: number) => (password = { send, wrong: why === PasswordResponses.INCORRECT_PASSWORD });
			const all = (doc = await opening.promise);
			const first = (await all.getPage(1)).getViewport({ scale: 1 });
			if (gone) return;
			password = undefined;
			flushSync(() => (sizes = Array.from({ length: all.numPages }, () => ({ w: first.width, h: first.height }))));
			bar.page = 1;
			bar.pages = all.numPages;
			bar.go = (n) => go(n - 1);
			bar.zoom = zoom;
			for (const c of column!.children) seen.observe(c);
		};
		open().catch((err: Error) => {
			if (gone) return;
			onfail(err.name === 'InvalidPDFException' ? 'This PDF is damaged, so it can’t be shown.' : 'This PDF can’t be shown here.');
		});
		return () => {
			gone = true;
			cancelAnimationFrame(frame);
			off();
			sized.disconnect();
			seen.disconnect();
			host.removeEventListener('scroll', scrolled);
			for (const i of [...drawn.keys()]) free(i);
			void opening?.destroy();
		};
	});

	function unlock(ev: SubmitEvent) {
		ev.preventDefault();
		const p = password;
		password = undefined;
		p?.send(secret);
		secret = '';
	}
</script>

{#if sizes.length}
	<div class="column" bind:this={column} style:--w={width}>
		{#each sizes as s, i (i)}
			<div class="page" data-page={i} role="group" aria-label="Page {i + 1}" style:--ratio={s.h / s.w} style:--pw={s.w}>
				<div class="draw"></div>
				<div class="textLayer"></div>
				{#each links[i] ?? [] as l, n (n)}
					{#if l.href}<a style={l.box} href={l.href} title={l.label} aria-label={l.label} {...isExternal(l.href) ? { target: '_blank', rel: 'noopener noreferrer' } : {}}></a>
					{:else}<button type="button" style={l.box} aria-label={l.label} onclick={() => jump(l.dest)}></button>{/if}
				{/each}
				{#if failed[i]}<p>Page {i + 1} can’t be shown.</p>{/if}
			</div>
		{/each}
	</div>
{:else if password}
	<form class="mid" onsubmit={unlock}>
		<label for="pdf-password"><strong>This PDF needs a password</strong></label>
		<!-- svelte-ignore a11y_autofocus -->
		<input id="pdf-password" type="password" autocomplete="off" autofocus bind:value={secret} aria-describedby={password.wrong ? 'pdf-wrong' : undefined} />
		{#if password.wrong}<p id="pdf-wrong" class="wrong" role="alert">That password is wrong.</p>{/if}
		<Btn primary type="submit" disabled={!secret}>Open</Btn>
	</form>
{:else}<div class="mid"><Spinner size={26} label="Opening {name}" /></div>{/if}

<style>
	.column {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 10px;
		width: max-content;
		min-width: 100%;
		padding: 10px 8px;
	}
	.page {
		position: relative;
		flex: none;
		/* What PDF.js calls the scale of a page. */
		--total-scale-factor: calc(var(--w) * var(--z, 1) / var(--pw));
		--scale-round-x: 1px;
		--scale-round-y: 1px;
		width: calc(var(--w) * var(--z, 1) * 1px);
		height: calc(var(--w) * var(--z, 1) * var(--ratio) * 1px);
		background: #fff;
		box-shadow: 0 0 0 0.5px var(--line);
		contain: strict;
	}
	.page > p {
		position: absolute;
		inset: 45% 0 auto;
		color: #66666c;
		text-align: center;
	}
	.draw :global(canvas) {
		display: block;
		width: 100%;
		height: 100%;
	}
	.draw {
		position: absolute;
		inset: 0;
	}
	a,
	.page > button {
		position: absolute;
		z-index: 2;
		padding: 0;
		border: 0;
		border-radius: 2px;
		background: none;
	}
	@media (hover: hover) {
		a:hover,
		.page > button:hover {
			background: rgba(0, 96, 199, 0.14);
		}
	}
	.mid {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 14px;
		min-height: 100%;
		padding: 24px;
		text-align: center;
	}
	input {
		width: min(280px, 100%);
		height: 44px;
		padding: 0 14px;
		border: 0.5px solid var(--line);
		border-radius: 12px;
		background: var(--cell);
		font-size: 16px;
	}
	.wrong {
		color: var(--red);
	}
	/* From PDF.js's own viewer: clear text over the picture, to select and copy. */
	.textLayer {
		position: absolute;
		inset: 0;
		z-index: 1;
		overflow: clip;
		line-height: 1;
		text-align: initial;
		text-size-adjust: none;
		-webkit-text-size-adjust: none;
		forced-color-adjust: none;
		transform-origin: 0 0;
		color-scheme: only light;
		--min-font-size: 1;
		--text-scale-factor: calc(var(--total-scale-factor) * var(--min-font-size));
		--min-font-size-inv: calc(1 / var(--min-font-size));
	}
	.textLayer:global([data-main-rotation='90']) {
		transform: rotate(90deg) translateY(-100%);
	}
	.textLayer:global([data-main-rotation='180']) {
		transform: rotate(180deg) translate(-100%, -100%);
	}
	.textLayer:global([data-main-rotation='270']) {
		transform: rotate(270deg) translateX(-100%);
	}
	.textLayer :global(:is(span, br)) {
		position: absolute;
		color: transparent;
		white-space: pre;
		cursor: text;
		transform-origin: 0% 0%;
	}
	.textLayer > :global(:not(.markedContent)),
	.textLayer :global(.markedContent span:not(.markedContent)) {
		--font-height: 0;
		--scale-x: 1;
		--rotate: 0deg;
		font-size: calc(var(--text-scale-factor) * var(--font-height));
		transform: rotate(var(--rotate)) scaleX(var(--scale-x)) scale(var(--min-font-size-inv));
	}
	.textLayer :global(.markedContent) {
		display: contents;
	}
	.textLayer :global(::selection) {
		background: rgba(0, 96, 199, 0.3);
		color: transparent;
	}
</style>
