<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	// A toolbar action: a round glass button on touch layouts, a labelled toolbar
	// button on the Mac.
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
	<Icon name={icon} size={device.mac ? 17 : 21} />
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
		gap: 5px;
		flex: none;
		width: 44px;
		height: 44px;
		padding: 0;
		border: 0;
		border-radius: 99px;
		background: var(--glass);
		-webkit-backdrop-filter: blur(20px) saturate(1.6);
		backdrop-filter: blur(20px) saturate(1.6);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 2px 10px rgba(0, 0, 0, 0.08);
		color: var(--ink);
		text-decoration: none;
		white-space: nowrap;
	}
	.primary {
		background: var(--ink);
		color: var(--onink);
	}
	.act:active {
		opacity: 0.7;
	}
	.badge {
		position: absolute;
		top: -3px;
		right: -3px;
		min-width: 18px;
		padding: 0 5px;
		border-radius: 9px;
		background: var(--red);
		color: light-dark(#fff, #1c1c1c);
		font-size: 11px;
		line-height: 18px;
		font-weight: 600;
		text-align: center;
	}
	:global([data-ui='mac']) .act {
		width: 32px;
		height: 28px;
		border-radius: 8px;
		-webkit-backdrop-filter: none;
		backdrop-filter: none;
	}
	:global([data-ui='mac']) .act:not(.primary) {
		background: var(--ctl);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 0.5px 1px rgba(0, 0, 0, 0.08);
	}
	:global([data-ui='mac']) .act.words {
		width: auto;
		padding: 0 11px;
	}
	:global([data-ui='mac']) .primary {
		font-weight: 600;
		box-shadow: none;
	}
</style>
