<script lang="ts">
	import type { Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import { to } from '#lib/nav.ts';
	import Act from './Act.svelte';
	import { shell } from './shell.svelte';

	interface Props {
		title: string;
		subtitle?: string;
		/** The page above this one, as an app path. */
		back?: string;
		/** A record's page: its title is in the content, so no large title here. */
		inline?: boolean;
		/** The content opens with the same title, so the bar waits until it is gone. */
		late?: boolean;
		/** Filters: in the toolbar on the Mac, under the title elsewhere. */
		controls?: Snippet;
		actions?: Snippet;
		/** Edge to edge: tables and code bring their own spacing. */
		flush?: boolean;
		/** Diffs and code: as wide as the window, with the usual spacing. */
		wide?: boolean;
		/** Second pane: an inspector on the Mac, the detail pane on a tablet, and
		 * nothing on a phone, where the row opens its own page. */
		side?: Snippet;
		sideOpen?: boolean;
		/** Extra facts beside a chat, on both wide layouts. */
		inspector?: Snippet;
		inspectorOpen?: boolean;
		/** Sits beside another page that already has the sidebar button. */
		nested?: boolean;
		/** Mac status bar. */
		status?: string;
		/** Pinned under the content. */
		bottom?: Snippet;
		scroller?: HTMLElement;
		children: Snippet;
	}
	let {
		title,
		subtitle,
		back,
		inline,
		late,
		controls,
		actions,
		flush,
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
</script>

<svelte:head><title>{title} · Grok Work</title></svelte:head>

<div class={['page', { split }]}>
	<div class={['main', { 'has-bottom': !!bottom }]}>
		<!-- A shortcut for a finger: a keyboard has Home for it. -->
		<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
		<header class={['bar', { scrolled: scrolled || (inline && !late) }]} onclick={toTop}>
			{#if back !== undefined || sidebarButton}
				<div class="lead">
					{#if sidebarButton}<Act icon="panel" label="Show sidebar" quiet onclick={() => (shell.sidebar = true)} />{/if}
					{#if back !== undefined}<Act icon="back" label="Back" quiet href={to(back)} onclick={goBack} />{/if}
				</div>
			{/if}
			<div class="name" aria-hidden={!device.mac && !inline ? 'true' : undefined}>
				<svelte:element this={device.mac || inline ? 'h1' : 'div'} class="trunc bar-title">{title}</svelte:element>
				{#if subtitle}<div class="trunc bar-sub">{subtitle}</div>{/if}
			</div>
			{#if device.mac}{@render controls?.()}{/if}
			{#if actions}<div class="acts">{@render actions()}</div>{/if}
		</header>
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div class="scroll" bind:this={scroller} onscroll={(ev) => (scrolled = ev.currentTarget.scrollTop > (inline ? 8 : 44))} tabindex="-1">
			<div class={['content', { flush, wide }]}>
				{#if !device.mac && !inline}
					<div class="big"><h1>{title}</h1>{#if subtitle}<div class="big-sub">{subtitle}</div>{/if}</div>
				{/if}
				{#if !device.mac && controls}<div class="controls">{@render controls()}</div>{/if}
				{@render children()}
			</div>
		</div>
		{#if bottom}<div class="bottom">{@render bottom()}</div>{/if}
		{#if device.mac && status}<footer>{status}</footer>{/if}
	</div>
	{#if side && !device.phone && (split || sideOpen)}
		<aside aria-label="Details">{@render side()}</aside>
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
	/* iOS and iPadOS: buttons float over the content and it fades out under them. */
	.bar {
		position: absolute;
		inset: 0 0 auto;
		z-index: 4;
		/* Equal sides keep the title in the middle of the screen, whatever buttons
		   there are. A long title takes the free space before it is cut. */
		display: grid;
		grid-template-columns: 1fr minmax(0, auto) 1fr;
		align-items: center;
		gap: 8px;
		padding: calc(10px + var(--safe-t)) 16px 10px;
		pointer-events: none;
	}
	.bar::before {
		content: '';
		position: absolute;
		inset: 0 0 -18px;
		z-index: -1;
		background: linear-gradient(var(--bg) 60%, transparent);
		opacity: 0;
		transition: opacity 0.15s;
	}
	.bar.scrolled::before {
		opacity: 1;
	}
	/* What is under it has faded out, so a tap means the bar. */
	.bar.scrolled {
		pointer-events: auto;
	}
	.bar > :global(*) {
		pointer-events: auto;
	}
	.lead,
	.acts {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.lead {
		grid-area: 1 / 1;
		justify-self: start;
	}
	.acts {
		grid-area: 1 / 3;
		justify-self: end;
	}
	.name {
		grid-area: 1 / 2;
		flex: 1;
		min-width: 0;
		text-align: center;
		line-height: 1.2;
		opacity: 0;
		transition: opacity 0.15s;
	}
	.scrolled .name {
		opacity: 1;
	}
	.bar-title {
		font-size: 17px;
		font-weight: 600;
	}
	.bar-sub {
		font-size: 12px;
		color: var(--sec);
	}
	.content {
		display: flex;
		flex-direction: column;
		gap: 22px;
		padding: calc(70px + var(--safe-t)) 16px calc(112px + var(--safe-b));
	}
	.has-bottom .content {
		padding-bottom: 24px;
	}
	.big {
		padding: 0 4px;
	}
	.big h1 {
		font-size: 34px;
		line-height: 41px;
		font-weight: 700;
		letter-spacing: -0.01em;
		overflow-wrap: anywhere;
	}
	.big-sub {
		font-size: 15px;
		color: var(--sec);
	}
	.controls {
		display: flex;
		align-items: center;
		gap: 8px;
		margin: -8px -16px 0;
		padding: 3px 16px;
		overflow-x: auto;
		scrollbar-width: none;
	}

	:global([data-ui='pad']) .content {
		max-width: 900px;
		margin: 0 auto;
		padding-bottom: 40px;
	}
	:global([data-ui='pad']) .big h1 {
		font-size: 28px;
		line-height: 34px;
	}
	:global([data-ui]) .content.wide {
		max-width: none;
	}
	.split .main {
		flex: 0 0 336px;
	}
	.split aside {
		flex: 1;
		min-width: 0;
		overflow-y: auto;
		padding: calc(20px + var(--safe-t)) 20px 40px 8px;
	}
	@media (max-width: 999px) {
		.split .main {
			flex-basis: 300px;
		}
	}

	.insp {
		flex: 0 0 290px;
		min-width: 0;
		overflow-y: auto;
		padding: calc(70px + var(--safe-t)) 16px 40px 0;
	}
	@media (max-width: 1239px) {
		:global([data-ui='pad']) .page {
			position: relative;
		}
		:global([data-ui='pad']) .insp {
			position: absolute;
			inset: calc(64px + var(--safe-t)) 10px 10px auto;
			width: 300px;
			z-index: 5;
			padding: 16px;
			border-radius: 26px;
			background: var(--bg);
			box-shadow: var(--shadow);
		}
	}

	:global([data-ui='mac']) .bar {
		position: static;
		display: flex;
		flex: none;
		height: 52px;
		padding: 0 14px 0 18px;
		border-bottom: 0.5px solid var(--line);
		background: var(--bar);
	}
	:global([data-ui='mac']) .bar::before {
		display: none;
	}
	:global([data-ui='mac']) .name {
		opacity: 1;
		text-align: left;
	}
	:global([data-ui='mac']) .bar-title {
		font-size: 15px;
		line-height: 18px;
		font-weight: 700;
	}
	:global([data-ui='mac']) .bar-sub {
		font-size: 11px;
		line-height: 14px;
	}
	:global([data-ui='mac']) .content {
		gap: 22px;
		max-width: 1160px;
		padding: 18px 18px 32px;
	}
	:global([data-ui='mac']) .content.flush {
		max-width: none;
		padding: 0;
		gap: 0;
	}
	:global([data-ui='mac']) footer {
		flex: none;
		height: 26px;
		padding: 0 18px;
		border-top: 0.5px solid var(--line);
		background: var(--bar);
		font-size: 11px;
		line-height: 26px;
		color: var(--sec);
	}
	:global([data-ui='mac']) .insp {
		flex-basis: 264px;
	}
	:global([data-ui='mac']) aside:not(.insp) {
		flex-basis: 324px;
	}
	:global([data-ui='mac']) aside {
		min-width: 0;
		overflow-y: auto;
		padding: 16px;
		border-left: 0.5px solid var(--line);
		background: var(--pane);
	}
	/* No room for a third column: the inspector slides over the table. */
	@media (max-width: 1080px) {
		:global([data-ui='mac']) .page {
			position: relative;
		}
		:global([data-ui='mac']) aside {
			position: absolute;
			inset: 52px 0 0 auto;
			width: 324px;
			z-index: 3;
			box-shadow: -8px 0 24px rgba(0, 0, 0, 0.12);
		}
	}
	@media print {
		.bar {
			display: none;
		}
	}
</style>
