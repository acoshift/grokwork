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
		gap: 7px;
		min-height: 44px;
		padding: 0 18px;
		border: 0;
		border-radius: 22px;
		background: var(--fill);
		color: var(--ink);
		font-size: 15px;
		font-weight: 600;
		text-decoration: none;
		white-space: nowrap;
	}
	.icon-only {
		width: 44px;
		padding: 0;
	}
	.plain {
		background: none;
	}
	.danger {
		color: var(--stop);
	}
	.primary {
		background: var(--ink);
		color: var(--inv);
	}
	.btn:disabled {
		opacity: 0.45;
	}
	.btn:not(:disabled):active {
		opacity: 0.7;
	}
	:global([data-ui='mac']) .btn {
		min-height: 30px;
		padding: 0 13px;
		border-radius: 15px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .icon-only {
		width: 30px;
		padding: 0;
	}
	@media (hover: hover) {
		.btn:not(.primary, :disabled):hover {
			background: var(--pick);
		}
	}
</style>
