<script lang="ts">
	import type { Snippet } from 'svelte';
	import { newTab } from '#lib/nav.ts';
	import { act, dialogs, type ConfirmOptions } from './dialogs.svelte';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import Spinner from './Spinner.svelte';

	interface Props {
		icon?: IconName;
		primary?: boolean;
		plain?: boolean;
		danger?: boolean;
		/** Icon only: this names it. */
		label?: string;
		href?: string;
		disabled?: boolean;
		type?: 'button' | 'submit';
		confirm?: ConfirmOptions;
		/** Shown when the work succeeds. */
		done?: string;
		onclick?: () => unknown;
		busy?: boolean;
		/** Submits the form with this id from outside it. */
		form?: string;
		children?: Snippet;
	}
	let { icon, primary, plain, danger, label, href, disabled, type = 'button', confirm, done, onclick, busy, form, children }: Props = $props();

	let running = $state(false);
	const pending = $derived(running || !!busy);

	async function click() {
		if (pending || !onclick) return;
		if (confirm && !(await dialogs.confirm(confirm))) return;
		running = true;
		await act(async () => onclick(), done);
		running = false;
	}
</script>

{#snippet inner()}
	{#if pending}<Spinner size={14} label="Working" />{:else if icon}<Icon name={icon} size={16} />{/if}
	{@render children?.()}
{/snippet}

{#if href}
	<a class={['btn', { primary, plain, danger, 'icon-only': !children }]} {href} {...newTab(href)} aria-label={label} title={label}>{@render inner()}</a>
{:else}
	<button
		class={['btn', { primary, plain, danger, 'icon-only': !children }]}
		{type}
		{form}
		disabled={disabled || pending}
		aria-label={label}
		title={label}
		onclick={onclick ? click : undefined}>{@render inner()}</button
	>
{/if}

<style>
	.btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		min-height: 36px;
		padding: 0 14px;
		border: 0;
		border-radius: 99px;
		background: var(--fill);
		color: var(--ink);
		font-size: 15px;
		font-weight: 500;
		text-decoration: none;
		white-space: nowrap;
	}
	.icon-only {
		width: 36px;
		padding: 0;
	}
	.plain {
		background: none;
	}
	.danger {
		color: var(--red);
	}
	.primary {
		background: var(--ink);
		color: var(--onink);
		font-weight: 600;
	}
	.btn:disabled {
		opacity: 0.45;
	}
	.btn:not(:disabled):active {
		opacity: 0.7;
	}
	:global([data-ui='mac']) .btn {
		min-height: 24px;
		padding: 0 10px;
		border-radius: 6px;
		font-size: 13px;
		font-weight: 400;
	}
	:global([data-ui='mac']) .icon-only {
		width: 26px;
		padding: 0;
	}
	:global([data-ui='mac']) .btn:not(.plain, .primary) {
		background: var(--ctl);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 0.5px 1px rgba(0, 0, 0, 0.08);
	}
	:global([data-ui='mac']) .primary {
		font-weight: 600;
	}
	@media (hover: hover) {
		.plain:hover {
			background: var(--fill);
		}
	}
</style>
