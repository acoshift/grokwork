<script lang="ts">
	import { untrack } from 'svelte';
	import { ApiError } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { bytes } from '#lib/format.ts';
	import Btn from './Btn.svelte';
	import { homeScreen, saveAs } from './files';
	import Icon from './Icon.svelte';
	import { kindOf, type Kind } from './quick/kind';
	import Body from './quick/Body.svelte';
	import { Bar } from './quick/zoom.svelte';
	import { quick, type QuickFile } from './quicklook.svelte';
	import Spinner from './Spinner.svelte';
	// One file over the page, as on iOS. Files come from agents and from other people, so
	// their bytes only ever go to something that cannot run them: an <img>, a player, text,
	// or the PDF page drawing.

	/** Bigger files ask first. */
	const ASK = 20 * 1024 * 1024;
	/** A bigger SVG is not turned into an address. */
	const SVG_MAX = 8 * 1024 * 1024;

	let dialog: HTMLDialogElement;
	let stage = $state<HTMLElement>();
	const file = $derived<QuickFile | undefined>(quick.open ? quick.files[quick.at] : undefined);
	const many = $derived(quick.files.length);

	type Shown = { kind: Kind; blob: Blob; src?: string };
	let shown = $state.raw<Shown>();
	let asking = $state(false);
	let error = $state('');
	let got = $state(0);
	const bar = new Bar();
	let stop: AbortController | undefined;

	$effect(() => {
		if (!quick.open) return;
		dialog.showModal();
		tabbed = false;
		return () => {
			dialog.close();
			quick.closed();
		};
	});

	$effect(() => {
		const f = file;
		if (!f) return;
		// What loading reads and writes must not start it again.
		untrack(() => {
			asking = (f.size ?? 0) > ASK;
			if (!asking) void load(f);
		});
		return () => untrack(clear);
	});
	function clear() {
		stop?.abort();
		if (shown?.src?.startsWith('blob:')) URL.revokeObjectURL(shown.src);
		shown = undefined;
		error = '';
		got = 0;
		bar.reset();
	}

	async function load(f: QuickFile) {
		clear();
		asking = false;
		const mine = (stop = new AbortController());
		try {
			const blob = await f.load(mine.signal, (n) => !mine.signal.aborted && (got = n));
			const kind = await kindOf(f.name, blob);
			const src = await address(kind, blob);
			if (!mine.signal.aborted) shown = { kind, blob, src };
			else if (src?.startsWith('blob:')) URL.revokeObjectURL(src);
		} catch (err) {
			if (!mine.signal.aborted) error = err instanceof ApiError ? err.message : 'The file could not be loaded. Check your connection and try again.';
		}
	}

	/** An address for an <img> or a player. It can be opened in a tab of its own, and a
	 * blob's tab would belong to this site. So a blob gets a type that runs nothing, and an
	 * SVG, which can carry a script, is a data address: browsers give those no site. */
	async function address(kind: Kind, blob: Blob): Promise<string | undefined> {
		if ('type' in kind) return URL.createObjectURL(new Blob([blob], { type: kind.type }));
		if (kind.is !== 'svg' || blob.size > SVG_MAX) return;
		return new Promise((resolve, reject) => {
			const r = new FileReader();
			r.onload = () => resolve(r.result as string);
			r.onerror = () => reject(new Error('The file could not be read.'));
			r.readAsDataURL(new Blob([blob], { type: 'image/svg+xml' }));
		});
	}

	/** A player can fail after the next file is already here, so this names the one it means. */
	const cannot = (blob: Blob, why: string) => shown?.blob === blob && (shown = { ...shown, kind: { is: 'other', why } });

	async function save() {
		const f = file!;
		if (shown || homeScreen || !f.url) {
			const blob = shown?.blob ?? (await f.load(new AbortController().signal, () => {}));
			return saveAs(blob, blob instanceof File ? blob.name : f.name);
		}
		const a = document.createElement('a');
		a.href = f.url;
		a.download = f.name;
		a.click();
	}

	// The file has the focus from the start, so its ring waits until somebody uses Tab.
	let tabbed = $state(false);
	function key(ev: KeyboardEvent) {
		if (ev.key === 'Tab') tabbed = true;
		if (ev.metaKey || ev.ctrlKey || ev.altKey || (ev.target as Element).closest('input, audio, video')) return;
		const wide = stage && stage.scrollWidth > stage.clientWidth + 1;
		// The arrows move a wide table or a zoomed page first.
		if (ev.key === 'ArrowLeft' && !wide) quick.step(-1);
		else if (ev.key === 'ArrowRight' && !wide) quick.step(1);
		else if (ev.key === '+' || ev.key === '=') bar.zoom?.in();
		else if (ev.key === '-') bar.zoom?.out();
		else if (ev.key === '0') bar.zoom?.to(1);
		else return;
		ev.preventDefault();
	}
