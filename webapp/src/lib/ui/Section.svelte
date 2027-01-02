<script lang="ts">
	import type { Snippet } from 'svelte';
	interface Props {
		title?: string;
		/** How many there are, after the title. */
		count?: number;
		foot?: string;
		/** Text and fields rather than rows: spaces them. */
		padded?: boolean;
		actions?: Snippet;
		children: Snippet;
	}
	let { title, count, foot, padded, actions, children }: Props = $props();
</script>

<section>
	{#if title || actions}
		<header>
			{#if title}<h2>{title}{#if count !== undefined}{' '}<span class="count">{count}</span>{/if}</h2>{/if}
			{@render actions?.()}
		</header>
	{/if}
	<div class={['list', { padded }]}>{@render children()}</div>
	{#if foot}<p>{foot}</p>{/if}
</section>

<style>
	section {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}
	header {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
		padding-bottom: 4px;
	}
	h2 {
		flex: 1;
		min-width: min-content;
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	.count {
		font-weight: 400;
		color: var(--sec);
	}
	p {
		padding-top: 8px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	/* A list starts at the column's left and ends at the screen's right. */
	.list {
		/* What is in it is there already, and must not go further. */
		--out: 0px;
		margin-right: calc(-1 * var(--bleed));
	}
	.padded {
		display: flex;
		flex-direction: column;
		gap: 18px;
		padding: 8px var(--bleed) 0 0;
	}
	:global([data-ui='mac']) h2 {
		font-size: 17px;
		line-height: 22px;
	}
	:global([data-ui='mac']) p {
		font-size: 12px;
		line-height: 17px;
	}
	:global([data-ui='mac']) .padded {
		gap: 14px;
	}
</style>
