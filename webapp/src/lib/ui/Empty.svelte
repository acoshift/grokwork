<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { IconName } from './icons';
	// Says what is not here and what to do about it, where the list would be. It draws no
	// picture; icon is only still accepted.
	let { title, text, children }: { icon?: IconName; title: string; text?: string; children?: Snippet } = $props();
</script>

<div class="empty">
	<strong>{title}</strong>
	{#if text}<p>{text}</p>{/if}
	{@render children?.()}
</div>

<style>
	.empty {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 4px;
		padding: 12px 0;
	}
	strong {
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	p {
		max-width: 44ch;
		color: var(--sec);
	}
	.empty > :global(.btn) {
		margin-top: 14px;
	}
	:global([data-ui='mac']) strong {
		font-size: 17px;
		line-height: 22px;
	}
</style>