</script>

<dialog
	bind:this={dialog}
	aria-label={file?.name}
	onkeydown={key}
	oncancel={(ev) => {
		if (ev.target !== dialog) return;
		ev.preventDefault();
		quick.close();
	}}
	onclose={(ev) => ev.target === dialog && quick.close()}
	onclick={(ev) => ev.target === dialog && quick.close()}
>
	{#if file}
		<div class={['sheet', shown?.kind.is]}>
			<header>
				<button type="button" class="tool glass" aria-label="Close" title="Close" onclick={quick.close}><Icon name="close" size={18} weight={2.2} /></button>
				<div class="name">
					<h2 class="trunc">{file.name}</h2>
					<p class="sec small nums">{bytes(file.size ?? shown?.blob.size)}</p>
				</div>
				<span class="save"><Btn icon={homeScreen ? 'share' : 'download'} label={homeScreen ? 'Share or save' : 'Download'} onclick={save} /></span>
			</header>
			{#key file}
				<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_autofocus -->
				<div class={['stage', shown?.kind.is, { ring: tabbed }]} bind:this={stage} tabindex="0" autofocus role="region" aria-label="Contents of {file.name}">
					{#if error}
						<div class="mid"><p>{error}</p><Btn onclick={() => load(file)}>Try again</Btn></div>
					{:else if asking}
						<div class="mid"><p>This file is large: {bytes(file.size)}.</p><Btn primary onclick={() => void load(file)}>Show it</Btn></div>
					{:else if !shown}
						<div class="mid" role="status">
							<Spinner size={26} />
							{#if got && file.size && file.size > 1e6}<p class="sec small nums">{bytes(got)} of {bytes(file.size)}</p>{/if}
						</div>
					{:else if stage}
						{#key shown}{#if shown}<Body {...shown} name={file.name} {stage} {bar} {cannot} {save} />{/if}{/key}
					{/if}
				</div>
			{/key}
			{#if many > 1 || bar.zoom}
				<footer>
					{#if many > 1}
						<div class="glass set">
							<button type="button" class="tool" aria-label="Previous file" title="Previous file" disabled={quick.at === 0} onclick={() => quick.step(-1)}><Icon name="back" size={20} /></button>
							<span class="nums" aria-live="polite">{quick.at + 1} of {many}</span>
							<button type="button" class="tool" aria-label="Next file" title="Next file" disabled={quick.at === many - 1} onclick={() => quick.step(1)}><Icon name="chev" size={20} /></button>
						</div>
					{/if}
					{#if bar.zoom}
						<div class="glass set">
							{const zoom = $derived(bar.zoom)}
							<button type="button" class="tool" aria-label="Zoom out" title="Zoom out" disabled={zoom.z <= 1} onclick={zoom.out}><Icon name="minus" size={18} /></button>
							{#if bar.pages}
								<label class="nums">
									<span class="word">Page</span>
									<input
										inputmode="numeric"
										aria-label="Page, of {bar.pages}"
										value={bar.page}
										style:width="{String(bar.pages).length + 2}ch"
										onfocus={(ev) => ev.currentTarget.select()}
										onchange={(ev) => {
											const n = parseInt(ev.currentTarget.value);
											if (n > 0) bar.go?.(Math.min(n, bar.pages));
											ev.currentTarget.value = String(bar.page);
										}}
									/>
									of {bar.pages}
								</label>
							{:else}<button type="button" class="tool pct nums" aria-label="Fit to the screen" title="Fit to the screen" onclick={() => zoom.to(1)}>{Math.round(zoom.z * 100)}%</button>{/if}
							<button type="button" class="tool" aria-label="Zoom in" title="Zoom in" disabled={zoom.z >= zoom.max} onclick={zoom.in}><Icon name="plus" size={18} /></button>
						</div>
					{/if}
				</footer>
			{:else if device.phone}<div class="end"></div>{/if}
		</div>
	{/if}
</dialog>

<style>
	dialog {
		width: 100%;
		max-width: none;
		height: 100dvh;
		max-height: none;
		margin: 0;
		padding: 0;
		border: 0;
		background: var(--bg);
		color: var(--ink);
		overflow: hidden;
		/* A pinch zooms the file, and never the app around it. */
		touch-action: pan-x pan-y;
	}
	dialog[open] {
		animation: up 0.25s cubic-bezier(0.2, 0.8, 0.2, 1);
	}
	dialog::backdrop {
		background: rgba(0, 0, 0, 0.35);
	}
	@keyframes up {
		from {
			translate: 0 30%;
			opacity: 0;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		dialog[open] {
			animation: none;
		}
	}
	.sheet {
		display: flex;
		flex-direction: column;
		height: 100%;
	}
	header,
	footer {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 8px max(16px, env(safe-area-inset-right, 0px)) 6px max(16px, env(safe-area-inset-left, 0px));
	}
	header {
		padding-top: calc(6px + var(--safe-t));
	}
	footer {
		justify-content: center;
		padding-bottom: max(10px, calc(var(--safe-b) - 6px));
	}
	.end {
		height: var(--safe-b);
	}
	.name {
		flex: 1;
		min-width: 0;
		text-align: center;
	}
	h2 {
		font-size: 16px;
		font-weight: 600;
	}
	.tool,
	.save :global(.btn) {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 44px;
		height: 44px;
		padding: 0;
		border: 0;
		border-radius: 99px;
		color: var(--ink);
	}
	.tool:not(.glass) {
		background: none;
	}
	.save :global(.btn) {
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
	}
	.tool:disabled {
		opacity: 0.3;
	}
	.stage {
		flex: 1;
		min-height: 0;
		overflow: auto;
		overflow-anchor: none;
		overscroll-behavior: contain;
		-webkit-overflow-scrolling: touch;
		outline: none;
	}
	.ring:focus-visible {
		box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--run) 65%, transparent);
	}
	/* The bars have the color of what they belong to, so there is no line between them. */
	.pdf,
	.image,
	.svg {
		background: var(--fill);
	}
	.mid {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 16px;
		min-height: 100%;
		padding: 24px;
		text-align: center;
	}
	.set {
		display: flex;
		align-items: center;
		gap: 2px;
		border-radius: 99px;
		font-size: 15px;
		white-space: nowrap;
	}
	label {
		display: flex;
		align-items: center;
		gap: 6px;
		white-space: nowrap;
	}
	input {
		height: 34px;
		padding: 0 4px;
		border: 0;
		border-radius: 8px;
		background: var(--fill);
		font-size: 16px;
		text-align: center;
	}
	.pct {
		min-width: 62px;
	}
	:global([data-ui='pad']) dialog {
		width: calc(100% - 64px);
		max-width: 1100px;
		height: calc(100dvh - 56px - var(--safe-t) - var(--safe-b));
		margin: auto;
		border-radius: 32px;
		box-shadow: 0 10px 50px rgba(0, 0, 0, 0.3);
	}
	:global([data-ui='pad']) header {
		padding-top: 6px;
	}
	:global([data-ui='mac']) dialog {
		width: min(1080px, calc(100% - 80px));
		height: calc(100dvh - 72px);
		margin: auto;
		border-radius: 26px;
		box-shadow:
			0 0 0 0.5px var(--line),
			0 20px 60px rgba(0, 0, 0, 0.35);
	}
	:global([data-ui='mac']) dialog[open] {
		animation-duration: 0.15s;
	}
	:global([data-ui='mac']) header,
	:global([data-ui='mac']) footer {
		padding: 8px 14px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 14px;
	}
	:global([data-ui='mac']) .tool,
	:global([data-ui='mac']) .save :global(.btn) {
		min-width: 34px;
		height: 34px;
		border-radius: 17px;
	}
	:global([data-ui='mac']) .pct {
		min-width: 52px;
	}
	:global([data-ui='mac']) .set {
		font-size: 12px;
	}
	:global([data-ui='mac']) input {
		height: 24px;
		border-radius: 5px;
		font-size: 12px;
	}
	@media (hover: hover) {
		.tool:not(:disabled):hover {
			background: var(--fill);
		}
	}
</style>
