<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import type { Tone } from '#lib/format.ts';
	import { setParam, to } from '#lib/nav.ts';
	import Act from './Act.svelte';
	import { shell } from './shell.svelte';

	interface Props {
		title: string;
		subtitle?: string;
		/** The color of a subtitle that says a status. */
		tone?: Tone;
		/** The page above this one, as an app path. */
		back?: string;
		/** A record's page: its title is in the content, so no large title here. */
		inline?: boolean;
		/** The content opens with the same title, so the bar waits until it is gone. */
		late?: boolean;
		/** Filters: in the toolbar on the Mac, under the title elsewhere. */
		controls?: Snippet;
		actions?: Snippet;
		/** The main actions, as <Btn>, the first one primary: at the bottom near the thumb
		 * on a phone, in place of the tab bar, and in the toolbar elsewhere. */
		main?: Snippet;
		/** Of no use since the redesign: every page has the same margins. */
		flush?: boolean;
		/** Diffs and code: as wide as the window, with the usual spacing. */
		wide?: boolean;
		/** Second pane for the record that `sel` in the address names: an inspector on
		 * the Mac, which can be closed, the detail pane on a tablet, and nothing on a
		 * phone, where the row opens its own page. */
		side?: Snippet;
		sideOpen?: boolean;
		/** Extra facts beside a chat, on both wide layouts. */
		inspector?: Snippet;
		inspectorOpen?: boolean;
		/** Sits beside another page that already has the sidebar button. */
		nested?: boolean;
		/** More of the subtitle, on the Mac. */
		status?: string;
		/** Floats over the end of the content, such as a composer. */
		bottom?: Snippet;
		scroller?: HTMLElement;
		children: Snippet;
	}
	let {
		title,
		subtitle,
		tone,
		back,
		inline,
		late,
		controls,
		actions,
		main,
		wide,
		side,
		sideOpen = false,
		inspector,
		inspectorOpen = false,
		nested,
		status,
		bottom,
		scroller = $bindable(),
		children
	}: Props = $props();

	const split = $derived(device.pad && !!side);
	const sidebarButton = $derived(shell.narrow && !device.phone && !nested);
	let scrolled = $state(false);
	let dock = $state(0);
	let top = $state(0);
	const atBottom = $derived(device.phone && !!main);
	// On the Mac the title is the page's own heading, with room for more under it.
	const under = $derived(device.mac ? [subtitle, status?.trim()].filter(Boolean).join(', ') : subtitle);
	$effect(() => {
		if (!atBottom) return;
		untrack(() => shell.docked++);
		return () => void shell.docked--;
	});

	// iOS scrolls only the page itself up on a tap at its top, and here the content
	// scrolls inside the page.
	function toTop(ev: MouseEvent) {
		if (device.mac || (ev.target as Element).closest('a, button, input, select, [role="button"]')) return;
		scroller?.scrollTo({ top: 0, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
	}

	// Back returns to the list as it was, filters and scroll included, when that
	// is where the person came from.
	function goBack(ev: MouseEvent) {
		if (ev.metaKey || ev.ctrlKey || ev.shiftKey || (shell.previous !== back && shell.previousURL !== back)) return;
		ev.preventDefault();
		history.back();
	}

	// On a tablet the detail pane is always there, so nothing closes it.
	const closes = $derived(device.mac && !!side && sideOpen);
	let pane = $state<HTMLElement>();
	async function closeSide() {
		const inside = pane?.contains(document.activeElement);
		const row = scroller?.querySelector<HTMLElement>('a[aria-current="true"]');
		await setParam('sel', undefined);
		// The arrow keys go on from the row that was open.
		if (inside) row?.focus();
	}
	function key(ev: KeyboardEvent) {
		if (!closes || ev.key !== 'Escape' || ev.defaultPrevented || ev.isComposing) return;
		// What is open over the page, or a field that somebody types in, comes first.
		if (document.querySelector('dialog[open], [popover]:not([popover="manual"]):popover-open') || (ev.target as Element).closest?.('input, textarea, select, [contenteditable]')) return;
		void closeSide();
	}
</script>

<svelte:window onkeydown={key} />

<svelte:head><title>{title}, Grok Work</title></svelte:head>

<div class={['page', { split }]}>
	<div class={['main', { docked: !!bottom || atBottom }]} style:--dock-h="{dock}px" style:--bar-h="{top}px">
		<!-- A shortcut for a finger: a keyboard has Home for it. -->
		<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
		<header class={['bar', { scrolled, inline, late }]} bind:offsetHeight={top} onclick={toTop}>
			{#if back !== undefined || sidebarButton}
				<div class="lead">
					{#if sidebarButton}<Act icon="panel" label="Show sidebar" quiet onclick={() => (shell.sidebar = true)} />{/if}
					{#if back !== undefined}<Act icon="back" label="Back" quiet href={to(back)} onclick={goBack} />{/if}
				</div>
			{/if}
			{#if device.mac}
				<div class="name">
					{#if late && !scrolled}<div class="trunc bar-sub">{under}</div>
					{:else}
						<svelte:element this={late ? 'div' : 'h1'} class="trunc bar-title">{title}</svelte:element>
						{#if under && !late}<div class={['trunc bar-sub', tone]}>{under}</div>{/if}
					{/if}
				</div>
				{@render controls?.()}
			{:else if inline && !late}
				<div class={['name', { capsule: subtitle }]}>
					<h1 class="trunc bar-title">{title}</h1>
					{#if subtitle}<div class={['trunc bar-sub', tone]}>{subtitle}</div>{/if}
				</div>
			{:else}
				<div class="name" aria-hidden="true">
					{#if scrolled}<div class="trunc bar-title">{title}</div>{:else if late && subtitle}<div class="trunc bar-sub">{subtitle}</div>{/if}
				</div>
			{/if}
			{#if actions || (main && !device.phone)}
				<div class="acts">{@render actions?.()}{#if main && !device.phone}<div class="cta">{@render main()}</div>{/if}</div>
			{/if}
		</header>
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div class="scroll" bind:this={scroller} onscroll={(ev) => (scrolled = ev.currentTarget.scrollTop > (inline ? 24 : 44))} tabindex="-1">
			<div class={['content', { wide, inline }]}>
				{#if !device.mac && !inline}
					<div class="big"><h1>{title}</h1>{#if subtitle}<div class={['big-sub', tone]}>{subtitle}</div>{/if}</div>
				{/if}
				{#if !device.mac && controls}<div class="controls">{@render controls()}</div>{/if}
				{@render children()}
			</div>
		</div>
		{#if bottom || atBottom}
			<div class="bottom" bind:offsetHeight={dock}>
				{@render bottom?.()}
				{#if atBottom}<div class="thumb">{@render main?.()}</div>{/if}
			</div>
		{/if}
	</div>
	{#if side && !device.phone && (split || sideOpen)}
		<aside bind:this={pane} class={{ closes }} aria-label="Details">
			{#if closes}<div class="close"><Act icon="close" label="Close" quiet onclick={closeSide} /></div>{/if}
			{@render side()}
		</aside>
	{/if}
	{#if inspector && !device.phone && inspectorOpen}
		<aside class="insp" aria-label="Details">{@render inspector()}</aside>
	{/if}
</div>

<style>
	.page {
		display: flex;
		height: 100%;
		min-width: 0;
	}
	.main {
		position: relative;
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
	}
	.scroll {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
		outline: 0;
	}
	/* Buttons float over the content, and it fades out under them. */
	.bar {
		position: absolute;
		inset: 0 0 auto;
		z-index: 4;
		/* Equal sides keep the title in the middle of the screen, whatever buttons
		   there are. A long title takes the free space before it is cut. */
		display: grid;
		grid-template-columns: 1fr minmax(0, auto) 1fr;
		align-items: center;
		gap: 10px;
		min-height: calc(60px + var(--safe-t));
		padding: calc(8px + var(--safe-t)) 16px 8px;
		pointer-events: none;
	}
	.bar::before {
		content: '';
		position: absolute;
		inset: 0 0 -24px;
		z-index: -1;
		background: linear-gradient(var(--bg) 40%, transparent);
		opacity: 0;
		transition: opacity 0.15s;
	}
	.bar:is(.scrolled, .inline)::before {
		opacity: 1;
	}
	/* What is under it has faded out, so a tap means the bar. */
	.bar:is(.scrolled, .inline) {
		pointer-events: auto;
	}
	.bar > :global(*) {
		pointer-events: auto;
	}
	.lead,
	.acts {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.lead {
		grid-area: 1 / 1;
		justify-self: start;
	}
	.acts {
		position: relative;
		grid-area: 1 / 3;
		justify-self: end;
		gap: 0;
	}
	/* One capsule for all of them. It is drawn behind, because a menu inside an element
	   with a backdrop filter loses its own. */
	.acts:has(> :global(*))::before {
		content: '';
		position: absolute;
		inset: 0;
		z-index: -1;
		border-radius: 22px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
	}
	.acts :global(:is(.act, .btn)) {
		background: none;
		-webkit-backdrop-filter: none;
		backdrop-filter: none;
		box-shadow: none;
		color: var(--ink);
	}
	.cta {
		display: contents;
	}
	.name {
		grid-area: 1 / 2;
		min-width: 0;
		text-align: center;
	}
	.capsule {
		min-height: 44px;
		padding: 4px 18px;
		border-radius: 22px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
	}
	.bar-title {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	.bar-sub {
		font-size: 15px;
		line-height: 20px;
		color: var(--sec);
	}
	.capsule .bar-sub {
		font-size: 13px;
		line-height: 16px;
	}
	.active {
		color: var(--run);
	}
	.good {
		color: var(--ok);
	}
	.warning {
		color: var(--wait);
	}
	.bad {
		color: var(--stop);
	}
	.content {
		--bleed: var(--gutter);
		display: flex;
		flex-direction: column;
		gap: 26px;
		padding: calc(68px + var(--safe-t)) var(--gutter) calc(112px + var(--safe-b));
	}
	.docked .content {
		padding-bottom: calc(var(--dock-h) + 20px);
	}
	.big h1 {
		font-size: 34px;
		line-height: 41px;
		font-weight: 700;
		letter-spacing: -0.02em;
		overflow-wrap: anywhere;
	}
	.big-sub {
		font-size: 15px;
		line-height: 20px;
		color: var(--sec);
	}
	.controls {
		display: flex;
		align-items: center;
		gap: 8px;
		margin: -14px calc(-1 * var(--gutter)) 0;
		padding: 3px var(--gutter);
		overflow-x: auto;
		scrollbar-width: none;
	}
	.controls > :global(.seg) {
		flex: 1;
	}
	.bottom {
		position: absolute;
		inset: auto 0 0;
		z-index: 4;
		pointer-events: none;
	}
	.bottom::before {
		content: '';
		position: absolute;
		inset: -36px 0 0;
		z-index: -1;
		background: linear-gradient(transparent, var(--bg) 65%);
	}
	.bottom > :global(*) {
		pointer-events: auto;
	}
	.thumb {
		display: flex;
		gap: 10px;
		padding: 0 16px max(20px, calc(var(--safe-b) - 4px));
	}
	.thumb > :global(.btn) {
		min-width: 0;
		min-height: 50px;
		padding: 0 18px;
		white-space: nowrap;
		border-radius: 25px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
		font-size: 17px;
	}
	.thumb > :global(.btn.primary) {
		flex: 1;
		background: var(--tint);
	}
	.thumb > :global(.btn.icon-only) {
		order: 2;
		flex: none;
		width: 50px;
		min-width: 50px;
		padding: 0;
	}

	:global([data-ui='pad']) .bar {
		padding-inline: 24px 20px;
	}
	:global([data-ui='pad']) .acts > :global(*) {
		order: 2;
	}
	:global([data-ui='pad']) .cta > :global(.btn) {
		order: 1;
	}
	:global([data-ui='pad']) .cta > :global(.btn.primary) {
		order: 3;
		background: var(--tint);
		color: var(--inv);
	}
	:global([data-ui='pad']) .content {
		--gutter: 36px;
		max-width: 960px;
		padding-bottom: 48px;
	}
	:global([data-ui='pad']) .content:not(.inline) {
		padding-top: calc(28px + var(--safe-t));
	}
	/* A narrow list has no room for the title beside its main buttons. */
	:global([data-ui='pad']) .split .bar:has(.cta) + .scroll .content,
	:global([data-ui='pad']) .bar:has(.lead) + .scroll .content {
		padding-top: calc(72px + var(--safe-t));
	}
	:global([data-ui='pad']) .docked .content {
		padding-bottom: calc(var(--dock-h) + 20px);
	}
	:global([data-ui]) .content.wide {
		max-width: none;
	}
	.split .main {
		flex: 0 0 340px;
		border-right: 1px solid var(--line);
	}
	.split .content {
		--gutter: 20px;
	}
	aside {
		min-width: 0;
		overflow-y: auto;
	}
	/* It stays in the corner while the pane scrolls, and takes no height. */
	.close {
		position: sticky;
		top: -6px;
		z-index: 3;
		display: flex;
		justify-content: flex-end;
		height: 0;
		margin: -6px -8px 6px 0;
	}
	.closes :global(.record-title) {
		padding-right: 36px;
	}
	.split aside {
		flex: 1;
		padding: calc(28px + var(--safe-t)) 24px 48px 28px;
	}
	@media (max-width: 999px) {
		.split .main {
			flex-basis: 300px;
		}
	}
	.insp {
		flex: 0 0 300px;
		padding: calc(24px + var(--safe-t)) 20px 40px;
		border-left: 1px solid var(--line);
	}
	@media (max-width: 1239px) {
		:global([data-ui='pad']) .page {
			position: relative;
		}
		:global([data-ui='pad']) .insp {
			position: absolute;
			inset: calc(64px + var(--safe-t)) 12px 12px auto;
			width: 320px;
			z-index: 5;
			padding: 20px;
			border: 0;
			border-radius: 32px;
			background: var(--menu);
			-webkit-backdrop-filter: var(--blur);
			backdrop-filter: var(--blur);
			box-shadow: var(--lift);
		}
	}

	:global([data-ui='mac']) .bar {
		display: flex;
		min-height: 0;
		padding: 18px 28px 8px;
		align-items: flex-start;
	}
	:global([data-ui='mac']) .bar::before {
		background: linear-gradient(var(--bg) calc(100% - 24px), transparent);
	}
	:global([data-ui='mac']) .name {
		flex: 1;
		text-align: left;
	}
	:global([data-ui='mac']) .bar-title {
		font-size: 28px;
		line-height: 36px;
		font-weight: 700;
		letter-spacing: -0.02em;
	}
	:global([data-ui='mac']) .bar-sub {
		font-size: 13px;
		line-height: 18px;
	}
	:global([data-ui='mac']) .inline .bar-title {
		font-size: 20px;
		line-height: 26px;
		letter-spacing: -0.01em;
	}
	:global([data-ui='mac']) .late .bar-title {
		font-size: 14px;
		line-height: 36px;
	}
	:global([data-ui='mac']) .late .bar-sub {
		padding-left: 4px;
		font-size: 14px;
		line-height: 36px;
	}
	:global([data-ui='mac']) .acts {
		gap: 10px;
	}
	:global([data-ui='mac']) .acts::before {
		content: none;
	}
	:global([data-ui='mac']) .bar > :global(.btn:not(.primary)),
	:global([data-ui='mac']) .acts :global(:is(.act, .btn)) {
		min-height: 36px;
		border-radius: 18px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
	}
	:global([data-ui='mac']) .acts :global(:is(.act, .btn).icon-only) {
		width: 36px;
	}
	:global([data-ui='mac']) .acts :global(:is(.act, .btn).primary) {
		background: var(--tint);
		color: var(--inv);
	}
	:global([data-ui='mac']) .acts :global(:is(.act, .btn).danger) {
		color: var(--stop);
	}
	/* The main one is the last on the right, and the menu is before it. */
	:global([data-ui='mac']) .acts > :global(*) {
		order: 2;
	}
	:global([data-ui='mac']) .cta > :global(.btn) {
		order: 1;
	}
	:global([data-ui='mac']) .cta > :global(.btn.primary) {
		order: 3;
	}
	:global([data-ui='mac']) .content {
		--bleed: 0px;
		gap: 28px;
		max-width: 1280px;
		padding: calc(var(--bar-h) + 10px) 28px 40px;
	}
	:global([data-ui='mac']) .docked .content {
		padding-bottom: calc(var(--dock-h) + 20px);
	}
	:global([data-ui='mac']) .insp {
		padding: 22px 24px 40px;
	}
	:global([data-ui='mac']) aside:not(.insp) {
		flex: 0 0 400px;
		padding: 22px 24px 40px;
		border-left: 1px solid var(--line);
		background: var(--bg);
	}
	/* No room for a third column: the inspector slides over the table. */
	@media (max-width: 1180px) {
		:global([data-ui='mac']) .page {
			position: relative;
		}
		:global([data-ui='mac']) aside {
			position: absolute;
			inset: 64px 0 0 auto;
			width: 380px;
			z-index: 5;
			background: var(--bg);
			box-shadow: -8px 0 24px rgba(0, 0, 0, 0.12);
		}
	}
	@media print {
		.bar {
			display: none;
		}
	}
</style>
