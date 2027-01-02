<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	// A toolbar action: an icon on touch layouts, where the header groups them in one
	// capsule, and a glass button with words on the Mac.
	interface Props {
		icon: IconName;
		label: string;
		primary?: boolean;
		/** Keeps only the icon on the Mac too. */
		quiet?: boolean;
		href?: string;
		onclick?: (ev: MouseEvent) => void;
		badge?: number;
		expanded?: boolean;
	}
	let { icon, label, primary, quiet, href, onclick, badge, expanded }: Props = $props();
	const words = $derived(device.mac && !quiet);
</script>

{#snippet inner()}
	{#if !words || badge}<Icon name={icon} size={device.mac ? 17 : 21} />{/if}
	{#if words}<span>{label}</span>{/if}
	{#if badge}<span class="badge">{badge}</span>{/if}
{/snippet}

{#if href}
	<a class={['act', { primary, words }]} {href} {onclick} aria-label={words ? undefined : label} title={words ? undefined : label}>{@render inner()}</a>
{:else}
	<button
		type="button"
		class={['act', { primary, words }]}
		{onclick}
		aria-label={words ? undefined : label}
		title={words ? undefined : label}
		aria-haspopup={expanded === undefined ? undefined : 'menu'}
		aria-expanded={expanded}>{@render inner()}</button
	>
{/if}

<style>
	.act {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		flex: none;
		width: 44px;
		height: 44px;
		padding: 0;
		border: 0;
		border-radius: 22px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
		color: var(--ink);
		text-decoration: none;
		white-space: nowrap;
	}
	.act:active {
		opacity: 0.6;
	}
	.badge {
		position: absolute;
		top: 2px;
		right: 0;
		min-width: 17px;
		padding: 0 4px;
		border-radius: 9px;
		background: var(--stop);
		color: var(--inv);
		font-size: 11px;
		line-height: 17px;
		font-weight: 600;
		text-align: center;
	}
	:global([data-ui='mac']) .act {
		width: 36px;
		height: 36px;
		border-radius: 18px;
		font-size: 14px;
		font-weight: 600;
	}
	:global([data-ui='mac']) .act.words {
		width: auto;
		padding: 0 15px;
	}
	:global([data-ui='mac']) .primary {
		background: var(--tint);
		color: var(--inv);
	}
</style>
