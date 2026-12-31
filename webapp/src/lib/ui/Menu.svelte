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

	let { items, icon = 'more', label = 'More actions' }: { items: MenuItem[]; icon?: IconName; label?: string } = $props();

	let open = $state(false);
	let anchor = $state<HTMLSpanElement>()!;
	let pop = $state<HTMLDivElement>()!;

	// The popover attribute puts the menu above every scroll container and gives
	// it Escape and click-outside. Only the position is left to work out.
	async function show() {
		open = true; // the toggle event comes too late to measure the items
		pop.showPopover();
		await tick();
		const a = anchor.getBoundingClientRect();
		const m = pop.getBoundingClientRect();
		const left = Math.min(Math.max(8, a.right - m.width), innerWidth - m.width - 8);
		const below = a.bottom + 6;
		const top = below + m.height > innerHeight - 8 ? Math.max(8, a.top - m.height - 6) : below;
		pop.style.left = `${left}px`;
		pop.style.top = `${top}px`;
		pop.querySelector<HTMLElement>('.item')?.focus({ preventScroll: true });
	}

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
	<span bind:this={anchor} class="anchor">
		<Act {icon} {label} quiet expanded={open} onclick={() => (open ? pop.hidePopover() : show())} />
	</span>
	<!-- svelte-ignore a11y_interactive_supports_focus -->
	<div bind:this={pop} popover="auto" role="menu" aria-label={label} class="menu" ontoggle={(ev) => (open = ev.newState === 'open')} onkeydown={key}>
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
	<span class="mark">{#if item.checked}<Icon name="check" size={15} weight={2.4} />{:else if item.icon}<Icon name={item.icon} size={17} />{/if}</span>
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
		min-width: 230px;
		max-width: min(320px, calc(100vw - 16px));
		max-height: 70dvh;
		overflow-y: auto;
		padding: 6px;
		border: 0;
		border-radius: 22px;
		background: var(--menu);
		color: var(--ink);
		-webkit-backdrop-filter: blur(24px);
		backdrop-filter: blur(24px);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 10px 34px rgba(0, 0, 0, 0.24);
		font-size: 16px;
	}
	.item {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		min-height: 42px;
		padding: 6px 12px;
		border: 0;
		border-radius: 14px;
		background: none;
		text-align: left;
		text-decoration: none;
		color: inherit;
	}
	.item:disabled {
		opacity: 0.4;
	}
	.danger {
		color: var(--red);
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
		margin: 5px 12px;
		border: 0;
		border-top: 0.5px solid var(--line);
	}
	.item:focus-visible {
		outline: 0;
		background: var(--fill);
	}
	@media (hover: hover) {
		.item:not(:disabled):hover {
			background: var(--fill);
		}
	}
	:global([data-ui='mac']) .menu {
		min-width: 210px;
		padding: 5px;
		border-radius: 10px;
		font-size: 13px;
	}
	:global([data-ui='mac']) .item {
		min-height: 24px;
		padding: 2px 10px;
		gap: 7px;
		border-radius: 5px;
	}
	:global([data-ui='mac']) .mark {
		width: 15px;
	}
	:global([data-ui='mac']) .item:not(:disabled):hover,
	:global([data-ui='mac']) .item:focus-visible {
		background: var(--ink);
		color: var(--onink);
	}
	:global([data-ui='mac']) .item:not(:disabled):hover .note,
	:global([data-ui='mac']) .item:focus-visible .note {
		color: inherit;
	}
</style>
