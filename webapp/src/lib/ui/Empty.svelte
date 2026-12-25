<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	let { icon, title, text, children }: { icon?: IconName; title: string; text?: string; children?: Snippet } = $props();
</script>

<div class="empty">
	{#if icon}<Icon name={icon} size={34} weight={1.4} />{/if}
	<strong>{title}</strong>
	{#if text}<p>{text}</p>{/if}
	{@render children?.()}
</div>

<style>
	.empty {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 8px;
		min-height: 180px;
		padding: 28px 24px;
		text-align: center;
		color: var(--sec);
	}
	strong {
		font-weight: 600;
		color: var(--ink);
	}
	p {
		max-width: 42ch;
		font-size: 0.93em;
	}
</style>
