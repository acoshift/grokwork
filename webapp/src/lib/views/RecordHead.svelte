<script lang="ts">
	import type { Snippet } from 'svelte';
	import { to } from '#lib/nav.ts';
	import { Btn } from '#lib/ui/index.ts';
	// Title and facts at the top of a record, in a pane or on its own page.
	interface Props {
		title: string;
		/** Set in a pane: leads to the record's own page. */
		href?: string;
		external?: string;
		externalLabel?: string;
		facts?: Snippet;
		/** Buttons, before Open and GitHub. */
		children?: Snippet;
	}
	let { title, href, external, externalLabel = 'GitHub', facts, children }: Props = $props();
</script>

<header>
	<h2 class="record-title">{title}</h2>
	{#if facts}<div class="facts">{@render facts()}</div>{/if}
	{#if href || external || children}
		<div class="hrow">
			{@render children?.()}
			{#if href}<Btn href={to(href)}>Open</Btn>{/if}
			{#if external}<Btn icon="external" href={external}>{externalLabel}</Btn>{/if}
		</div>
	{/if}
</header>

<style>
	header {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 0 4px;
	}
	.facts {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 5px 12px;
		font-size: 14px;
		color: var(--sec);
	}
	:global([data-ui='mac']) header {
		padding: 0;
	}
	:global([data-ui='mac']) .facts {
		font-size: 12px;
	}
</style>
