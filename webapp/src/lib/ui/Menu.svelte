<script module lang="ts">
	import { newTab } from '#lib/nav.ts';
	import type { ConfirmOptions } from './dialogs.svelte';
	import type { IconName } from './icons';

	export interface MenuItem {
		label: string;
		icon?: IconName;
		/** Small text at the end: a value or a shortcut. */
		note?: string;
		checked?: boolean;
		danger?: boolean;
		/** Starts a new group. */
		gap?: boolean;
		disabled?: boolean;
		href?: string;
		confirm?: ConfirmOptions;
		done?: string;
		onclick?: () => unknown;
	}
</script>

<script lang="ts">
	import { tick } from 'svelte';
	import Act from './Act.svelte';
	import { act, dialogs } from './dialogs.svelte';
	import Icon from './Icon.svelte';

	interface Props {
		items: MenuItem[];
		icon?: IconName;
		label?: string;
		/** No button of its own: showAt opens it. */
		bare?: boolean;
	}
	let { items, icon = 'more', label = 'More actions', bare }: Props = $props();

	const marks = $derived(items.some((i) => i.icon || i.checked !== undefined));
	let open = $state(false);
	let anchor = $state<HTMLSpanElement>()!;
	let pop = $state<HTMLDivElement>()!;

	// The popover attribute puts the menu above every scroll container and gives
	// it Escape and click-outside. Only the position is left to work out.
	async function show(from: Element, focus = true) {
		open = true; // the toggle event comes too late to measure the items
		pop.showPopover();
		await tick();
		const a = from.getBoundingClientRect();
		const m = pop.getBoundingClientRect();
		const left = Math.min(Math.max(8, a.right - m.width), innerWidth - m.width - 8);
		const below = a.bottom + 6;
		// What the phone's keyboard leaves of the page.
		const seen = visualViewport?.offsetTop ?? 0;
		const end = seen + (visualViewport?.height ?? innerHeight);
		const top = below + m.height > end - 8 ? Math.max(seen + 8, a.top - m.height - 6) : below;
		pop.style.left = `${left}px`;
		pop.style.top = `${top}px`;
		if (focus) pop.querySelector<HTMLElement>('.item')?.focus({ preventScroll: true });
	}

	/** Opens it at another button. While somebody writes, the text box keeps the focus, or
	 * the phone's keyboard would go. */
	export function showAt(from: Element) {
		if (open) pop.hidePopover();
		else void show(from, !document.activeElement?.matches('textarea, input'));
	}
	const stay = (ev: Event) => {
		if (bare) ev.preventDefault();
	};

	async function pick(item: MenuItem) {
		pop.hidePopover();
		if (!item.onclick) return;
		if (item.confirm && !(await dialogs.confirm(item.confirm))) return;
		await act(async () => item.onclick!(), item.done);
	}

	function key(ev: KeyboardEvent) {
		const step = { ArrowDown: 1, ArrowUp: -1 }[ev.key];
		if (!step) return;
		ev.preventDefault();
		const all = [...pop.querySelectorAll<HTMLElement>('.item:not(:disabled)')];
		const i = all.indexOf(document.activeElement as HTMLElement);
		all[(i + step + all.length) % all.length]?.focus();
	}
</script>

{#if items.length}
	{#if !bare}
		<span bind:this={anchor} class="anchor">
			<Act {icon} {label} quiet expanded={open} onclick={() => (open ? pop.hidePopover() : show(anchor))} />
		</span>
	{/if}
	<!-- svelte-ignore a11y_interactive_supports_focus -->
	<div bind:this={pop} popover="auto" role="menu" aria-label={label} class="menu" ontoggle={(ev) => (open = ev.newState === 'open')} onkeydown={key} onpointerdown={stay} onmousedown={stay}>
		{#if open}
			{#each items as item (item.label)}
				{#if item.gap}<hr />{/if}
				{#if item.href}
					<a class={['item', { danger: item.danger }]} role="menuitem" href={item.href} {...newTab(item.href)} onclick={() => pop.hidePopover()}>
						{@render inner(item)}
					</a>
				{:else}
					<button
						type="button"
						class={['item', { danger: item.danger }]}
						role={item.checked === undefined ? 'menuitem' : 'menuitemradio'}
						aria-checked={item.checked}
						disabled={item.disabled}
						onclick={() => pick(item)}>{@render inner(item)}</button
					>
				{/if}
			{/each}
		{/if}
	</div>
{/if}

{#snippet inner(item: MenuItem)}
	{#if marks}<span class="mark">{#if item.checked}<Icon name="check" size={15} weight={2.4} />{:else if item.icon}<Icon name={item.icon} size={17} />{/if}</span>{/if}
	<span class="grow">{item.label}</span>
	{#if item.note}<span class="note">{item.note}</span>{/if}
{/snippet}

<style>
	.anchor {
		display: inline-flex;
	}
	.menu {
		position: fixed;
		inset: auto;
		margin: 0;
		width: max-content;
		min-width: 240px;
		max-width: min(330px, calc(100vw - 16px));
		max-height: 70dvh;
		overflow-y: auto;
		padding: 8px;
		border: 0;
		border-radius: 28px;
		background: var(--menu);
		color: var(--ink);
		-webkit-backdrop-filter: blur(24px);
		backdrop-filter: blur(24px);
		box-shadow: var(--lift), 0 10px 34px rgba(0, 0, 0, 0.18);
		font-size: 17px;
	}
	.item {
		display: flex;
		align-items: center;
		gap: 12px;
		width: 100%;
		min-height: 44px;
		padding: 6px 14px;
		border: 0;
		border-radius: 20px;
		background: none;
		text-align: left;
		text-decoration: none;
		color: inherit;
	}
	.item:disabled {
		opacity: 0.45;
	}
	.danger {
		color: var(--stop);
	}
	.mark {
		width: 18px;
		display: flex;
		justify-content: center;
	}
	.note {
		color: var(--sec);
	}
	hr {
		margin: 6px 14px;
		border: 0;
		border-top: 1px solid var(--line);
	}
	.item:focus-visible {
		outline: 0;
		background: var(--pick);
	}
	@media (hover: hover) {
		.item:not(:disabled):hover {
			background: var(--pick);
		}
	}
	:global([data-ui='mac']) .menu {
		min-width: 220px;
		padding: 6px;
		border-radius: 20px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .item {
		min-height: 32px;
		padding: 4px 12px;
		gap: 9px;
		border-radius: 14px;
	}
	:global([data-ui='mac']) hr {
		margin: 5px 12px;
	}
</style>
