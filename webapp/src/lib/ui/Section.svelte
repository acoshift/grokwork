<script lang="ts">
	import type { Snippet } from 'svelte';
	interface Props {
		title?: string;
		foot?: string;
		/** Text and fields rather than rows: pads the card. */
		padded?: boolean;
		actions?: Snippet;
		children: Snippet;
	}
	let { title, foot, padded, actions, children }: Props = $props();
</script>

<section>
	{#if title || actions}
		<header>
			{#if title}<h2>{title}</h2>{/if}
			{@render actions?.()}
		</header>
	{/if}
	<div class={['card', { padded }]}>{@render children()}</div>
	{#if foot}<p>{foot}</p>{/if}
</section>

<style>
	section {
		display: flex;
		flex-direction: column;
		gap: 7px;
		min-width: 0;
	}
	header {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 0 16px;
	}
	h2 {
		flex: 1;
		font-size: 16px;
		line-height: 20px;
		font-weight: 600;
		color: var(--sec);
	}
	p {
		padding: 0 16px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.card {
		background: var(--cell);
		border-radius: var(--radius);
		overflow: clip;
	}
	.padded {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 14px 16px 16px;
	}
	:global([data-ui='pad']) h2 {
		font-size: 13px;
	}
	:global([data-ui='mac']) header,
	:global([data-ui='mac']) p {
		padding: 0;
	}
	:global([data-ui='mac']) h2 {
		font-size: 13px;
		line-height: 18px;
		font-weight: 700;
		color: var(--ink);
	}
	:global([data-ui='mac']) p {
		font-size: 11px;
		line-height: 15px;
	}
	:global([data-ui='mac']) .card {
		border-radius: 0;
		background: none;
		border-top: 0.5px solid var(--line);
		overflow: visible;
	}
	:global([data-ui='mac']) .padded {
		padding: 12px 0 2px;
		gap: 12px;
	}
</style>
