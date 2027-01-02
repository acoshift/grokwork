<script lang="ts">
	import type { Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	// A list beside what is picked in it. On a phone one at a time.
	let { list, children, open }: { list: Snippet; children?: Snippet; open: boolean } = $props();
</script>

{#if device.phone}
	{#if open}{@render children?.()}{:else}{@render list()}{/if}
{:else}
	<div class="split">
		<div class="list">{@render list()}</div>
		<div class="one">{@render children?.()}</div>
	</div>
{/if}

<style>
	.split {
		display: flex;
		height: 100%;
	}
	.list {
		flex: 0 0 340px;
		min-width: 0;
		border-right: 1px solid var(--line);
	}
	.one {
		flex: 1;
		min-width: 0;
		height: 100%;
	}
	.one > :global(.empty) {
		height: 100%;
	}
	@media (max-width: 1023px) {
		.list {
			flex-basis: 290px;
		}
	}
</style>
