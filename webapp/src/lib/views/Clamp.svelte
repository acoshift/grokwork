<script lang="ts">
	import type { Snippet } from 'svelte';
	import { Btn } from '#lib/ui/index.ts';
	// Long text, folded so that what comes after it can be found.
	let { children }: { children: Snippet } = $props();
	const MAX = 260;
	let height = $state(0);
	let open = $state(false);
	// A few lines over is not worth a button.
	const long = $derived(height > MAX + 80);
</script>

<div class={{ cut: long && !open }} style:max-height={long && !open ? `${MAX}px` : undefined}>
	<div class="text" bind:offsetHeight={height}>{@render children()}</div>
</div>
{#if long}<div><Btn onclick={() => (open = !open)}>{open ? 'Show less' : 'Show all'}</Btn></div>{/if}

<style>
	.cut {
		overflow: clip;
		mask-image: linear-gradient(#000 75%, transparent);
	}
	.text {
		display: flow-root;
	}
</style>
